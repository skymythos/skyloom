package lark

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
	"strings"
)

type plainReplyPoster interface {
	Reply(context.Context, string, string, string) (string, error)
}

// Reply 发送原消息下的普通文本；UUID 在超时重试中保持不变。
func (p larkFlowPoster) Reply(ctx context.Context, root, text, uuid string) (string, error) {
	content, _ := json.Marshal(map[string]string{"text": text})
	response, err := p.client.Im.Message.Reply(ctx, larkim.NewReplyMessageReqBuilder().MessageId(root).Body(larkim.NewReplyMessageReqBodyBuilder().MsgType("text").Content(string(content)).ReplyInThread(true).Uuid(uuid).Build()).Build())
	if err != nil {
		return "", err
	}
	if !response.Success() || response.Data == nil || response.Data.MessageId == nil || *response.Data.MessageId == "" {
		return "", fmt.Errorf("reply Lark text: code %d", response.Code)
	}
	return *response.Data.MessageId, nil
}

func (a *SDKAdapter) sendPlainReply(ctx context.Context, reply imgateway.Reply) error {
	poster, ok := a.flow.(plainReplyPoster)
	if !ok || strings.TrimSpace(reply.ReplyTo) == "" || reply.View != nil || reply.Interaction != nil || reply.ScheduleProposal != nil {
		return imgateway.ErrInvalid
	}
	var prior replyDelivery
	if len(reply.Delivery) > 0 && json.Unmarshal(reply.Delivery, &prior) != nil {
		return imgateway.ErrInvalid
	}
	if prior.MessageID != "" {
		return nil
	}
	id, err := poster.Reply(ctx, reply.ReplyTo, reply.Text, imgateway.MessageUUID("text:"+reply.ID))
	if err != nil {
		return err
	}
	raw, _ := json.Marshal(replyDelivery{MessageID: id, Closed: true})
	return a.botReplies.SaveReplyDelivery(ctx, reply, raw)
}
