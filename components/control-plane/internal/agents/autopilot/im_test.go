package autopilot_test

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type testIMCipher struct{}

func (testIMCipher) Version() string { return "v1" }

func (testIMCipher) Wrap(_ context.Context, plaintext, aad []byte) (string, error) {
	return base64.StdEncoding.EncodeToString(append(append([]byte(nil), aad...), append([]byte("::"), plaintext...)...)), nil
}

func (testIMCipher) Unwrap(_ context.Context, version, encoded string, aad []byte) ([]byte, error) {
	if version != "v1" {
		return nil, errors.New("bad version")
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, err
	}
	prefix := string(aad) + "::"
	if !strings.HasPrefix(string(raw), prefix) {
		return nil, errors.New("aad mismatch")
	}
	return []byte(strings.TrimPrefix(string(raw), prefix)), nil
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func jsonHTTPResp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestHTTPIMVerifierLarkSlackWeComDingTalk(t *testing.T) {
	t.Parallel()
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch {
		case r.URL.Host == "open.feishu.cn" && r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal":
			raw, _ := io.ReadAll(r.Body)
			if strings.Contains(string(raw), "bad-secret") {
				return jsonHTTPResp(http.StatusOK, `{"code":10003,"msg":"invalid"}`), nil
			}
			return jsonHTTPResp(http.StatusOK, `{"code":0,"tenant_access_token":"t-feishu-1"}`), nil
		case r.URL.Host == "open.feishu.cn" && r.URL.Path == "/open-apis/bot/v3/info":
			return jsonHTTPResp(http.StatusOK, `{"code":0,"bot":{"open_id":"ou_bot_1","app_name":"值守机器人"}}`), nil
		case r.URL.Host == "slack.com" && r.URL.Path == "/api/auth.test":
			if r.Header.Get("Authorization") == "Bearer xoxb-bad" {
				return jsonHTTPResp(http.StatusOK, `{"ok":false,"error":"invalid_auth"}`), nil
			}
			return jsonHTTPResp(http.StatusOK, `{"ok":true,"team_id":"T123","user_id":"U_BOT","bot_id":"B_BOT"}`), nil
		case r.URL.Host == "slack.com" && r.URL.Path == "/api/bots.info":
			return jsonHTTPResp(http.StatusOK, `{"ok":true,"bot":{"id":"B_BOT","deleted":false,"name":"OpsBot","app_id":"A01SLACK","user_id":"U_BOT"}}`), nil
		case r.URL.Host == "slack.com" && r.URL.Path == "/api/apps.connections.open":
			if r.Header.Get("Authorization") == "Bearer xapp-bad" {
				return jsonHTTPResp(http.StatusOK, `{"ok":false,"error":"invalid_auth"}`), nil
			}
			return jsonHTTPResp(http.StatusOK, `{"ok":true,"url":"wss://wss-primary.slack.com/link/?ticket=t1"}`), nil
		case r.URL.Host == "api.dingtalk.com" && r.URL.Path == "/v1.0/oauth2/accessToken":
			raw, _ := io.ReadAll(r.Body)
			if strings.Contains(string(raw), "bad_secret") {
				return jsonHTTPResp(http.StatusBadRequest, `{"code":"InvalidAuthentication","message":"invalid"}`), nil
			}
			return jsonHTTPResp(http.StatusOK, `{"accessToken":"dt-token-1"}`), nil
		default:
			return jsonHTTPResp(http.StatusNotFound, `{}`), nil
		}
	})
	verifier := autopilot.NewHTTPIMVerifier(autopilot.HTTPIMVerifierConfig{Transport: transport})

	gotFeishu, err := verifier.Verify(t.Context(), autopilot.IMVerifyRequest{
		Provider:    "feishu",
		Credentials: map[string]string{"appId": "cli_123456", "appSecret": "sec-ok"},
	})
	if err != nil || gotFeishu.ExternalBotID != "ou_bot_1" || gotFeishu.DisplayName != "值守机器人" {
		t.Fatalf("feishu verify = %+v err=%v", gotFeishu, err)
	}
	if _, err := verifier.Verify(t.Context(), autopilot.IMVerifyRequest{
		Provider:    "feishu",
		Credentials: map[string]string{"appId": "cli_123456", "appSecret": "bad-secret"},
	}); !errors.Is(err, autopilot.ErrCredentialInvalid) {
		t.Fatalf("feishu bad secret err = %v, want ErrCredentialInvalid", err)
	}

	gotSlack, err := verifier.Verify(t.Context(), autopilot.IMVerifyRequest{
		Provider:    "slack",
		Credentials: map[string]string{"appId": "A01SLACK", "botToken": "xoxb-ok", "signingSecret": "sign"},
	})
	if err != nil || gotSlack.ExternalScope != "T123" || gotSlack.ExternalBotID != "U_BOT" || gotSlack.DisplayName != "OpsBot" {
		t.Fatalf("slack verify = %+v err=%v", gotSlack, err)
	}
	if _, err := verifier.Verify(t.Context(), autopilot.IMVerifyRequest{
		Provider:    "slack",
		Credentials: map[string]string{"appId": "A_WRONG", "botToken": "xoxb-ok", "signingSecret": "sign"},
	}); !errors.Is(err, autopilot.ErrCredentialInvalid) {
		t.Fatalf("slack appId mismatch err = %v, want ErrCredentialInvalid", err)
	}
	if _, err := verifier.Verify(t.Context(), autopilot.IMVerifyRequest{
		Provider:    "slack",
		Credentials: map[string]string{"appId": "A01SLACK", "botToken": "xoxb-bad", "signingSecret": "sign"},
	}); !errors.Is(err, autopilot.ErrCredentialInvalid) {
		t.Fatalf("slack invalid_auth err = %v, want ErrCredentialInvalid", err)
	}

	gotWeCom, err := verifier.Verify(t.Context(), autopilot.IMVerifyRequest{
		Provider:    "wecom",
		Credentials: map[string]string{"botId": "wc_bot_1", "secret": "s1"},
	})
	if err != nil || gotWeCom.ExternalBotID != "wc_bot_1" {
		t.Fatalf("wecom verify = %+v err=%v", gotWeCom, err)
	}
	gotDing, err := verifier.Verify(t.Context(), autopilot.IMVerifyRequest{
		Provider:    "dingtalk",
		Credentials: map[string]string{"appKey": "ding_k", "appSecret": "ding_s", "robotCode": "ding_r"},
	})
	if err != nil || gotDing.AppID != "ding_k" || gotDing.ExternalBotID != "ding_r" {
		t.Fatalf("dingtalk verify = %+v err=%v", gotDing, err)
	}
	if _, err := verifier.Verify(t.Context(), autopilot.IMVerifyRequest{
		Provider:    "dingtalk",
		Credentials: map[string]string{"appKey": "ding_k", "appSecret": "bad_secret", "robotCode": "ding_r"},
	}); !errors.Is(err, autopilot.ErrCredentialInvalid) {
		t.Fatalf("dingtalk bad secret err = %v, want ErrCredentialInvalid", err)
	}
	gotSlackSocket, err := verifier.Verify(t.Context(), autopilot.IMVerifyRequest{
		Provider:    "slack",
		Credentials: map[string]string{"appId": "A01SLACK", "botToken": "xoxb-ok", "appToken": "xapp-ok"},
	})
	if err != nil || gotSlackSocket.ExternalBotID != "U_BOT" {
		t.Fatalf("slack socket verify = %+v err=%v", gotSlackSocket, err)
	}
	if _, err := verifier.Verify(t.Context(), autopilot.IMVerifyRequest{
		Provider:    "slack",
		Credentials: map[string]string{"appId": "A01SLACK", "botToken": "xoxb-ok", "appToken": "xapp-bad"},
	}); !errors.Is(err, autopilot.ErrCredentialInvalid) {
		t.Fatalf("slack bad appToken err = %v, want ErrCredentialInvalid", err)
	}
}

