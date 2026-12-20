package lark

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"
)

type roleSetupHandler func(context.Context, imgateway.RoleSetupAction) error

func (f roleSetupHandler) HandleRoleSetup(ctx context.Context, a imgateway.RoleSetupAction) error {
	return f(ctx, a)
}

func TestRoleSetupRendersNativeCardAndChecksOfficialCallbackApp(t *testing.T) {
	h := newRoleHarness(t, matchingBot())
	h.start(t)
	var seen []imgateway.RoleSetupAction
	h.adapter.config.RoleSetup = roleSetupHandler(func(_ context.Context, a imgateway.RoleSetupAction) error { seen = append(seen, a); return nil })
	card := &imgateway.RoleSetupCard{Title: "本次任务", Prompt: "选择 Workspace", Token: "opaque-token", Options: []imgateway.RoleSetupOption{{Value: "0", Label: "工作区"}}}
	raw, err := renderPlatformReply(imgateway.Reply{Text: "个人 Sandbox", Setup: card})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(raw, `"tag":"select_static"`) || !strings.Contains(raw, `"action":"role_setup"`) {
		t.Fatalf("card=%s", raw)
	}
	for _, app := range []string{roleAppID, "other-app", ""} {
		payload := `{"schema":"2.0","header":{"event_id":"event","app_id":"` + app + `"},"event":{"operator":{"open_id":"ou_alice"},"context":{"open_message_id":"om_card","open_chat_id":"oc_chat"},"action":{"value":{"action":"role_setup","token":"opaque-token"},"option":"0"}}}`
		var e callback.CardActionTriggerEvent
		if err = json.Unmarshal([]byte(payload), &e); err != nil {
			t.Fatal(err)
		}
		if _, err = h.adapter.handleOfficialCardAction(t.Context(), &e); err != nil {
			t.Fatal(err)
		}
	}
	if len(seen) != 1 || seen[0].Role != testRoleIngress() || seen[0].SenderID != "ou_alice" || seen[0].Value != "0" {
		t.Fatalf("actions=%+v", seen)
	}
}
