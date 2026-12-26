package lark

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	lark "github.com/larksuite/oapi-sdk-go/v3"
	larkcardkit "github.com/larksuite/oapi-sdk-go/v3/service/cardkit/v1"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

const (
	platformCardContentElementID = "reply_content"
	// Reserve room for Card JSON metadata and the visible result pointer under
	// Feishu's 30KB interactive-card limit. Reply.Text remains durable, so this
	// display truncation never discards the original result.
	platformCardTextLimitBytes  = 24 * 1024
	platformCardTruncatedNotice = "\n\n> 卡片为预览；完整 Markdown 文件将在回复完成后发送到同一聊天位置。"
)

// platformCardKit is the small CardKit boundary required by durable Bot
// replies. Its methods each map to one remote operation so tests can force a
// reply lease to recover from an unknown network result.
type platformCardKit interface {
	Create(context.Context, string) (string, error)
	Send(context.Context, imgateway.Reply, string, string) (string, error)
	Content(context.Context, string, string, string, int) error
	Close(context.Context, string, string, int) error
	Reopen(context.Context, string, string, int) error
	Update(context.Context, string, string, string, int) error
}

// threaded 只在显式策略开启时创建话题；缺少配置不能自动改变普通群聊形态。
func (adapter *SDKAdapter) threaded(ctx context.Context, provider, tenant, chat, root string) (bool, error) {
	if adapter.config.ThreadPolicy == nil {
		return false, nil
	}
	return adapter.config.ThreadPolicy(ctx, provider, tenant, chat, root)
}

// SendBotReply implements imgateway.ReplySender with a CardKit entity. Delivery state
// is written before every network operation, so a timeout replays its exact
// UUID and sequence rather than producing an out-of-order card update.
func (adapter *SDKAdapter) SendBotReply(ctx context.Context, reply imgateway.Reply) error {
	if adapter != nil {
		if adapter.roleModeEnabled() {
			if err := adapter.authorizeRoleReply(reply); err != nil {
				return err
			}
		} else if !reply.RoleIngress().IsZero() || reply.Setup != nil {
			// 平台助手适配器没有角色连接身份，不能代发带角色身份的回复。
			return imgateway.ErrForbidden
		}
	}
	if adapter == nil || (adapter.platformCards == nil && !reply.PlainText) || adapter.botReplies == nil || strings.TrimSpace(reply.ID) == "" || strings.TrimSpace(reply.ChatID) == "" || strings.TrimSpace(reply.Text) == "" && !mutableConversationCard(reply) || (adapter.config.Provider != "" && adapter.config.Provider != strings.TrimSpace(reply.Provider)) || (adapter.config.TenantID != "" && adapter.config.TenantID != strings.TrimSpace(reply.TenantID)) {
		return imgateway.ErrInvalid
	}
	if reply.Interaction != nil && reply.View != nil || mutableConversationCard(reply) && reply.Streaming && assistantTurn(reply) == nil || conversationCardCount(reply.View) > 1 {
		return imgateway.ErrInvalid
	}
	if reply.PlainText {
		return adapter.sendPlainReply(ctx, reply)
	}
	if err := adapter.sendCardKitReply(ctx, reply); err != nil {
		return err
	}
	if mutableConversationCard(reply) {
		if view := assistantTurn(reply); view != nil && view.State == "completed" {
			return adapter.sendPlatformLongAnswer(ctx, reply)
		}
		return nil
	}
	return adapter.sendPlatformLongAnswer(ctx, reply)
}

func mutableConversationCard(reply imgateway.Reply) bool {
	return reply.Interaction != nil || reply.ScheduleProposal != nil || conversationCardCount(reply.View) > 0
}

