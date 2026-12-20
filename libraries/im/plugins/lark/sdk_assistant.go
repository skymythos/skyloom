package lark

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func assistantTurn(reply imgateway.Reply) *imgateway.AssistantTurnView {
	if reply.View == nil {
		return nil
	}
	return reply.View.Assistant
}

// sendAssistantCardKitReply 保持一个回合的一张卡片，并显式关闭、重开流式设置。
// 输入 running(v1) → confirmation_required(v2) → running(v3) 时，顺序为
// content、settings(false)、确认卡、移除按钮、settings(true)、content；每步先持久化。
// 超时保留相同 pending/UUID/sequence；终态或较旧投影不能重新开放确认按钮和正文流。
func (adapter *SDKAdapter) sendAssistantCardKitReply(ctx context.Context, reply imgateway.Reply) error {
	delivery, err := loadAssistantDelivery(reply)
	if err != nil {
		return err
	}
	if delivery.StaticCard {
		return adapter.sendStaticCardReply(ctx, reply, delivery)
	}
	for range 20 {
		next, done, err := adapter.advanceAssistantCard(ctx, reply, delivery)
		if err != nil {
			if delivery.Pending != nil {
				if handled, fbErr := adapter.maybeFallbackStaticCard(ctx, reply, delivery, delivery.Pending.Kind, err); handled {
					return fbErr
				}
			}
			return err
		}
		if done {
			return nil
		}
		delivery = next
	}
	return fmt.Errorf("resume assistant CardKit reply %q: too many local steps", reply.ID)
}

func loadAssistantDelivery(reply imgateway.Reply) (replyDelivery, error) {
	var delivery replyDelivery
	if len(reply.Delivery) > 0 && json.Unmarshal(reply.Delivery, &delivery) != nil {
		return delivery, imgateway.ErrInvalid
	}
	return delivery, validateAssistantDelivery(reply, delivery)
}

func (adapter *SDKAdapter) advanceAssistantCard(ctx context.Context, reply imgateway.Reply, delivery replyDelivery) (replyDelivery, bool, error) {
	if delivery.Pending != nil {
		next, _, err := adapter.resumeCardOperation(ctx, reply, delivery)
		return next, false, err
	}
	kind, text, err := nextAssistantOperation(reply, delivery)
	if err != nil {
		return delivery, true, err
	}
	if kind == "" {
		return adapter.saveAssistantVersion(ctx, reply, delivery)
	}
	sequence := delivery.Sequence
	if cardOperationConsumesSequence(kind) {
		sequence++
	}
	next, err := adapter.beginCardOperation(ctx, reply, delivery, kind, sequence, text)
	return next, false, err
}

// saveAssistantVersion 在正文和元数据都未变化时，仅保存已确认的投影版本。
// 例如 running(v8) 与 v7 仅版本不同 → 无远程请求，但检查点提升为 v8，拒绝旧快照。
func (adapter *SDKAdapter) saveAssistantVersion(ctx context.Context, reply imgateway.Reply, delivery replyDelivery) (replyDelivery, bool, error) {
	view := assistantTurn(reply)
	if view.Version <= delivery.AssistantVersion {
		return delivery, true, nil
	}
	next := delivery
	next.AssistantVersion = view.Version
	if err := adapter.saveReplyDelivery(ctx, reply, delivery, next); err != nil {
		return delivery, true, err
	}
	return next, true, nil
}

func validateAssistantDelivery(reply imgateway.Reply, delivery replyDelivery) error {
	if err := validateAssistantReply(reply); err != nil {
		return err
	}
	view := assistantTurn(reply)
	if !assistantCheckpointCompatible(view, delivery) {
		return imgateway.ErrConflict
	}
	return nil
}

func validateAssistantReply(reply imgateway.Reply) error {
	view := assistantTurn(reply)
	if view == nil || view.TurnID == "" || view.Version == 0 || !assistantStateKnown(view.State) {
		return imgateway.ErrInvalid
	}
	if reply.Streaming && view.State != "running" || view.State == "confirmation_required" && (view.Confirmation == nil || view.Confirmation.ID == "") {
		return imgateway.ErrInvalid
	}
	return nil
}

func assistantCheckpointCompatible(view *imgateway.AssistantTurnView, delivery replyDelivery) bool {
	if delivery.AssistantTurnID != "" && delivery.AssistantTurnID != view.TurnID {
		return false
	}
	if view.Version < delivery.AssistantVersion {
		return false
	}
	if view.Version == delivery.AssistantVersion && delivery.AssistantState != "" && view.State != delivery.AssistantState {
		return false
	}
	if assistantTerminal(delivery.AssistantState) && view.State != delivery.AssistantState {
		return false
	}
	return true
}

