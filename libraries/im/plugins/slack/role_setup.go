package slack

import (
	"encoding/json"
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
	var e struct {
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
		Actions []struct {
			Type     string `json:"type"`
			ID       string `json:"action_id"`
			Selected struct {
				Value string `json:"value"`
			} `json:"selected_option"`
		} `json:"actions"`
	}
	if json.Unmarshal([]byte(form.Get("payload")), &e) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if e.Type != "block_actions" || e.App != a.cfg.AppID || e.Team.ID != a.cfg.TenantID || e.Container.Type != "message" || e.Container.Channel != e.Channel.ID || len(e.Actions) != 1 || e.User.ID == a.cfg.RoleIngress.ExternalBotID || a.cfg.RoleSetup == nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	item := e.Actions[0]
	token, ok := strings.CutPrefix(item.ID, "fusion_setup:")
	action := imgateway.RoleSetupAction{Role: a.cfg.RoleIngress, Provider: "slack", ChatID: e.Channel.ID, MessageID: e.Container.Message, SenderID: e.User.ID, Token: token, Value: item.Selected.Value}
	if !ok || item.Type != "static_select" || !action.Valid() {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if !a.gate() || a.cfg.RoleSetup.HandleRoleSetup(r.Context(), action) != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusOK)
}
