package lark

import (
	"context"
	"errors"
	"strings"

	lark "github.com/larksuite/oapi-sdk-go/v3"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

// PresenceFacts 是成员查询和租户授权接口已经返回的事实。
type PresenceFacts struct {
	HasBot    bool
	Scopes    []string
	InChat    bool
	Forbidden bool
	Unknown   bool
}

// DecidePresence 只在官方成员事实为在群、且授权事实包含发消息 scope 时允许后续发送。
// 本函数不调用发消息接口。未知、仅群可见、或没有发送 scope 时 sendAllowed 为假。
func DecidePresence(facts PresenceFacts) (state string, sendAllowed bool) {
	if !facts.HasBot {
		return "internal", false
	}
	if facts.Unknown {
		return "joining", false
	}
	if facts.Forbidden || !hasSendScope(facts.Scopes) {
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

func hasSendScope(scopes []string) bool {
	return hasScope(scopes, "im:message") || hasScope(scopes, "im:message:send_as_bot")
}

func hasJoinScope(scopes []string) bool {
	return hasScope(scopes, "im:chat") || hasScope(scopes, "im:chat:update") || hasScope(scopes, "im:chat.members:write_only")
}

// Observation 分开记录授权 scope 与是否在群。Chat.Get 成功只表示群可读。
type Observation struct {
	HasBot    bool
	Scopes    []string
	InChat    bool
	CanJoin   bool
	Forbidden bool
	Unknown   bool
}

// Client 使用官方 SDK。BaseURL 为空时走飞书开放平台；测试传入 httptest 地址。
type Client struct{ BaseURL string }

func (c Client) api(appID, appSecret string) *lark.Client {
	if strings.TrimSpace(c.BaseURL) == "" {
		return lark.NewClient(appID, appSecret)
	}
	return lark.NewClient(appID, appSecret, lark.WithOpenBaseUrl(c.BaseURL))
}

// InspectPresence 读取租户已授予的 scope、群是否可读，以及当前应用是否在群内。不拉人、不发消息。
func (c Client) InspectPresence(ctx context.Context, appID, appSecret, chatID string) (Observation, error) {
	return c.readPresence(ctx, appID, appSecret, chatID, true)
}

// EnsurePresence 调用 ChatMembers.Create 把当前应用拉入指定群。
// 创建响应成功或丢失都不能当作已入群；随后必须用 is_in_chat 和授权 scope 重新观察。
func (c Client) EnsurePresence(ctx context.Context, appID, appSecret, chatID string) (Observation, error) {
	appID, appSecret, chatID = strings.TrimSpace(appID), strings.TrimSpace(appSecret), strings.TrimSpace(chatID)
	if appID == "" || appSecret == "" || chatID == "" {
		return Observation{}, errInvalidPresence
	}
	resp, err := c.api(appID, appSecret).Im.V1.ChatMembers.Create(ctx, larkim.NewCreateChatMembersReqBuilder().ChatId(chatID).MemberIdType("app_id").Body(&larkim.CreateChatMembersReqBody{IdList: []string{appID}}).Build())
	if err != nil || resp == nil {
		return Observation{HasBot: true, Unknown: true}, nil
	}
	if !resp.Success() {
		if permissionDenied(resp.Code) {
			return Observation{HasBot: true, Forbidden: true}, nil
		}
		return Observation{HasBot: true, Unknown: true}, nil
	}
	return c.ObservePresence(ctx, appID, appSecret, chatID)
}

// ObservePresence 重新读取授权 scope 和 is_in_chat。任一未知都保持 unknown，不发消息。
func (c Client) ObservePresence(ctx context.Context, appID, appSecret, chatID string) (Observation, error) {
	return c.readPresence(ctx, appID, appSecret, chatID, false)
}

func (c Client) readPresence(ctx context.Context, appID, appSecret, chatID string, allowJoin bool) (Observation, error) {
	appID, appSecret, chatID = strings.TrimSpace(appID), strings.TrimSpace(appSecret), strings.TrimSpace(chatID)
	if appID == "" || appSecret == "" || chatID == "" {
		return Observation{}, errInvalidPresence
	}
	api := c.api(appID, appSecret)
	scopes, scopeState := c.grantedScopes(ctx, api)
	if scopeState == presenceForbidden {
		return Observation{HasBot: true, Forbidden: true}, nil
	}
	if scopeState != presenceKnown {
		return Observation{HasBot: true, Unknown: true}, nil
	}
	inChat, memberState := c.membership(ctx, api, chatID)
	if memberState == presenceForbidden {
		return Observation{HasBot: true, Scopes: scopes, Forbidden: true}, nil
	}
	obs := Observation{HasBot: true, Scopes: scopes}
	if memberState != presenceKnown {
		obs.Unknown = true
		return obs, nil
	}
	obs.InChat = inChat
	if allowJoin && !inChat && c.chatReadable(ctx, api, chatID) && hasJoinScope(scopes) {
		obs.CanJoin = true
	}
	return obs, nil
}

type presenceFact int

const (
	presenceUnknown presenceFact = iota
	presenceKnown
	presenceForbidden
)

// scopeGranted 是官方 application/v6 Scope.grant_status 的已授权值。未授权、缺字段或其它值都不是发送许可。
const scopeGranted = 1

func (c Client) grantedScopes(ctx context.Context, api *lark.Client) ([]string, presenceFact) {
	resp, err := api.Application.Scope.List(ctx)
	if err != nil || resp == nil {
		return nil, presenceUnknown
	}
	if !resp.Success() {
		if permissionDenied(resp.Code) {
			return nil, presenceForbidden
		}
		return nil, presenceUnknown
	}
	if resp.Data == nil {
		return nil, presenceUnknown
	}
	scopes := make([]string, 0, len(resp.Data.Scopes))
	for _, item := range resp.Data.Scopes {
		if item == nil || item.ScopeName == nil || item.GrantStatus == nil || *item.GrantStatus != scopeGranted {
			continue
		}
		name := strings.TrimSpace(*item.ScopeName)
		if name != "" {
			scopes = append(scopes, name)
		}
	}
	return scopes, presenceKnown
}

func (c Client) membership(ctx context.Context, api *lark.Client, chatID string) (bool, presenceFact) {
	resp, err := api.Im.V1.ChatMembers.IsInChat(ctx, larkim.NewIsInChatChatMembersReqBuilder().ChatId(chatID).Build())
	if err != nil || resp == nil {
		return false, presenceUnknown
	}
	if !resp.Success() {
		if permissionDenied(resp.Code) {
			return false, presenceForbidden
		}
		return false, presenceUnknown
	}
	if resp.Data == nil || resp.Data.IsInChat == nil {
		return false, presenceUnknown
	}
	return *resp.Data.IsInChat, presenceKnown
}

func (c Client) chatReadable(ctx context.Context, api *lark.Client, chatID string) bool {
	resp, err := api.Im.V1.Chat.Get(ctx, larkim.NewGetChatReqBuilder().ChatId(chatID).Build())
	return err == nil && resp != nil && resp.Success() && resp.Data != nil
}

func permissionDenied(code int) bool {
	switch code {
	case 99991672, 99991663, 99991664:
		return true
	default:
		return false
	}
}

var errInvalidPresence = errors.New("invalid lark presence request")
