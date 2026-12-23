package slack

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

// MessageResourceSource 核验文件属于指定频道和消息，再从 Slack 取得该消息的来源链接。
// 没有文件归属或可信链接证据时返回 ErrResourceAccess；不会返回私有文件下载地址。
func MessageResourceSource(ctx context.Context, botToken, chatID string, attachment groupcontext.Attachment) (string, error) {
	return messageResourceSource(ctx, newResourceHTTPClient(), botToken, chatID, attachment)
}

func messageResourceSource(ctx context.Context, client *http.Client, token, chat string, attachment groupcontext.Attachment) (string, error) {
	if _, err := inspectMessageResource(ctx, client, token, chat, attachment); err != nil {
		return "", err
	}
	values := url.Values{"channel": {chat}, "message_ts": {attachment.MessageID}}
	raw, err := resourceRequest(ctx, client, token, "https://slack.com/api/chat.getPermalink?"+values.Encode(), maxBody)
	if err != nil {
		return "", err
	}
	var result struct {
		OK        bool   `json:"ok"`
		Channel   string `json:"channel"`
		Permalink string `json:"permalink"`
	}
	if json.Unmarshal(raw, &result) != nil || !result.OK || result.Channel != chat || !trustedMessageURL(result.Permalink, chat, attachment.MessageID) {
		return "", ErrResourceAccess
	}
	return result.Permalink, nil
}

func trustedMessageURL(raw, chat, timestamp string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || u.Port() != "" {
		return false
	}
	if !strings.HasSuffix(u.Host, ".slack.com") || len(u.Host) <= len(".slack.com") {
		return false
	}
	return u.Path == "/archives/"+chat+"/p"+strings.ReplaceAll(timestamp, ".", "")
}