func (adapter *SDKAdapter) sendCardKitReply(ctx context.Context, reply imgateway.Reply) error {
	if assistantTurn(reply) != nil {
		return adapter.sendAssistantCardKitReply(ctx, reply)
	}
	var delivery replyDelivery
	if len(reply.Delivery) > 0 && json.Unmarshal(reply.Delivery, &delivery) != nil {
		return imgateway.ErrInvalid
	}
	if delivery.StaticCard {
		return adapter.sendStaticCardReply(ctx, reply, delivery)
	}
	resumedContent := false
	for steps := 0; steps < 12; steps++ {
		if delivery.Pending != nil {
			var fallback bool
			var err error
			delivery, resumedContent, fallback, err = adapter.resumeOrFallbackCardOp(ctx, reply, delivery)
			if err != nil || fallback {
				return err
			}
			continue
		}
		if delivery.CardID == "" {
			initialText := reply.Text
			if reply.Streaming {
				// The initial entity deliberately has an empty stream element. The
				// first Content operation then extends an empty prefix and produces
				// the native typing effect instead of repainting prefilled text.
				initialText = ""
			}
			initialReply := reply
			initialReply.Text = initialText
			card, err := renderPlatformReply(initialReply)
			if err != nil {
				return err
			}
			delivery, err = adapter.beginCardOperation(ctx, reply, delivery, "create", 0, card)
			if err != nil {
				return err
			}
			continue
		}
		if delivery.MessageID == "" {
			var err error
			delivery, err = adapter.beginCardOperation(ctx, reply, delivery, "send", 0, "")
			if err != nil {
				return err
			}
			continue
		}
		if reply.Streaming {
			if delivery.Closed {
				if !delivery.StreamExpired {
					return imgateway.ErrInvalid
				}
				card, err := renderExpiredStreamReply(reply)
				if err != nil {
					return err
				}
				if delivery.CardHash == platformCardHash(card) {
					return nil
				}
				delivery, err = adapter.beginCardOperation(ctx, reply, delivery, "update", delivery.Sequence+1, card)
				if err != nil {
					return err
				}
				continue
			}
			if resumedContent {
				return nil
			}
			if delivery.MetaHash != platformAnswerMetaHash(reply) {
				card, err := renderPlatformReply(reply)
				if err != nil {
					return err
				}
				delivery, err = adapter.beginCardOperation(ctx, reply, delivery, "update", delivery.Sequence+1, card)
				if err != nil {
					return err
				}
				continue
			}
			var err error
			delivery, err = adapter.beginCardOperation(ctx, reply, delivery, "content", delivery.Sequence+1, platformCardVisibleText(reply.Text))
			if err != nil {
				return err
			}
			continue
		}
		if delivery.Closed {
			if !delivery.Mutable && !delivery.StreamExpired {
				return nil
			}
			card, err := renderPlatformReply(reply)
			if err != nil {
				return err
			}
			if delivery.CardHash == platformCardHash(card) {
				return nil
			}
			delivery, err = adapter.beginCardOperation(ctx, reply, delivery, "update", delivery.Sequence+1, card)
			if err != nil {
				return err
			}
			continue
		}
		if !resumedContent {
			var err error
			delivery, err = adapter.beginCardOperation(ctx, reply, delivery, "content", delivery.Sequence+1, platformCardVisibleText(reply.Text))
			if err != nil {
				return err
			}
			continue
		}
		card, err := renderPlatformReply(reply)
		if err != nil {
			return err
		}
		delivery, err = adapter.beginCardOperation(ctx, reply, delivery, "update", delivery.Sequence+1, card)
		if err != nil {
			return err
		}
		continue
	}
	return fmt.Errorf("resume CardKit reply %q: too many local steps", reply.ID)
}