func TestIMChannelLifecycleClaimConflictAndDeleteRevocation(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	store := autopilot.NewMemoryStore()
	svc := &autopilot.Service{
		Store:                store,
		Orch:                 newFakeOrch(),
		IMCipher:             testIMCipher{},
		ResolvePublicBaseURL: func() string { return "https://console.example.com" },
		Now:                  func() time.Time { return now },
	}
	admin := memberPrincipal("u-admin", "ws-1", iam.WorkspaceAdmin)
	agent1, err := svc.SaveAgent(t.Context(), admin, autopilot.ManagedAgent{
		WorkspaceID: "ws-1", Name: "Agent One", SourceMode: autopilot.SourceModeDirect,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	agent2, err := svc.SaveAgent(t.Context(), admin, autopilot.ManagedAgent{
		WorkspaceID: "ws-1", Name: "Agent Two", SourceMode: autopilot.SourceModeDirect,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}

	// Bind Slack on agent1 and check webhook URL & encrypted storage.
	bound, err := svc.BindIMChannel(t.Context(), admin, "ws-1", agent1.ID, autopilot.BindIMChannelInput{
		Provider:    "slack",
		Credentials: map[string]string{"appId": "A01SHARED", "botToken": "xoxb-secret-1", "signingSecret": "sig-1"},
	})
	if err != nil {
		t.Fatalf("BindIMChannel err = %v", err)
	}
	if len(bound.Channels.IMBindings) != 1 || bound.Channels.IMBindings[0].AppID != "A01SHARED" || !strings.HasPrefix(bound.Channels.IMBindings[0].WebhookURL, "https://console.example.com/api/v1/autopilot/im/connections/") {
		t.Fatalf("binding = %+v", bound.Channels.IMBindings)
	}
	connID := bound.Channels.IMBindings[0].ConnectionID
	conn, err := store.GetIMConnection(t.Context(), connID)
	if err != nil || strings.Contains(conn.CredentialCiphertext, "xoxb-secret-1") {
		t.Fatalf("stored conn = %+v err=%v", conn, err)
	}
	creds, err := svc.DecryptIMCredentials(t.Context(), conn)
	if err != nil || creds["botToken"] != "xoxb-secret-1" || creds["signingSecret"] != "sig-1" {
		t.Fatalf("decrypted creds = %+v err=%v", creds, err)
	}

	// Same appId on another agent must return ErrIMAppAlreadyBound (wrapping ErrConflict).
	if _, err := svc.BindIMChannel(t.Context(), admin, "ws-1", agent2.ID, autopilot.BindIMChannelInput{
		Provider:    "slack",
		Credentials: map[string]string{"appId": "A01SHARED", "botToken": "xoxb-secret-2", "signingSecret": "sig-2"},
	}); !errors.Is(err, autopilot.ErrIMAppAlreadyBound) || !errors.Is(err, autopilot.ErrConflict) {
		t.Fatalf("duplicate appId bind err = %v, want ErrIMAppAlreadyBound", err)
	}

	// Disable and re-enable.
	disabled, err := svc.SetIMChannelState(t.Context(), admin, "ws-1", agent1.ID, "slack", false)
	if err != nil || disabled.Channels.IMEnabled || disabled.Channels.IMBindings[0].Enabled || disabled.Channels.IMBindings[0].Health != autopilot.IMHealthDisabled {
		t.Fatalf("disable = %+v err=%v", disabled.Channels, err)
	}
	enabled, err := svc.SetIMChannelState(t.Context(), admin, "ws-1", agent1.ID, "slack", true)
	if err != nil || !enabled.Channels.IMEnabled || !enabled.Channels.IMBindings[0].Enabled {
		t.Fatalf("enable = %+v err=%v", enabled.Channels, err)
	}

	// Report health updates connection and hydrated agent summary without bumping draft revision.
	revBeforeHealth := enabled.Revision
	if err := svc.ReportIMConnectionHealth(t.Context(), connID, autopilot.IMHealthReady, ""); err != nil {
		t.Fatalf("ReportIMConnectionHealth err = %v", err)
	}
	refreshed, err := svc.GetAgent(t.Context(), admin, "ws-1", agent1.ID)
	if err != nil || refreshed.Revision != revBeforeHealth || refreshed.Channels.IMBindings[0].Health != autopilot.IMHealthReady || refreshed.Channels.IMBindings[0].AppID != "A01SHARED" {
		t.Fatalf("refreshed agent = %+v rev=%d (want %d) err=%v", refreshed.Channels.IMBindings, refreshed.Revision, revBeforeHealth, err)
	}
	// Saving with pre-health-report revision must succeed cleanly without conflict.
	refreshed.Name = "Agent One After Health"
	if savedAfterHealth, saveErr := svc.SaveAgent(t.Context(), admin, refreshed, revBeforeHealth); saveErr != nil || savedAfterHealth.Revision != revBeforeHealth+1 {
		t.Fatalf("SaveAgent after health report = %+v err=%v", savedAfterHealth, saveErr)
	}
	refreshed, err = svc.GetAgent(t.Context(), admin, "ws-1", agent1.ID)
	if err != nil {
		t.Fatalf("GetAgent after save err = %v", err)
	}

	// Simulate legacy stored agent whose imBindings lack appId; Get/List/Save hydrate from IMConnection.
	legacy, err := store.GetAgent(t.Context(), "ws-1", agent1.ID)
	if err != nil {
		t.Fatalf("store.GetAgent err = %v", err)
	}
	legacy.Channels.IMBindings[0].AppID = ""
	if _, err := store.SaveAgent(t.Context(), legacy, legacy.Revision); err != nil {
		t.Fatalf("store.SaveAgent legacy err = %v", err)
	}
	hydratedGet, err := svc.GetAgent(t.Context(), admin, "ws-1", agent1.ID)
	if err != nil || hydratedGet.Channels.IMBindings[0].AppID != "A01SHARED" {
		t.Fatalf("GetAgent hydrated = %+v err=%v", hydratedGet.Channels.IMBindings, err)
	}
	listed, err := svc.ListAgents(t.Context(), admin, "ws-1")
	if err != nil {
		t.Fatalf("ListAgents err = %v", err)
	}
	var listedAgent1 *autopilot.ManagedAgent
	for index := range listed {
		if listed[index].ID == agent1.ID {
			listedAgent1 = &listed[index]
			break
		}
	}
	if listedAgent1 == nil || len(listedAgent1.Channels.IMBindings) == 0 || listedAgent1.Channels.IMBindings[0].AppID != "A01SHARED" {
		t.Fatalf("ListAgents hydrated = %+v err=%v", listed, err)
	}
	hydratedGet.Name = "Agent One Updated"
	savedHydrated, err := svc.SaveAgent(t.Context(), admin, hydratedGet, hydratedGet.Revision)
	if err != nil || savedHydrated.Channels.IMBindings[0].AppID != "A01SHARED" {
		t.Fatalf("SaveAgent hydrated = %+v err=%v", savedHydrated.Channels.IMBindings, err)
	}

	// Delete agent revokes connection and releases app claim so agent2 can bind it.
	if err := svc.DeleteAgent(t.Context(), admin, "ws-1", agent1.ID); err != nil {
		t.Fatalf("DeleteAgent err = %v", err)
	}
	if _, err := store.GetIMConnection(t.Context(), connID); !errors.Is(err, autopilot.ErrNotFound) {
		t.Fatalf("revoked conn still accessible: %v", err)
	}
	if _, err := svc.BindIMChannel(t.Context(), admin, "ws-1", agent2.ID, autopilot.BindIMChannelInput{
		Provider:    "slack",
		Credentials: map[string]string{"appId": "A01SHARED", "botToken": "xoxb-secret-2", "signingSecret": "sig-2"},
	}); err != nil {
		t.Fatalf("re-bind after delete err = %v", err)
	}

	// Unbind removes binding and revokes connection.
	unbound, err := svc.UnbindIMChannel(t.Context(), admin, "ws-1", agent2.ID, "slack")
	if err != nil || unbound.Channels.IMEnabled || len(unbound.Channels.IMBindings) != 0 {
		t.Fatalf("UnbindIMChannel = %+v err=%v", unbound.Channels, err)
	}
}