func advanceAssistantDelivery(current, next replyDelivery) (replyDelivery, error) {
	if current.AssistantTurnID == "" {
		return next, nil
	}
	if next.AssistantTurnID == "" {
		next.AssistantTurnID = current.AssistantTurnID
		next.AssistantState = current.AssistantState
		next.AssistantVersion = current.AssistantVersion
		next.AssistantText = current.AssistantText
	}
	view := &imgateway.AssistantTurnView{TurnID: next.AssistantTurnID, State: next.AssistantState, Version: next.AssistantVersion}
	if !assistantCheckpointCompatible(view, current) {
		return replyDelivery{}, imgateway.ErrConflict
	}
	return next, nil
}

func assistantStateKnown(state string) bool {
	switch state {
	case "running", "confirmation_required", "executing", "reporting", "unknown", "completed", "cancelled", "failed":
		return true
	}
	return false
}

func assistantTerminal(state string) bool {
	return state == "completed" || state == "cancelled" || state == "failed" || state == "unknown"
}

func nextAssistantOperation(reply imgateway.Reply, delivery replyDelivery) (string, string, error) {
	if delivery.CardID == "" {
		initial := reply
		if reply.Streaming {
			initial.Text = ""
		}
		card, err := renderPlatformReply(initial)
		return "create", card, err
	}
	if delivery.MessageID == "" {
		return "send", "", nil
	}
	if reply.Streaming {
		return nextAssistantStreamOperation(reply, delivery)
	}
	if !delivery.Closed {
		text := platformCardVisibleText(reply.Text)
		if text != "" && text != delivery.AssistantText {
			return "content", text, nil
		}
		return "settings", "", nil
	}
	return assistantCardUpdate(reply, delivery)
}

func nextAssistantStreamOperation(reply imgateway.Reply, delivery replyDelivery) (string, string, error) {
	if delivery.Closed {
		// 先在关闭态移除旧确认按钮，保留上次正文，避免续答提前整段上屏。
		reset := reply
		reset.Streaming, reset.Text = false, delivery.AssistantText
		kind, card, err := assistantCardUpdate(reset, delivery)
		if err != nil || kind != "" {
			return kind, card, err
		}
		return "reopen", "", nil
	}
	if delivery.MetaHash != platformAnswerMetaHash(reply) {
		metadata := reply
		metadata.Text = delivery.AssistantText
		return assistantCardUpdate(metadata, delivery)
	}
	text := platformCardVisibleText(reply.Text)
	if text != "" && text != delivery.AssistantText {
		return "content", text, nil
	}
	return "", "", nil
}

func assistantCardUpdate(reply imgateway.Reply, delivery replyDelivery) (string, string, error) {
	card, err := renderPlatformReply(reply)
	if err != nil || delivery.CardHash != platformCardHash(card) {
		return "update", card, err
	}
	return "", "", nil
}

func attachAssistantOperation(reply imgateway.Reply, operation *cardOperation) {
	if view := assistantTurn(reply); view != nil {
		operation.AssistantTurnID = view.TurnID
		operation.AssistantState = view.State
		operation.AssistantVersion = view.Version
	}
}

func applyAssistantOperation(delivery replyDelivery, operation *cardOperation) replyDelivery {
	if operation.AssistantTurnID == "" {
		return delivery
	}
	delivery.AssistantTurnID = operation.AssistantTurnID
	delivery.AssistantState = operation.AssistantState
	delivery.AssistantVersion = operation.AssistantVersion
	if operation.Kind == "content" {
		delivery.AssistantText = operation.Text
	}
	if operation.Kind == "create" || operation.Kind == "update" {
		delivery.AssistantText = assistantCardText(operation.Text)
	}
	return delivery
}

func assistantCardText(card string) string {
	var value struct {
		Body struct {
			Elements []struct {
				ID      string `json:"element_id"`
				Content string `json:"content"`
			} `json:"elements"`
		} `json:"body"`
	}
	_ = json.Unmarshal([]byte(card), &value)
	for _, element := range value.Body.Elements {
		if element.ID == platformCardContentElementID {
			return element.Content
		}
	}
	return ""
}

// recoverAssistantStream 只在供应商明确返回流已关闭时替换被拒绝的 content 操作。
// content(seq=7) 被拒绝 → reopen(seq=7)，成功后 content 使用 seq=8；网络超时不走此分支。
func (adapter *SDKAdapter) recoverAssistantStream(ctx context.Context, reply imgateway.Reply, delivery replyDelivery) (replyDelivery, bool, error) {
	current := delivery
	sequence := delivery.Pending.Sequence
	delivery.Pending = &cardOperation{Kind: "reopen", Sequence: sequence, UUID: platformCardOperationUUID(reply.ID, "reopen", reply.Revision, sequence)}
	attachAssistantOperation(reply, delivery.Pending)
	if err := adapter.saveReplyDelivery(ctx, reply, current, delivery); err != nil {
		return delivery, false, err
	}
	return delivery, false, nil
}