func (adapter *SDKAdapter) beginCardOperation(ctx context.Context, reply imgateway.Reply, delivery replyDelivery, kind string, sequence int, text string) (replyDelivery, error) {
	if delivery.Pending != nil || kind == "" || sequence < 0 {
		return replyDelivery{}, imgateway.ErrInvalid
	}
	current := delivery
	delivery.Pending = &cardOperation{Sequence: sequence, UUID: platformCardOperationUUID(reply.ID, kind, reply.Revision, sequence), Kind: kind, Text: text, ContinueStream: kind == "update" && reply.Streaming, MetaHash: platformAnswerMetaHash(reply)}
	attachAssistantOperation(reply, delivery.Pending)
	if err := adapter.saveReplyDelivery(ctx, reply, current, delivery); err != nil {
		return replyDelivery{}, err
	}
	return delivery, nil
}

func (adapter *SDKAdapter) resumeCardOperation(ctx context.Context, reply imgateway.Reply, delivery replyDelivery) (replyDelivery, bool, error) {
	operation := delivery.Pending
	if operation == nil || operation.UUID == "" || operation.Kind == "" || operation.Sequence < 0 {
		return replyDelivery{}, false, imgateway.ErrInvalid
	}
	current := delivery
	switch operation.Kind {
	case "create":
		cardID, err := adapter.platformCards.Create(ctx, operation.Text)
		if err != nil {
			return delivery, false, err
		}
		if cardID == "" {
			return delivery, false, imgateway.ErrInvalid
		}
		streaming, err := cardStreamingMode(operation.Text)
		if err != nil {
			return delivery, false, err
		}
		// The entity JSON is the authority for whether the card remains open.
		// A newer final Reply can recover an older streaming create without
		// marking the still-empty stream card closed before its final Content.
		delivery.CardID, delivery.Pending, delivery.Closed = cardID, nil, !streaming
		delivery.Mutable = mutableConversationCard(reply)
		delivery.CardHash = platformCardHash(operation.Text)
		delivery.MetaHash = operation.MetaHash
	case "send":
		if delivery.CardID == "" {
			return delivery, false, imgateway.ErrInvalid
		}
		messageID, err := adapter.platformCards.Send(ctx, reply, delivery.CardID, operation.UUID)
		if err != nil {
			return delivery, false, err
		}
		if messageID == "" {
			return delivery, false, imgateway.ErrInvalid
		}
		delivery.MessageID, delivery.Pending = messageID, nil
	case "content":
		if err := adapter.platformCards.Content(ctx, delivery.CardID, operation.Text, operation.UUID, operation.Sequence); err != nil {
			if isCardStreamingClosed(err) {
				if assistantTurn(reply) != nil && reply.Streaming {
					return adapter.recoverAssistantStream(ctx, reply, delivery)
				}
				card, renderErr := renderExpiredStreamReply(reply)
				if renderErr != nil {
					return delivery, false, renderErr
				}
				delivery.Pending = &cardOperation{Sequence: operation.Sequence, UUID: platformCardOperationUUID(reply.ID, "update", reply.Revision, operation.Sequence), Kind: "update", Text: card, ContinueStream: reply.Streaming}
				attachAssistantOperation(reply, delivery.Pending)
				if saveErr := adapter.saveReplyDelivery(ctx, reply, current, delivery); saveErr != nil {
					return delivery, false, saveErr
				}
				return delivery, false, nil
			}
			return delivery, false, err
		}
		delivery.Sequence, delivery.Pending = operation.Sequence, nil
		delivery = applyAssistantOperation(delivery, operation)
		if err := adapter.saveReplyDelivery(ctx, reply, current, delivery); err != nil {
			return delivery, false, err
		}
		return delivery, operation.Text == platformCardVisibleText(reply.Text), nil
	case "settings":
		if err := adapter.platformCards.Close(ctx, delivery.CardID, operation.UUID, operation.Sequence); err != nil {
			return delivery, false, err
		}
		delivery.Sequence, delivery.Pending, delivery.Closed = operation.Sequence, nil, true
	case "reopen":
		if err := adapter.platformCards.Reopen(ctx, delivery.CardID, operation.UUID, operation.Sequence); err != nil {
			return delivery, false, err
		}
		delivery.Sequence, delivery.Pending, delivery.Closed = operation.Sequence, nil, false
		delivery.StreamExpired = false
	case "update":
		if err := adapter.platformCards.Update(ctx, delivery.CardID, operation.Text, operation.UUID, operation.Sequence); err != nil {
			streaming, decodeErr := cardStreamingMode(operation.Text)
			if decodeErr == nil && streaming && isCardStreamingClosed(err) {
				card, renderErr := renderExpiredStreamReply(reply)
				if renderErr != nil {
					return delivery, false, renderErr
				}
				delivery.Pending = &cardOperation{Sequence: operation.Sequence, UUID: platformCardOperationUUID(reply.ID, "update-closed", reply.Revision, operation.Sequence), Kind: "update", Text: card, ContinueStream: reply.Streaming, MetaHash: platformAnswerMetaHash(reply)}
				attachAssistantOperation(reply, delivery.Pending)
				if saveErr := adapter.saveReplyDelivery(ctx, reply, current, delivery); saveErr != nil {
					return delivery, false, saveErr
				}
				return delivery, false, nil
			}
			return delivery, false, err
		}
		streaming, err := cardStreamingMode(operation.Text)
		if err != nil {
			return delivery, false, err
		}
		delivery.Sequence, delivery.Pending, delivery.Closed = operation.Sequence, nil, !streaming
		// 群回答结束后可转为可修订结果卡；后续消息编辑继续更新原 cardId。
		delivery.Mutable = mutableConversationCard(reply)
		delivery.StreamExpired = operation.ContinueStream && !streaming
		delivery.CardHash = platformCardHash(operation.Text)
		delivery.MetaHash = operation.MetaHash
	default:
		return delivery, false, imgateway.ErrInvalid
	}
	delivery = applyAssistantOperation(delivery, operation)
	if err := adapter.saveReplyDelivery(ctx, reply, current, delivery); err != nil {
		return delivery, false, err
	}
	return delivery, false, nil
}

