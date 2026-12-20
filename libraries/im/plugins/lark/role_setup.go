package lark

import (
	"context"
	"encoding/json"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	channeltypes "github.com/larksuite/oapi-sdk-go/v3/channel/types"
)

func renderRoleSetup(reply imgateway.Reply) (string, error) {
	c := reply.Setup
	if !c.Valid() || reply.Streaming || reply.View != nil || reply.Interaction != nil {
		return "", imgateway.ErrInvalid
	}
	options := make([]any, 0, len(c.Options))
	for _, o := range c.Options {
		options = append(options, map[string]any{"text": map[string]any{"tag": "plain_text", "content": o.Label}, "value": o.Value})
	}
	raw, err := json.Marshal(map[string]any{
		"schema": "2.0", "config": map[string]any{"update_multi": true},
		"header": map[string]any{"title": map[string]any{"tag": "plain_text", "content": c.Title}},
		"body": map[string]any{"elements": []any{
			map[string]any{"tag": "markdown", "content": escapeCardText(reply.Text)},
			map[string]any{"tag": "select_static", "placeholder": map[string]any{"tag": "plain_text", "content": c.Prompt}, "options": options,
				"value": map[string]any{"action": "role_setup", "token": c.Token}},
		}},
	})
	if err != nil || len(raw) > platformCardLimitBytes {
		return "", imgateway.ErrInvalid
	}
	return string(raw), nil
}

func (a *SDKAdapter) handleRoleSetup(ctx context.Context, e *channeltypes.CardActionEvent) error {
	if !a.roleGateOpen() {
		return imgateway.ErrIdentityUnverified
	}
	if a.config.RoleSetup == nil || e == nil || e.Operator.OpenID == "" || e.Operator.OpenID == a.config.RoleIngress.ExternalBotID {
		return imgateway.ErrForbidden
	}
	if len(e.Action.Value) != 2 || actionValue(e.Action.Value, "action") != "role_setup" || len(e.Action.FormValue) != 0 || e.Action.InputValue != "" || len(e.Action.Options) != 0 {
		return imgateway.ErrInvalid
	}
	action := imgateway.RoleSetupAction{Role: a.config.RoleIngress, Provider: a.config.Provider, ChatID: e.ChatID, MessageID: e.MessageID, SenderID: e.Operator.OpenID, Token: actionValue(e.Action.Value, "token"), Value: e.Action.Option}
	if !action.Valid() {
		return imgateway.ErrInvalid
	}
	return a.config.RoleSetup.HandleRoleSetup(ctx, action)
}
