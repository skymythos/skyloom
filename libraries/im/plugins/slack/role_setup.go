package slack

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func setupBlocks(reply imgateway.Reply) []any {
	c := reply.Setup
	plain := func(s string) any { return map[string]any{"type": "plain_text", "text": s} }
	options := make([]any, 0, len(c.Options))
	for _, o := range c.Options {
		options = append(options, map[string]any{"text": plain(o.Label), "value": o.Value})
	}
	return []any{
		map[string]any{"type": "header", "text": plain(c.Title)},
		map[string]any{"type": "section", "text": plain(reply.Text)},
		map[string]any{"type": "actions", "elements": []any{map[string]any{"type": "static_select", "action_id": "fusion_setup:" + c.Token, "placeholder": plain(c.Prompt), "options": options}}},
	}
}

// serveSetupAction 的调用方已校验原始 form body 的 Slack 签名及时间窗。
// 这里只持久受理动作，项目查询和任务恢复留给 worker，避免在 3 秒 ACK 窗口中执行。
func (a *Adapter) serveSetupAction(w http.ResponseWriter, r *http.Request, body []byte) {
	form, err := url.ParseQuery(string(body))
	if err != nil || len(form) != 1 || len(form["payload"]) != 1 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	w.WriteHeader(a.handleInteractiveJSON(r.Context(), []byte(form.Get("payload"))))
}

type slackInteractivePayload struct {
	Type string `json:"type"`
	App  string `json:"api_app_id"`
	Team struct {
		ID string `json:"id"`
	} `json:"team"`
	User struct {
		ID string `json:"id"`
	} `json:"user"`
	Channel struct {
		ID string `json:"id"`
	} `json:"channel"`
	Container struct {
		Type    string `json:"type"`
		Message string `json:"message_ts"`
		Channel string `json:"channel_id"`
	} `json:"container"`
	Actions []slackInteractiveAction `json:"actions"`
}

type slackInteractiveAction struct {
	Type     string `json:"type"`
	ID       string `json:"action_id"`
	Value    string `json:"value"`
	ActionTS string `json:"action_ts"`
	Selected struct {
		Value string `json:"value"`
	} `json:"selected_option"`
}

func (a *Adapter) handleInteractiveJSON(ctx context.Context, payloadJSON []byte) int {
	var e slackInteractivePayload
	if json.Unmarshal(payloadJSON, &e) != nil {
		return http.StatusBadRequest
	}
	if !a.matchesInteractiveBase(e) {
		return http.StatusForbidden
	}
	item := e.Actions[0]
	if strings.HasPrefix(item.ID, "fusion_role:") {
		return a.handleRoleAction(ctx, e)
	}
	if a.cfg.RoleSetup == nil {
		return http.StatusForbidden
	}
	token, ok := strings.CutPrefix(item.ID, "fusion_setup:")
	action := imgateway.RoleSetupAction{Role: a.cfg.RoleIngress, Provider: "slack", ChatID: e.Channel.ID, MessageID: e.Container.Message, SenderID: e.User.ID, Token: token, Value: item.Selected.Value}
	if !ok || item.Type != "static_select" || !action.Valid() {
		return http.StatusBadRequest
	}
	if !a.gate() || a.cfg.RoleSetup.HandleRoleSetup(ctx, action) != nil {
		return http.StatusServiceUnavailable
	}
	return http.StatusOK
}

func (a *Adapter) matchesInteractiveBase(e slackInteractivePayload) bool {
	return e.Type == "block_actions" &&
		e.App == a.cfg.AppID &&
		e.Team.ID == a.cfg.TenantID &&
		e.Container.Type == "message" &&
		e.Container.Channel == e.Channel.ID &&
		len(e.Actions) == 1 &&
		e.User.ID != a.effectiveBotUserID()
}

func (a *Adapter) handleRoleAction(ctx context.Context, e slackInteractivePayload) int {
	if a.cfg.RoleIngress.IsZero() {
		return a.handlePlatformCardAction(ctx, e)
	}
	if a.cfg.RoleActions == nil {
		return http.StatusForbidden
	}
	roleEvent, ok := a.buildRoleActionEvent(e)
	if !ok {
		return http.StatusBadRequest
	}
	if !a.gate() {
		return http.StatusServiceUnavailable
	}
	return a.dispatchRoleAction(ctx, e.Channel.ID, e.User.ID, roleEvent)
}

func (a *Adapter) buildRoleActionEvent(e slackInteractivePayload) (imgateway.RoleCardActionEvent, bool) {
	item := e.Actions[0]
	cardAction, ok := parseSlackCardAction(item, isAllowedSlackRoleAction)
	if !ok {
		return imgateway.RoleCardActionEvent{}, false
	}
	ev := imgateway.RoleCardActionEvent{
		Role:              a.cfg.RoleIngress,
		Provider:          "slack",
		TenantID:          a.cfg.TenantID,
		ExternalChatID:    e.Channel.ID,
		ExternalMessageID: e.Container.Message,
		SenderExternalID:  e.User.ID,
		EventID:           slackActionEventID(e.Container.Message, item.ActionTS),
		Action:            cardAction,
	}
	return ev, ev.Valid()
}

func (a *Adapter) dispatchRoleAction(ctx context.Context, channelID, userID string, ev imgateway.RoleCardActionEvent) int {
	err := a.cfg.RoleActions.HandleRoleCardAction(ctx, ev)
	if err == nil {
		return http.StatusOK
	}
	if msg, rejected := roleActionRejectionMessage(err); rejected {
		a.postEphemeralHint(ctx, channelID, userID, msg)
		return http.StatusOK
	}
	return http.StatusServiceUnavailable
}

func isAllowedSlackRoleAction(action string) bool {
	switch action {
	case "assistant_confirm", "assistant_cancel", "reply_regenerate", "reply_followup", "group_schedule_confirm", "group_schedule_reject", "interaction":
		return true
	default:
		return false
	}
}

func roleActionRejectionMessage(err error) (string, bool) {
	var rejection *imgateway.ActionRejection
	if errors.As(err, &rejection) && strings.TrimSpace(rejection.Message) != "" {
		return rejection.Message, true
	}
	switch {
	case errors.Is(err, imgateway.ErrNotFound):
		return "卡片已过期，请刷新后重试。", true
	case errors.Is(err, imgateway.ErrForbidden), errors.Is(err, imgateway.ErrConflict):
		return "操作未被接受，请查看最新卡片。", true
	case errors.Is(err, imgateway.ErrInvalid):
		return "操作参数无效，请重试。", true
	default:
		return "", false
	}
}

func (a *Adapter) postEphemeralHint(ctx context.Context, channelID, userID, text string) {
	raw, err := json.Marshal(map[string]any{
		"channel": channelID,
		"user":    userID,
		"text":    text,
	})
	if err != nil {
		return
	}
	var out struct {
		OK bool `json:"ok"`
	}
	_ = a.api(ctx, http.MethodPost, "chat.postEphemeral", raw, &out)
}
