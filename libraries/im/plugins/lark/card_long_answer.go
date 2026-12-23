package lark

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"

	lark "github.com/larksuite/oapi-sdk-go/v3"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

const cardAnswerPreviewBytes = 12000

// previewCardAnswer 保持卡片有界，完整长回答由官方文件消息交付，不静默丢弃尾部。
func previewCardAnswer(answer string) string {
	if len(answer) <= cardAnswerPreviewBytes {
		return answer
	}
	end := cardAnswerPreviewBytes
	for end > 0 && !utf8.RuneStart(answer[end]) {
		end--
	}
	return answer[:end] + "\n\n---\n回复较长，此处为预览；任务结束后将在本线程发送完整 Markdown 文件。"
}

type longAnswerSender interface {
	SendLongAnswer(context.Context, string, string, string) error
}
type larkLongAnswerSender struct{ client *lark.Client }

// sendLongAnswerWithPolicy 使用当前 outbox 的投递生命周期发送文件；不能创建一个
// 不存在于平台 Bot 回复表的 CardKit Reply。主聊天与话题均沿用同一稳定 UUID，
// 重试只恢复文件投递，权限已由 SendOutbox 在本次发送前重新检查。
func (adapter *SDKAdapter) sendLongAnswerWithPolicy(ctx context.Context, payload imgateway.OutboxPayload, threaded bool) error {
	if payload.Card == nil || !payload.Card.Terminal() || len(payload.Card.Answer) <= cardAnswerPreviewBytes {
		return nil
	}
	if adapter.longAnswers == nil {
		return imgateway.ErrInvalid
	}
	digest := sha256.Sum256([]byte("answer-file:" + payload.Provider + ":" + payload.TenantID + ":" + payload.TurnID))
	uuid := hex.EncodeToString(digest[:16])
	if !threaded {
		sender, ok := adapter.longAnswers.(platformLongAnswerSender)
		if !ok {
			return imgateway.ErrInvalid
		}
		return sender.SendBotLongAnswer(ctx, imgateway.Reply{Provider: payload.Provider, TenantID: payload.TenantID, ChatID: payload.ExternalChatID, Text: payload.Card.Answer}, uuid)
	}
	return adapter.longAnswers.SendLongAnswer(ctx, payload.ExternalThreadID, payload.Card.Answer, uuid)
}

// SendLongAnswer 上传完整文本并回复到原线程。重复发送沿用 UUID；上传重试允许产生未引用文件，
// 但不会为了本地节流而改变外部消息的幂等身份。上游的 UUID 去重窗口仍适用。
func (s larkLongAnswerSender) SendLongAnswer(ctx context.Context, thread, answer, uuid string) error {
	if s.client == nil || thread == "" || answer == "" || uuid == "" {
		return imgateway.ErrInvalid
	}
	response, err := s.client.Im.V1.File.Create(ctx, larkim.NewCreateFileReqBuilder().Body(larkim.NewCreateFileReqBodyBuilder().FileType("stream").FileName("agent-reply.md").File(strings.NewReader(answer)).Build()).Build())
	if err != nil {
		return err
	}
	if response == nil || !response.Success() || response.Data == nil || response.Data.FileKey == nil || strings.TrimSpace(*response.Data.FileKey) == "" {
		return fmt.Errorf("Lark answer file upload failed")
	}
	content, _ := json.Marshal(map[string]string{"file_key": *response.Data.FileKey})
	reply, err := s.client.Im.V1.Message.Reply(ctx, larkim.NewReplyMessageReqBuilder().MessageId(thread).Body(larkim.NewReplyMessageReqBodyBuilder().MsgType("file").Content(string(content)).ReplyInThread(true).Uuid(uuid).Build()).Build())
	if err != nil {
		return err
	}
	if reply == nil || !reply.Success() {
		return fmt.Errorf("Lark answer file reply failed")
	}
	return nil
}
