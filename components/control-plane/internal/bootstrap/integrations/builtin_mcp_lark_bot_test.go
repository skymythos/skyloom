package integrations

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot/larkbot"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

type stubAgentBotAuthority struct {
	grant larkbot.Grant
	err   error
	gotID string
}

func (s *stubAgentBotAuthority) ResolveAgentLarkBotGrant(_ context.Context, _, _, connID string, issueToken bool) (larkbot.Grant, error) {
	s.gotID = connID
	if s.err != nil {
		return larkbot.Grant{}, s.err
	}
	g := s.grant
	if !issueToken {
		g.TenantAccessToken = ""
	}
	return g, nil
}

func TestBuiltinMCPLarkHandlerAgentBotSyntheticCaller(t *testing.T) {
	token := strings.Repeat("k", 40)
	assets, err := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	if err := assets.SetBuiltinMCPs(OfficialMCPs()); err != nil {
		t.Fatal(err)
	}
	botAuth := &stubAgentBotAuthority{
		grant: larkbot.Grant{
			ConnectionID:       "aim-1",
			Provider:           "feishu",
			AppID:              "cli_agent_bot",
			ExternalScope:      "cli_agent_bot",
			TenantAccessToken:  "tat-secret-1",
			AppTenantScopes:    []string{"im:message:send_as_bot"},
			ScopesIntrospected: true,
		},
	}
	handler := BuiltinMCPLarkHandler(BuiltinMCPLarkConfig{
		Assets:   assets,
		AgentBot: botAuth,
		Token:    token,
	})
	body, _ := json.Marshal(api.BuiltinLarkRequest{
		Mode:        api.LarkModeCall,
		AssetID:     OfficialMCPID("lark"),
		OwnerUserID: "system:group-schedule:sched-1",
		WorkspaceID: "ws-1",
		Purpose:     api.FormatLarkAgentBotPurpose("ma-1", "aim-1", "oc_group_1"),
		ToolName:    "lark_im_messages_send",
		Caller: &api.LarkCallerIdentity{
			ActorUserID:    "system:group-schedule:sched-1",
			TriggerMode:    "scheduled",
			ScheduleID:     "sched-1",
			ScheduleRunID:  "sr-1",
			ProposerUserID: "user-proposer",
		},
	})
	req := httptest.NewRequest(http.MethodPost, api.BuiltinLarkPath, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	grant, err := api.UnmarshalLarkGrant(rec.Body.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if !grant.Enabled || grant.IdentityMode != api.LarkIdentityBot || grant.TenantAccessToken != "tat-secret-1" || grant.BoundExternalChatID != "oc_group_1" || grant.Caller == nil || grant.Caller.ProposerUserID != "user-proposer" {
		t.Fatalf("unexpected bot grant: %+v", grant)
	}
	if botAuth.gotID != "aim-1" {
		t.Fatalf("expected connection id aim-1, got %q", botAuth.gotID)
	}
}
