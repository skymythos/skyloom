package lark

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

type platformLongAnswerSender interface {
	SendBotLongAnswer(context.Context, imgateway.Reply, string) error
}

// sendPlatformLongAnswer 在终态卡片提交后交付完整正文。稳定消息 UUID 让
// outbox 重试只恢复文件投递；上传结果未知时可能产生未引用文件。
func (adapter *SDKAdapter) sendPlatformLongAnswer(ctx context.Context, reply imgateway.Reply) error {
	if reply.Streaming {
		return nil
	}
	if _, truncated := truncatePlatformCardText(reply.Text); !truncated {
		return nil
	}
	sender, ok := adapter.longAnswers.(platformLongAnswerSender)
	if !ok {
		return imgateway.ErrInvalid
	}
	return sender.SendBotLongAnswer(ctx, reply, platformCardOperationUUID(reply.ID, "answer-file", 0, 0))
}

func (sender larkLongAnswerSender) SendBotLongAnswer(ctx context.Context, reply imgateway.Reply, uuid string) error {
	if reply.Threaded {
		root := strings.TrimSpace(reply.ReplyTo)
		return sender.SendLongAnswer(ctx, root, reply.Text, uuid)
	}
	if sender.client == nil || reply.ChatID == "" || reply.Text == "" || uuid == "" {
		return imgateway.ErrInvalid
	}
	response, err := sender.client.Im.V1.File.Create(ctx, larkim.NewCreateFileReqBuilder().Body(larkim.NewCreateFileReqBodyBuilder().FileType("stream").FileName("agent-reply.md").File(strings.NewReader(reply.Text)).Build()).Build())
	if err != nil {
		return err
	}
	if response == nil || !response.Success() || response.Data == nil || response.Data.FileKey == nil || strings.TrimSpace(*response.Data.FileKey) == "" {
		return fmt.Errorf("Lark platform answer file upload failed")
	}
	content, _ := json.Marshal(map[string]string{"file_key": *response.Data.FileKey})
	sent, err := sender.client.Im.V1.Message.Create(ctx, larkim.NewCreateMessageReqBuilder().ReceiveIdType("chat_id").Body(larkim.NewCreateMessageReqBodyBuilder().ReceiveId(reply.ChatID).MsgType("file").Content(string(content)).Uuid(uuid).Build()).Build())
	if err != nil {
		return err
	}
	if sent == nil || !sent.Success() {
		return fmt.Errorf("Lark platform answer file send failed")
	}
	return nil
}