func assistantReopenTransition(current, next replyDelivery) bool {
	operation := next.Pending
	if operation == nil {
		operation = current.Pending
	}
	return operation != nil && operation.Kind == "reopen" && operation.AssistantTurnID != "" && operation.AssistantTurnID == current.AssistantTurnID && operation.AssistantState == "running" && !assistantTerminal(current.AssistantState) && operation.AssistantVersion >= current.AssistantVersion
}

func assistantContentReopen(current, next *cardOperation) bool {
	return current.Kind == "content" && next.Kind == "reopen" && current.Sequence == next.Sequence && current.UUID != next.UUID && next.UUID != "" && current.AssistantTurnID != "" && next.AssistantTurnID == current.AssistantTurnID && next.AssistantVersion >= current.AssistantVersion
}

func (adapter *SDKAdapter) canSendStaticCard(reply imgateway.Reply) bool {
	if reply.Threaded {
		return adapter.creator != nil && strings.TrimSpace(reply.ReplyTo) != ""
	}
	return adapter.mainCards != nil && strings.TrimSpace(reply.ChatID) != ""
}

func (adapter *SDKAdapter) resumeOrFallbackCardOp(ctx context.Context, reply imgateway.Reply, delivery replyDelivery) (replyDelivery, bool, bool, error) {
	kind := delivery.Pending.Kind
	next, resumed, err := adapter.resumeCardOperation(ctx, reply, delivery)
	if err == nil {
		return next, resumed, false, nil
	}
	if handled, fbErr := adapter.maybeFallbackStaticCard(ctx, reply, delivery, kind, err); handled {
		return next, false, true, fbErr
	}
	return next, false, false, err
}

func (adapter *SDKAdapter) maybeFallbackStaticCard(ctx context.Context, reply imgateway.Reply, delivery replyDelivery, kind string, err error) (bool, error) {
	if kind != "create" || !isCardKitPermissionError(err) || delivery.CardID != "" || delivery.MessageID != "" || !adapter.canSendStaticCard(reply) {
		return false, nil
	}
	return true, adapter.sendStaticCardReply(ctx, reply, delivery)
}

func (adapter *SDKAdapter) sendStaticCardReply(ctx context.Context, reply imgateway.Reply, delivery replyDelivery) error {
	staticReply := reply
	staticReply.Streaming = false
	card, err := renderPlatformReply(staticReply)
	if err != nil {
		return err
	}
	hash := platformCardHash(card)
	next := buildStaticDelivery(delivery, reply, card, hash)
	if delivery.MessageID == "" {
		return adapter.createStaticCardReply(ctx, reply, delivery, next, card)
	}
	return adapter.patchStaticCardReply(ctx, reply, delivery, next, card, hash)
}

func (adapter *SDKAdapter) createStaticCardReply(ctx context.Context, reply imgateway.Reply, delivery, next replyDelivery, card string) error {
	uuid := platformCardOperationUUID(reply.ID, "static-send", 0, 0)
	var messageID string
	var err error
	if reply.Threaded {
		if adapter.creator == nil || strings.TrimSpace(reply.ReplyTo) == "" {
			return imgateway.ErrInvalid
		}
		messageID, err = adapter.creator.CreateCard(ctx, strings.TrimSpace(reply.ReplyTo), card, uuid)
	} else {
		if adapter.mainCards == nil || strings.TrimSpace(reply.ChatID) == "" {
			return imgateway.ErrInvalid
		}
		messageID, err = adapter.mainCards.CreateCardInChat(ctx, strings.TrimSpace(reply.ChatID), card, uuid)
	}
	if err != nil {
		return err
	}
	next.MessageID = messageID
	return adapter.saveReplyDelivery(ctx, reply, delivery, next)
}

func (adapter *SDKAdapter) patchStaticCardReply(ctx context.Context, reply imgateway.Reply, delivery, next replyDelivery, card, hash string) error {
	if delivery.CardHash == hash {
		if assistantTurn(reply) != nil {
			_, _, err := adapter.saveAssistantVersion(ctx, reply, delivery)
			return err
		}
		return nil
	}
	if adapter.patcher == nil {
		return imgateway.ErrInvalid
	}
	if err := adapter.patcher.PatchCard(ctx, delivery.MessageID, card); err != nil {
		return err
	}
	return adapter.saveReplyDelivery(ctx, reply, delivery, next)
}
