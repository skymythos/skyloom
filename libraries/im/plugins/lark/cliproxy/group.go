package cliproxy

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
)

// 共享群保留原群只读边界，不把本人能读取推导为整个群能接收。
func groupRequest(r *http.Request, body []byte, group string) bool {
	if group == "" {
		return false
	}
	switch r.URL.Path {
	case "/open-apis/authen/v1/user_info":
		return r.Method == http.MethodGet
	case "/open-apis/im/v1/messages/search":
		return r.Method == http.MethodPost && scopedSearch(body, group)
	case "/open-apis/im/v1/messages":
		return originalHistory(r, group)
	default:
		return r.Method == http.MethodGet && messageReadPath(r.URL.Path)
	}
}
func scopedSearch(body []byte, group string) bool {
	var input struct {
		Filter struct {
			ChatIDs []string `json:"chat_ids"`
		} `json:"filter"`
	}
	return json.Unmarshal(body, &input) == nil && len(input.Filter.ChatIDs) == 1 && input.Filter.ChatIDs[0] == group
}
func originalHistory(r *http.Request, group string) bool {
	return r.Method == http.MethodGet && r.URL.Query().Get("container_id_type") == "chat" && r.URL.Query().Get("container_id") == group
}
func messageReadPath(path string) bool {
	return strings.HasPrefix(path, "/open-apis/im/v1/messages/") || strings.HasPrefix(path, "/open-apis/im/v1/threads/") && strings.HasSuffix(path, "/messages")
}

func (c *Client) checkGroupResponse(ctx context.Context, access Access, path string, body []byte) ([]byte, error) {
	switch path {
	case "/open-apis/authen/v1/user_info":
		return minimalUserInfo(body)
	case "/open-apis/im/v1/messages/search":
		if err := c.verifySearchResults(ctx, access, body); err != nil {
			return nil, err
		}
		return body, nil
	default:
		if !groupResponse(body, access.GroupChatID) {
			return nil, ErrForbidden
		}
		return body, nil
	}
}

// 官方 CLI 仅需 open_id/tenant_key 验证身份，邮箱、手机号及扩展资料不进入群执行。
func minimalUserInfo(body []byte) ([]byte, error) {
	var value struct {
		Code *int `json:"code"`
		Data struct {
			OpenID    string `json:"open_id"`
			TenantKey string `json:"tenant_key"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &value) != nil || value.Code == nil {
		return nil, ErrForbidden
	}
	if *value.Code != 0 || value.Data.OpenID == "" || value.Data.TenantKey == "" {
		return nil, ErrForbidden
	}
	return json.Marshal(value)
}

type message struct {
	MessageID string `json:"message_id"`
	ChatID    string `json:"chat_id"`
	MetaData  struct {
		MessageID string `json:"message_id"`
	} `json:"meta_data"`
}
type messagePage struct {
	Code *int `json:"code"`
	Data struct {
		Items    []message `json:"items"`
		Messages []message `json:"messages"`
	} `json:"data"`
}

func decodePage(body []byte) (messagePage, error) {
	var page messagePage
	if json.Unmarshal(body, &page) != nil || page.Code == nil {
		return messagePage{}, ErrForbidden
	}
	return page, nil
}
func groupResponse(body []byte, group string) bool {
	page, err := decodePage(body)
	if err != nil {
		return false
	}
	if *page.Code != 0 {
		return true
	}
	messages := page.Data.Items
	if messages == nil {
		messages = page.Data.Messages
	}
	if messages == nil {
		return false
	}
	for _, item := range messages {
		if item.ChatID != group {
			return false
		}
	}
	return true
}
