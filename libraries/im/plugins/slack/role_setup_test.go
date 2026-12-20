package slack

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type setupHandler func(context.Context, imgateway.RoleSetupAction) error

func (f setupHandler) HandleRoleSetup(ctx context.Context, a imgateway.RoleSetupAction) error {
	return f(ctx, a)
}

func TestSlackSetupCardUsesNativeSelectAndVerifiedSignedCallback(t *testing.T) {
	a, _, _, _ := fixture(t)
	var seen []imgateway.RoleSetupAction
	a.cfg.RoleSetup = setupHandler(func(_ context.Context, v imgateway.RoleSetupAction) error { seen = append(seen, v); return nil })
	card := &imgateway.RoleSetupCard{Title: "选择项目", Prompt: "项目", Token: "opaque-token", Options: []imgateway.RoleSetupOption{{Value: "0", Label: "项目 A"}}}
	raw, err := json.Marshal(setupBlocks(imgateway.Reply{Text: "个人 Sandbox", Setup: card}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"action_id":"fusion_setup:opaque-token"`) || !strings.Contains(string(raw), `"type":"static_select"`) {
		t.Fatalf("blocks=%s", raw)
	}
	payload := `{"type":"block_actions","api_app_id":"A1","team":{"id":"T1"},"user":{"id":"human"},"channel":{"id":"C1"},"container":{"type":"message","message_ts":"123.45","channel_id":"C1"},"actions":[{"type":"static_select","action_id":"fusion_setup:opaque-token","selected_option":{"value":"0"}}]}`
	for _, tc := range []struct {
		name, body string
		sign       bool
		want       int
	}{
		{"verified", payload, true, 200}, {"wrong app", strings.ReplaceAll(payload, `"A1"`, `"other"`), true, 403}, {"wrong team", strings.ReplaceAll(payload, `"T1"`, `"other"`), true, 403}, {"unsigned", payload, false, 401}, {"other action", strings.ReplaceAll(payload, "fusion_setup:", "control:"), true, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := url.Values{"payload": {tc.body}}.Encode()
			r := signed(a, body, a.now().Unix())
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if !tc.sign {
				r.Header.Del("X-Slack-Signature")
			}
			w := httptest.NewRecorder()
			a.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Fatalf("status=%d", w.Code)
			}
		})
	}
	if len(seen) != 1 || seen[0].Role != a.cfg.RoleIngress || seen[0].SenderID != "human" || seen[0].ChatID != "C1" || seen[0].MessageID != "123.45" {
		t.Fatalf("actions=%+v", seen)
	}
}
