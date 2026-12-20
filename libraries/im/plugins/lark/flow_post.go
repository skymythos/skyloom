package lark

import (
	"context"
	"fmt"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	lark "github.com/larksuite/oapi-sdk-go/v3"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

// flowPoster 用原始消息接口发送编排结果。官方 channel.Send 不传 uuid。
type flowPoster interface {
	Post(ctx context.Context, receiveIDType, receiveID, text, uuid string) error
}

type larkFlowPoster struct{ client *lark.Client }

func (poster larkFlowPoster) Post(ctx context.Context, receiveIDType, receiveID, text, uuid string) error {
	if poster.client == nil || receiveID == "" || text == "" || uuid == "" {
		return imgateway.ErrInvalid
	}
	content, err := imgateway.LarkTextContent(text)
	if err != nil {
		return err
	}
	response, err := poster.client.Im.Message.Create(ctx, larkim.NewCreateMessageReqBuilder().ReceiveIdType(receiveIDType).Body(larkim.NewCreateMessageReqBodyBuilder().ReceiveId(receiveID).MsgType("text").Content(content).Uuid(uuid).Build()).Build())
	if err != nil {
		return err
	}
	if response.Success() {
		return nil
	}
	return flowSendError(response.Code)
}

// PostCard 使用与文本完成通知相同的 UUID，重试不会另发一条消息。
func (poster larkFlowPoster) PostCard(ctx context.Context, receiveIDType, receiveID, card, uuid string) error {
	if poster.client == nil || receiveID == "" || card == "" || uuid == "" {
		return imgateway.ErrInvalid
	}
	response, err := poster.client.Im.Message.Create(ctx, larkim.NewCreateMessageReqBuilder().ReceiveIdType(receiveIDType).Body(larkim.NewCreateMessageReqBodyBuilder().ReceiveId(receiveID).MsgType("interactive").Content(card).Uuid(uuid).Build()).Build())
	if err != nil {
		return err
	}
	if response.Success() {
		return nil
	}
	return flowSendError(response.Code)
}

func (adapter *SDKAdapter) postFlow(ctx context.Context, payload imgateway.OutboxPayload, text string) error {
	if adapter.flow == nil || text == "" || strings.TrimSpace(payload.RunID) == "" {
		return imgateway.ErrInvalid
	}
	if payload.FlowCompletion != nil {
		return adapter.postFlowCard(ctx, payload)
	}
	if payload.OriginMessageID != "" {
		poster, ok := adapter.flow.(plainReplyPoster)
		if !ok {
			return imgateway.ErrInvalid
		}
		_, err := poster.Reply(ctx, payload.OriginMessageID, text, flowMessageUUID(payload.Provider, payload.TenantID, payload.RunID+fmt.Sprintf(":g%d", payload.ExecutionGeneration)))
		return err
	}
	receiveType, receiveID := flowReceive(payload)
	if receiveID == "" {
		return imgateway.ErrInvalid
	}
	runID := payload.RunID
	if payload.PlatformBotID != "" {
		runID += fmt.Sprintf(":g%d", payload.ExecutionGeneration)
	}
	return adapter.flow.Post(ctx, receiveType, receiveID, text, flowMessageUUID(payload.Provider, payload.TenantID, runID))
}

func flowReceive(payload imgateway.OutboxPayload) (receiveType, receiveID string) {
	chat := strings.TrimSpace(payload.ExternalChatID)
	user := strings.TrimSpace(payload.ExternalUserID)
	switch {
	case chat != "" && user == "":
		return "chat_id", chat
	case user != "" && chat == "":
		return "open_id", user
	default:
		return "", ""
	}
}

// flowMessageUUID 对同一次 Run 稳定，重试不会再发一条。飞书 uuid 最长约 50 个字符。
func flowMessageUUID(provider, tenant, runID string) string {
	return imgateway.MessageUUID(provider + "\n" + tenant + "\n" + runID)
}

func flowSendError(code int) error {
	switch code {
	case 230013:
		return fmt.Errorf("feishu 230013: 收件人不在机器人可用范围内")
	case 230053:
		return fmt.Errorf("feishu 230053: 收件人已屏蔽机器人")
	case 230038:
		return fmt.Errorf("feishu 230038: 收件人与机器人不在同一企业")
	default:
		return fmt.Errorf("feishu send failed: code %d", code)
	}
}

// SendDirectTextByUnionID 使用平台 IM Bot 应用凭据按 union_id 向企业成员发送私聊文本消息。
func SendDirectTextByUnionID(ctx context.Context, domain, appID, appSecret, unionID, text, uuid string) error {
	return sendDirectMessage(ctx, domain, appID, appSecret, "union_id", unionID, text, uuid, false)
}

// SendDirectCardByOpenID 使用平台 IM Bot 应用凭据按 open_id 向企业成员发送私聊交互卡片。
func SendDirectCardByOpenID(ctx context.Context, domain, appID, appSecret, openID, cardJSON, uuid string) error {
	return sendDirectMessage(ctx, domain, appID, appSecret, "open_id", openID, cardJSON, uuid, true)
}

func sendDirectMessage(ctx context.Context, domain, appID, appSecret, receiveIDType, receiveID, payload, uuid string, asCard bool) error {
	domain = strings.TrimRight(strings.TrimSpace(domain), "/")
	appID = strings.TrimSpace(appID)
	appSecret = strings.TrimSpace(appSecret)
	receiveID = strings.TrimSpace(receiveID)
	payload = strings.TrimSpace(payload)
	uuid = strings.TrimSpace(uuid)
	if domain == "" || appID == "" || appSecret == "" || receiveID == "" || payload == "" || uuid == "" {
		return imgateway.ErrInvalid
	}
	poster := larkFlowPoster{client: lark.NewClient(appID, appSecret, lark.WithOpenBaseUrl(domain))}
	if asCard {
		return poster.PostCard(ctx, receiveIDType, receiveID, payload, uuid)
	}
	return poster.Post(ctx, receiveIDType, receiveID, payload, uuid)
}
