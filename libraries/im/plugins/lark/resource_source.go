package lark

import (
	"context"
	"encoding/json"
	"errors"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	larksdk "github.com/larksuite/oapi-sdk-go/v3"
	im "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
	"net/url"
	"time"
)

// MessageResourceSource 使用官方消息返回的链接，不拼造 AppLink；原安装复验原群、撤回和资源归属。
func MessageResourceSource(ctx context.Context, c SDKConfig, chat string, a gc.Attachment) (string, error) {
	if c.AppID == "" || c.AppSecret == "" || (c.Domain != larkDomain && c.Domain != feishuDomain) {
		return "", ErrResourceAccess
	}
	client := larksdk.NewClient(c.AppID, c.AppSecret, larksdk.WithOpenBaseUrl(c.Domain), larksdk.WithHttpClient(safehttp.NewWithTransport(resourceTransport{}, 20*time.Second, true)))
	return messageResourceSource(ctx, client, c.Domain, chat, a)
}

func messageResourceSource(ctx context.Context, client *larksdk.Client, domain, chat string, a gc.Attachment) (string, error) {
	resp, err := client.Im.Message.Get(ctx, im.NewGetMessageReqBuilder().MessageId(a.MessageID).Build())
	if err != nil {
		return "", errors.New("lark.source_check_unavailable")
	}
	if resp == nil || !resp.Success() || resp.Data == nil {
		return "", ErrResourceAccess
	}
	for _, m := range resp.Data.Items {
		if m == nil || m.MessageId == nil || *m.MessageId != a.MessageID {
			continue
		}
		return resourceMessageLink(m, domain, chat, a.ResourceKey)
	}
	return "", ErrResourceAccess
}

func resourceMessageLink(m *im.Message, domain, chat, key string) (string, error) {
	if m.Deleted == nil || *m.Deleted || m.ChatId == nil || *m.ChatId != chat || m.Body == nil || m.Body.Content == nil {
		return "", ErrResourceAccess
	}
	var content any
	if json.Unmarshal([]byte(*m.Body.Content), &content) != nil || !containsResource(content, key) {
		return "", ErrResourceAccess
	}
	if m.MessageAppLink == nil {
		return "", nil
	}
	return validatedMessageLink(domain, *m.MessageAppLink)
}

func containsResource(v any, key string) bool {
	switch value := v.(type) {
	case map[string]any:
		for name, item := range value {
			if resourceFieldMatches(name, item, key) || containsResource(item, key) {
				return true
			}
		}
	case []any:
		for _, item := range value {
			if containsResource(item, key) {
				return true
			}
		}
	}
	return false
}

func resourceFieldMatches(name string, value any, key string) bool {
	return (name == "file_key" || name == "image_key") && value == key
}

func validatedMessageLink(domain, link string) (string, error) {
	parsed, err := url.Parse(link)
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || parsed.Fragment != "" {
		return "", ErrResourceAccess
	}
	host := "applink.larksuite.com"
	if domain == feishuDomain {
		host = "applink.feishu.cn"
	}
	if parsed.Host != host || (parsed.Path != "/client/message/open" && parsed.Path != "/client/message/link/open") {
		return "", ErrResourceAccess
	}
	return link, nil
}
