package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
)

// PresenceFacts 是供应商成员查询已经返回的事实，不是调用方声明。
type PresenceFacts struct {
	HasBot    bool
	Scopes    []string
	InChat    bool
	Forbidden bool
	Unknown   bool
}

// DecidePresence 把已核对的 Slack 事实映射为参与状态。
// 已入群且具备 chat:write 时允许后续发送；本函数本身不调用 chat.postMessage。
func DecidePresence(facts PresenceFacts) (state string, sendAllowed bool) {
	if !facts.HasBot {
		return "internal", false
	}
	if facts.Unknown {
		return "joining", false
	}
	if !hasScope(facts.Scopes, "chat:write") || facts.Forbidden {
		return "action_required", false
	}
	if facts.InChat {
		return "joined", true
	}
	return "joining", false
}

func hasScope(scopes []string, want string) bool {
	for _, scope := range scopes {
		if scope == want {
			return true
		}
	}
	return false
}

// Observation 是 auth.test 与 conversations.members / conversations.join 的结果。
type Observation struct {
	HasBot    bool
	Scopes    []string
	InChat    bool
	CanJoin   bool
	Forbidden bool
	Unknown   bool
	BotUserID string
}

// Client 调用 Slack Web API。BaseURL 为空时使用官方地址；测试把 BaseURL 指到 fixture。
type Client struct {
	BaseURL string
	HTTP    *http.Client
}

func (c Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return safehttp.NewWithHeaderTimeout(10*time.Second, 10*time.Second, true)
}

func (c Client) base() string {
	if strings.TrimSpace(c.BaseURL) == "" {
		return "https://slack.com/api"
	}
	return strings.TrimRight(c.BaseURL, "/")
}

// InspectPresence 用当前 Bot Token 读取身份、scope 和成员，不邀请、不发消息。
func (c Client) InspectPresence(ctx context.Context, token, channel string) (Observation, error) {
	token, channel = strings.TrimSpace(token), strings.TrimSpace(channel)
	if token == "" || channel == "" {
		return Observation{}, errInvalidPresence
	}
	header, raw, unknown := c.call(ctx, token, http.MethodPost, "auth.test", []byte(`{}`))
	if unknown {
		return Observation{HasBot: true, Unknown: true}, nil
	}
	var auth struct {
		OK     bool   `json:"ok"`
		Error  string `json:"error"`
		UserID string `json:"user_id"`
	}
	if json.Unmarshal(raw, &auth) != nil || !auth.OK || auth.UserID == "" {
		if auth.Error == "missing_scope" || auth.Error == "invalid_auth" || auth.Error == "not_authed" {
			return Observation{HasBot: true, Forbidden: true}, nil
		}
		return Observation{HasBot: true, Unknown: true}, nil
	}
	obs := Observation{HasBot: true, BotUserID: auth.UserID, Scopes: splitScopes(header.Get("X-OAuth-Scopes"))}
	members, status := c.members(ctx, token, channel)
	switch status {
	case presenceUnknown:
		obs.Unknown = true
	case presenceForbidden:
		obs.Forbidden = true
	case presenceAbsent:
		obs.CanJoin = hasScope(obs.Scopes, "chat:write") && hasScope(obs.Scopes, "channels:join")
	case presencePresent:
		obs.InChat = true
	}
	if !contains(members, auth.UserID) && status == presencePresent {
		obs.InChat = false
		obs.CanJoin = hasScope(obs.Scopes, "chat:write") && hasScope(obs.Scopes, "channels:join")
	}
	if status == presencePresent && contains(members, auth.UserID) {
		obs.InChat = true
		obs.CanJoin = false
	}
	return obs, nil
}

