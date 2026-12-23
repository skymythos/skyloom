package imgateway

import (
	"context"
	"strings"
)

// RoleCardActionEvent 表示带角色连接围栏的卡片交互事件。
// Role 与 Provider/TenantID 均由适配器从冻结配置注入，不来自外部回调载荷。
type RoleCardActionEvent struct {
	Role              RoleIngress `json:"role"`
	Provider          string      `json:"provider"`
	TenantID          string      `json:"tenantId"`
	ExternalChatID    string      `json:"externalChatId"`
	ExternalMessageID string      `json:"externalMessageId"`
	SenderExternalID  string      `json:"senderExternalId"`
	SenderOpenID      string      `json:"senderOpenId,omitempty"`
	SenderUserID      string      `json:"senderUserId,omitempty"`
	SenderUnionID     string      `json:"senderUnionId,omitempty"`
	SenderTenantKey   string      `json:"senderTenantKey,omitempty"`
	EventID           string      `json:"eventId"`
	Action            CardAction  `json:"action"`
}

// Valid 校验角色卡片动作具备完整且激活的冻结身份，且 Action 形状合法。
func (e RoleCardActionEvent) Valid() bool {
	active, err := e.Role.Mode()
	if err != nil || !active {
		return false
	}
	if strings.TrimSpace(e.Provider) == "" || strings.TrimSpace(e.TenantID) == "" || e.TenantID != e.Role.ExternalScope {
		return false
	}
	if strings.TrimSpace(e.ExternalChatID) == "" || strings.TrimSpace(e.ExternalMessageID) == "" || strings.TrimSpace(e.SenderExternalID) == "" {
		return false
	}
	return ValidCardAction(CardActionEvent{
		Provider:          e.Provider,
		TenantID:          e.TenantID,
		ExternalChatID:    e.ExternalChatID,
		ExternalMessageID: e.ExternalMessageID,
		SenderExternalID:  e.SenderExternalID,
		EventID:           e.EventID,
		Action:            e.Action,
	})
}

// RoleCardActionHandler 处理已通过角色连接身份与围栏核验的卡片回调动作。
type RoleCardActionHandler interface {
	HandleRoleCardAction(context.Context, RoleCardActionEvent) error
}