func (adapter *SDKAdapter) saveReplyDelivery(ctx context.Context, reply imgateway.Reply, current, next replyDelivery) error {
	if adapter.botReplies == nil {
		return imgateway.ErrInvalid
	}
	advanced, err := advanceDelivery(current, next)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(advanced)
	if err != nil {
		return err
	}
	reply.ExternalMessageID = advanced.MessageID
	return adapter.botReplies.SaveReplyDelivery(ctx, reply, raw)
}

func platformCardOperationUUID(replyID, kind string, revision int64, sequence int) string {
	sum := sha256.Sum256([]byte(replyID + "\x00" + kind + "\x00" + fmt.Sprint(revision) + "\x00" + fmt.Sprint(sequence)))
	return fmt.Sprintf("card:%x", sum[:16])
}

func platformCardHash(card string) string {
	sum := sha256.Sum256([]byte(card))
	return fmt.Sprintf("%x", sum[:])
}

func platformAnswerMetaHash(reply imgateway.Reply) string {
	if view := assistantTurn(reply); view != nil {
		metadata := *view
		// 版本用于投递围栏，不是布局内容；总耗时随真实元数据变化一起刷新。
		// 排除这两项，避免每个正文帧先重绘整卡而打断原生打字机效果。
		metadata.Version = 0
		if view.Insights != nil {
			insights := *view.Insights
			insights.ElapsedMillis = nil
			metadata.Insights = &insights
			if raw, _ := json.Marshal(insights); string(raw) == "{}" {
				metadata.Insights = nil
			}
		}
		raw, _ := json.Marshal(metadata)
		return platformCardHash(string(raw))
	}
	if reply.View == nil || reply.View.Answer == nil {
		return ""
	}
	raw, _ := json.Marshal(reply.View.Answer)
	return platformCardHash(string(raw))
}

func renderExpiredStreamReply(reply imgateway.Reply) (string, error) {
	if !reply.Streaming {
		return renderPlatformReply(reply)
	}
	closed := reply
	closed.Streaming = false
	closed.AnswerActions = false
	return renderPlatformReply(closed)
}