// EnsurePresence 只在公开频道缺少成员且具备 channels:join 时调用 conversations.join。
// 调用前应先 Inspect。响应丢失后必须先 Observe，不能换 Bot 重试。
func (c Client) EnsurePresence(ctx context.Context, token, channel, botUserID string) (Observation, error) {
	token, channel, botUserID = strings.TrimSpace(token), strings.TrimSpace(channel), strings.TrimSpace(botUserID)
	if token == "" || channel == "" || botUserID == "" {
		return Observation{}, errInvalidPresence
	}
	body, _ := json.Marshal(map[string]string{"channel": channel})
	_, raw, unknown := c.call(ctx, token, http.MethodPost, "conversations.join", body)
	if unknown {
		return Observation{HasBot: true, BotUserID: botUserID, Unknown: true}, nil
	}
	var joined struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if json.Unmarshal(raw, &joined) != nil {
		return Observation{HasBot: true, BotUserID: botUserID, Unknown: true}, nil
	}
	if !joined.OK && joined.Error != "already_in_channel" {
		if joined.Error == "missing_scope" || joined.Error == "method_not_supported_for_channel_type" || joined.Error == "is_archived" || joined.Error == "restricted_action" {
			return Observation{HasBot: true, BotUserID: botUserID, Forbidden: true}, nil
		}
		return Observation{HasBot: true, BotUserID: botUserID, Unknown: true}, nil
	}
	return c.ObservePresence(ctx, token, channel, botUserID)
}

// ObservePresence 重新读取成员。确认前保持 unknown，不发送消息。
func (c Client) ObservePresence(ctx context.Context, token, channel, botUserID string) (Observation, error) {
	token, channel, botUserID = strings.TrimSpace(token), strings.TrimSpace(channel), strings.TrimSpace(botUserID)
	if token == "" || channel == "" || botUserID == "" {
		return Observation{}, errInvalidPresence
	}
	obs := Observation{HasBot: true, BotUserID: botUserID}
	members, status := c.members(ctx, token, channel)
	switch status {
	case presenceUnknown:
		obs.Unknown = true
	case presenceForbidden:
		obs.Forbidden = true
	case presencePresent:
		obs.InChat = contains(members, botUserID)
		if !obs.InChat {
			obs.Unknown = true
		}
	case presenceAbsent:
		obs.InChat = false
	}
	header, raw, unknown := c.call(ctx, token, http.MethodPost, "auth.test", []byte(`{}`))
	if unknown {
		obs.Unknown = true
		obs.Scopes = nil
		return obs, nil
	}
	var auth struct {
		OK     bool   `json:"ok"`
		Error  string `json:"error"`
		UserID string `json:"user_id"`
	}
	if json.Unmarshal(raw, &auth) != nil || !auth.OK || auth.UserID == "" || auth.UserID != botUserID {
		if auth.Error == "missing_scope" || auth.Error == "invalid_auth" || auth.Error == "not_authed" {
			obs.Forbidden = true
		} else {
			obs.Unknown = true
		}
		obs.Scopes = nil
		return obs, nil
	}
	obs.Scopes = splitScopes(header.Get("X-OAuth-Scopes"))
	if obs.Scopes == nil {
		obs.Scopes = []string{}
	}
	return obs, nil
}

type presenceStatus int

const (
	presenceUnknown presenceStatus = iota
	presenceForbidden
	presenceAbsent
	presencePresent
)

func (c Client) members(ctx context.Context, token, channel string) ([]string, presenceStatus) {
	_, raw, unknown := c.call(ctx, token, http.MethodGet, "conversations.members?channel="+url.QueryEscape(channel), nil)
	if unknown {
		return nil, presenceUnknown
	}
	var body struct {
		OK      bool     `json:"ok"`
		Error   string   `json:"error"`
		Members []string `json:"members"`
	}
	if json.Unmarshal(raw, &body) != nil {
		return nil, presenceUnknown
	}
	if !body.OK {
		switch body.Error {
		case "missing_scope", "not_allowed", "restricted_action":
			return nil, presenceForbidden
		case "not_in_channel", "channel_not_found":
			return nil, presenceAbsent
		default:
			return nil, presenceUnknown
		}
	}
	return body.Members, presencePresent
}

func (c Client) call(ctx context.Context, token, method, path string, body []byte) (http.Header, []byte, bool) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base()+"/"+path, reader)
	if err != nil {
		return nil, nil, true
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, nil, true
	}
	defer resp.Body.Close()
	raw, err := safeio.ReadAllLimit(resp.Body, maxBody)
	if err != nil || resp.StatusCode != http.StatusOK {
		return nil, nil, true
	}
	return resp.Header, raw, false
}

func splitScopes(header string) []string {
	fields := strings.FieldsFunc(header, func(r rune) bool { return r == ',' || r == ' ' })
	out := make([]string, 0, len(fields))
	for _, field := range fields {
		if field != "" {
			out = append(out, field)
		}
	}
	return out
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

var errInvalidPresence = errors.New("invalid slack presence request")
