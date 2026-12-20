package nativereport

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"
)

// Lark 使用官方 MCP 的 snake 工具名，每次请求强制用户身份。
// 服务端还必须配置 token-mode=user_access_token，禁止 auto 回退租户 token。
type Lark struct{ Caller Caller }

func (l Lark) Create(ctx context.Context, v Version, markdown string) (Document, error) {
	raw, err := l.Caller.Call(ctx, "docx_builtin_import", larkImportArguments(v, markdown))
	if err != nil {
		return Document{}, ErrUnknown
	}
	doc, err := larkDocument(raw)
	if err != nil {
		return doc, err
	}
	u, _ := url.Parse(doc.URL)
	if v.Scope.APIDomain == "https://open.feishu.cn" && !documentHost(u, "feishu.cn") {
		return Document{}, ErrUnknown
	}
	if v.Scope.APIDomain == "https://open.larksuite.com" && !documentHost(u, "larksuite.com") {
		return Document{}, ErrUnknown
	}
	return doc, nil
}

func larkImportArguments(v Version, markdown string) map[string]any {
	name := []rune(fmt.Sprintf("%s v%d", v.Title, v.Number))
	if len(name) > 27 {
		name = name[:27]
	}
	return map[string]any{
		"data": map[string]any{"markdown": markdown, "file_name": string(name)}, "useUAT": true,
	}
}

// 先检查实际 JSON 大小，避免官方默认 HTTP body 上限在副作用声明后才拒绝正文。
func (l Lark) Validate(v Version, markdown string) error {
	raw, err := json.Marshal(larkImportArguments(v, markdown))
	if err != nil || len(raw) > 96<<10 {
		return ErrDocumentSize
	}
	return nil
}

func larkDocument(raw json.RawMessage) (Document, error) {
	var data struct {
		Result struct {
			Token  string `json:"token"`
			URL    string `json:"url"`
			Type   string `json:"type"`
			Status *int   `json:"job_status"`
		} `json:"result"`
	}
	if json.Unmarshal(raw, &data) != nil || data.Result.Status == nil || *data.Result.Status != 0 || data.Result.Type != "docx" || !documentURL(data.Result.URL, data.Result.Token) {
		return Document{}, ErrUnknown
	}
	return Document{ID: data.Result.Token, URL: data.Result.URL}, nil
}

// EnsureRead 先读后写，并回查群授权。重复调用不会重复创建文档。
func (l Lark) EnsureRead(ctx context.Context, v Version) error {
	readable, err := l.hasGroup(ctx, v)
	if err != nil {
		return err
	}
	if readable {
		return nil
	}
	_, err = l.Caller.Call(ctx, "drive_v1_permissionMember_create", map[string]any{
		"path":   map[string]any{"token": v.DocumentID},
		"params": map[string]any{"type": "docx", "need_notification": false},
		"data":   map[string]any{"member_type": "openchat", "member_id": v.Scope.ExternalChatID, "perm": "view", "type": "chat"},
		"useUAT": true,
	})
	if err != nil {
		return ErrPermission
	}
	readable, err = l.hasGroup(ctx, v)
	if err != nil || !readable {
		return ErrPermission
	}
	return nil
}

func (l Lark) hasGroup(ctx context.Context, v Version) (bool, error) {
	raw, err := l.Caller.Call(ctx, "drive_v1_permissionMember_list", map[string]any{
		"path": map[string]any{"token": v.DocumentID}, "params": map[string]any{"type": "docx"}, "useUAT": true,
	})
	if err != nil {
		return false, ErrPermission
	}
	var data struct {
		Members []struct {
			Type string `json:"member_type"`
			ID   string `json:"member_id"`
			Perm string `json:"perm"`
		} `json:"members"`
	}
	if json.Unmarshal(raw, &data) != nil {
		return false, ErrPermission
	}
	for _, m := range data.Members {
		if m.Type == "openchat" && m.ID == v.Scope.ExternalChatID && (m.Perm == "view" || m.Perm == "edit" || m.Perm == "full_access") {
			return true, nil
		}
	}
	return false, nil
}

func documentURL(raw, token string) bool {
	u, err := url.Parse(raw)
	if err != nil || !validDocumentAddress(u) || !utf8.ValidString(token) || token == "" {
		return false
	}
	return u.Path == "/docx/"+token
}

func validDocumentAddress(u *url.URL) bool {
	if u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Port() != "" {
		return false
	}
	return documentHost(u, "larksuite.com") || documentHost(u, "feishu.cn")
}

func documentHost(u *url.URL, domain string) bool {
	host := strings.ToLower(u.Hostname())
	return host == domain || strings.HasSuffix(host, "."+domain)
}