func renderPlatformReplyCard(text string, streaming bool) (string, error) {
	return renderPlatformReply(imgateway.Reply{Text: text, Streaming: streaming})
}

func cardStreamingMode(card string) (bool, error) {
	var value struct {
		Config struct {
			StreamingMode bool `json:"streaming_mode"`
		} `json:"config"`
	}
	if err := json.Unmarshal([]byte(card), &value); err != nil {
		return false, imgateway.ErrInvalid
	}
	return value.Config.StreamingMode, nil
}

func truncatePlatformCardText(text string) (string, bool) {
	encoded, _ := json.Marshal(text)
	if len(encoded) <= platformCardTextLimitBytes {
		return text, false
	}
	// 飞书限制按编码后的 JSON 字节计算；代码中的引号、反斜线和 HTML
	// 字符会膨胀，不能仅截取原始 UTF-8 字节。按完整 rune 二分保留正文。
	runes := []rune(text)
	low, high := 0, len(runes)
	for low < high {
		mid := (low + high + 1) / 2
		candidate, _ := json.Marshal(string(runes[:mid]) + platformCardTruncatedNotice)
		if len(candidate) <= platformCardTextLimitBytes {
			low = mid
		} else {
			high = mid - 1
		}
	}
	return string(runes[:low]) + platformCardTruncatedNotice, true
}

func platformCardVisibleText(text string) string {
	visible, _ := truncatePlatformCardText(text)
	return visible
}

type cardStreamingClosedError interface{ CardStreamingClosed() bool }

func isCardStreamingClosed(err error) bool {
	var closed cardStreamingClosedError
	return errors.As(err, &closed) && closed.CardStreamingClosed()
}

type larkPlatformCardKit struct{ client *lark.Client }

type larkCardKitError struct {
	operation string
	code      int
}

func (err larkCardKitError) Error() string {
	return fmt.Sprintf("Lark CardKit %s: code %d", err.operation, err.code)
}

func (err larkCardKitError) CardStreamingClosed() bool {
	return err.code == 200850 || err.code == 300309
}

func (sender larkPlatformCardKit) Create(ctx context.Context, card string) (string, error) {
	if sender.client == nil || card == "" {
		return "", imgateway.ErrInvalid
	}
	response, err := sender.client.Cardkit.V1.Card.Create(ctx, larkcardkit.NewCreateCardReqBuilder().Body(larkcardkit.NewCreateCardReqBodyBuilder().Type("card_json").Data(card).Build()).Build())
	if err != nil {
		return "", err
	}
	if !response.Success() || response.Data == nil || response.Data.CardId == nil || strings.TrimSpace(*response.Data.CardId) == "" {
		return "", larkCardKitError{operation: "create", code: response.Code}
	}
	return *response.Data.CardId, nil
}

func (sender larkPlatformCardKit) Send(ctx context.Context, reply imgateway.Reply, cardID, uuid string) (string, error) {
	if sender.client == nil || cardID == "" || uuid == "" || reply.ChatID == "" {
		return "", imgateway.ErrInvalid
	}
	content, err := json.Marshal(map[string]any{"type": "card", "data": map[string]string{"card_id": cardID}})
	if err != nil {
		return "", err
	}
	if reply.Threaded {
		root := strings.TrimSpace(reply.ReplyTo)
		if root == "" {
			return "", imgateway.ErrInvalid
		}
		response, callErr := sender.client.Im.V1.Message.Reply(ctx, larkim.NewReplyMessageReqBuilder().MessageId(root).Body(larkim.NewReplyMessageReqBodyBuilder().MsgType("interactive").Content(string(content)).ReplyInThread(true).Uuid(uuid).Build()).Build())
		if callErr != nil {
			return "", callErr
		}
		if !response.Success() || response.Data == nil || response.Data.MessageId == nil || strings.TrimSpace(*response.Data.MessageId) == "" {
			return "", fmt.Errorf("send Lark CardKit message: code %d", response.Code)
		}
		return *response.Data.MessageId, nil
	}
	response, err := sender.client.Im.V1.Message.Create(ctx, larkim.NewCreateMessageReqBuilder().ReceiveIdType("chat_id").Body(larkim.NewCreateMessageReqBodyBuilder().ReceiveId(reply.ChatID).MsgType("interactive").Content(string(content)).Uuid(uuid).Build()).Build())
	if err != nil {
		return "", err
	}
	if !response.Success() || response.Data == nil || response.Data.MessageId == nil || strings.TrimSpace(*response.Data.MessageId) == "" {
		return "", fmt.Errorf("send Lark CardKit message: code %d", response.Code)
	}
	return *response.Data.MessageId, nil
}

