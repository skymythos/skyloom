package cliproxy

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
)

func (c *Client) checkBoundChatPreRequest(ctx context.Context, access Access, input *http.Request, body []byte) error {
	rawPath := input.URL.Path
	if !strings.HasPrefix(rawPath, "/open-apis/im/") {
		return nil
	}
	if allowed, needsMsgCheck, msgID := classifyBoundChatIMPath(input, body, access.BoundChatID); !allowed {
		return ErrForbidden
	} else if needsMsgCheck {
		return c.verifyMessageInChat(ctx, access, msgID, access.BoundChatID)
	}
	return nil
}

func classifyBoundChatIMPath(r *http.Request, body []byte, boundChat string) (allowed bool, needsMsgCheck bool, msgID string) {
	if boundChat == "" {
		return false, false, ""
	}
	p := r.URL.Path
	switch p {
	case "/open-apis/im/v1/messages":
		return boundChatMessagesRoot(r, body, boundChat), false, ""
	case "/open-apis/im/v1/messages/search":
		return r.Method == http.MethodPost && scopedSearch(body, boundChat), false, ""
	case "/open-apis/im/v1/chats":
		return false, false, ""
	}
	if strings.HasPrefix(p, "/open-apis/im/v1/chats/") {
		return boundChatTarget(p, "/open-apis/im/v1/chats/", boundChat), false, ""
	}
	if strings.HasPrefix(p, "/open-apis/im/v1/threads/") && strings.HasSuffix(p, "/messages") {
		return r.Method == http.MethodGet, false, ""
	}
	if strings.HasPrefix(p, "/open-apis/im/v1/messages/") {
		return classifyBoundChatMessagePath(r.Method, p)
	}
	return false, false, ""
}

func boundChatMessagesRoot(r *http.Request, body []byte, boundChat string) bool {
	if r.Method == http.MethodGet {
		return originalHistory(r, boundChat)
	}
	if r.Method != http.MethodPost {
		return false
	}
	if r.URL.Query().Get("receive_id_type") != "chat_id" {
		return false
	}
	var payload struct {
		ReceiveID string `json:"receive_id"`
	}
	return json.Unmarshal(body, &payload) == nil && payload.ReceiveID == boundChat
}

func boundChatTarget(fullPath, prefix, boundChat string) bool {
	rest := strings.TrimPrefix(fullPath, prefix)
	id, _, _ := strings.Cut(rest, "/")
	return id != "" && id == boundChat
}

func classifyBoundChatMessagePath(method, fullPath string) (allowed bool, needsMsgCheck bool, msgID string) {
	rest := strings.TrimPrefix(fullPath, "/open-apis/im/v1/messages/")
	id, _, hasSub := strings.Cut(rest, "/")
	if id == "" || id == "search" || id == "batch_delete" || id == "batch_send" {
		return false, false, ""
	}
	if !hasSub && method == http.MethodGet {
		return true, false, ""
	}
	return true, true, id
}

func (c *Client) verifyMessageInChat(ctx context.Context, access Access, msgID, boundChat string) error {
	lookup, err := providerRequest(ctx, access.Provider, http.MethodGet, nil)
	if err != nil {
		return ErrForbidden
	}
	lookup.URL.Path = "/open-apis/im/v1/messages/" + msgID
	lookup.Header.Set("Authorization", "Bearer "+access.Token)
	resp, err := c.perform(lookup)
	if err != nil || resp.Status < 200 || resp.Status >= 300 {
		return ErrForbidden
	}
	if !groupResponse(resp.Body, boundChat) {
		return ErrForbidden
	}
	return nil
}

func (c *Client) checkBoundChatResponse(ctx context.Context, access Access, rawPath string, body []byte) ([]byte, error) {
	if !strings.HasPrefix(rawPath, "/open-apis/im/") {
		return body, nil
	}
	if rawPath == "/open-apis/im/v1/messages/search" {
		if err := c.verifySearchResults(ctx, access, body); err != nil {
			return nil, err
		}
		return body, nil
	}
	if strings.HasPrefix(rawPath, "/open-apis/im/v1/threads/") && strings.HasSuffix(rawPath, "/messages") {
		if !groupResponse(body, access.BoundChatID) {
			return nil, ErrForbidden
		}
		return body, nil
	}
	if rest, ok := strings.CutPrefix(rawPath, "/open-apis/im/v1/messages/"); ok {
		if !strings.Contains(rest, "/") && !groupResponse(body, access.BoundChatID) {
			return nil, ErrForbidden
		}
	}
	return body, nil
}