func (sender larkPlatformCardKit) Content(ctx context.Context, cardID, text, uuid string, sequence int) error {
	if sender.client == nil || cardID == "" || text == "" || uuid == "" || sequence < 1 {
		return imgateway.ErrInvalid
	}
	response, err := sender.client.Cardkit.V1.CardElement.Content(ctx, larkcardkit.NewContentCardElementReqBuilder().CardId(cardID).ElementId(platformCardContentElementID).Body(larkcardkit.NewContentCardElementReqBodyBuilder().Uuid(uuid).Content(text).Sequence(sequence).Build()).Build())
	if err != nil {
		return err
	}
	if !response.Success() {
		return larkCardKitError{operation: "content", code: response.Code}
	}
	return nil
}

func (sender larkPlatformCardKit) Close(ctx context.Context, cardID, uuid string, sequence int) error {
	return sender.setStreaming(ctx, cardID, uuid, sequence, false)
}

// Reopen 对同一卡片显式恢复原生流式；例如暂停后 seq=4 → PATCH true(seq=5)。
// 结果不明时调用方保留原 UUID/sequence 重放，不以整卡更新冒充设置成功。
func (sender larkPlatformCardKit) Reopen(ctx context.Context, cardID, uuid string, sequence int) error {
	return sender.setStreaming(ctx, cardID, uuid, sequence, true)
}

func (sender larkPlatformCardKit) setStreaming(ctx context.Context, cardID, uuid string, sequence int, enabled bool) error {
	if sender.client == nil || cardID == "" || uuid == "" || sequence < 1 {
		return imgateway.ErrInvalid
	}
	settings := fmt.Sprintf(`{"config":{"streaming_mode":%t}}`, enabled)
	response, err := sender.client.Cardkit.V1.Card.Settings(ctx, larkcardkit.NewSettingsCardReqBuilder().CardId(cardID).Body(larkcardkit.NewSettingsCardReqBodyBuilder().Settings(settings).Uuid(uuid).Sequence(sequence).Build()).Build())
	if err != nil {
		return err
	}
	if !response.Success() {
		return larkCardKitError{operation: "settings", code: response.Code}
	}
	return nil
}

func (sender larkPlatformCardKit) Update(ctx context.Context, cardID, card, uuid string, sequence int) error {
	if sender.client == nil || cardID == "" || card == "" || uuid == "" || sequence < 1 {
		return imgateway.ErrInvalid
	}
	response, err := sender.client.Cardkit.V1.Card.Update(ctx, larkcardkit.NewUpdateCardReqBuilder().CardId(cardID).Body(larkcardkit.NewUpdateCardReqBodyBuilder().Card(larkcardkit.NewCardBuilder().Type("card_json").Data(card).Build()).Uuid(uuid).Sequence(sequence).Build()).Build())
	if err != nil {
		return err
	}
	if !response.Success() {
		return larkCardKitError{operation: "update", code: response.Code}
	}
	return nil
}

var _ imgateway.ReplySender = (*SDKAdapter)(nil)
