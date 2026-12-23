package connectorevents

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// fakeSources 是部署级 Connector 安全投影的内存实现。
type fakeSources struct {
	sources []ConnectorSource
	err     error
}

func (f fakeSources) ListEventSources(context.Context) ([]ConnectorSource, error) {
	return f.sources, f.err
}

// fakeEvidence 按 workspace+connector 返回验证标记。
type fakeEvidence struct {
	byKey map[string]agentsservice.ConnectorEventVerification
	err   error
	calls int
}

func (f *fakeEvidence) ConnectorEventVerification(_ context.Context, workspaceID, connectorID string) (agentsservice.ConnectorEventVerification, bool, error) {
	f.calls++
	if f.err != nil {
		return agentsservice.ConnectorEventVerification{}, false, f.err
	}
	value, found := f.byKey[workspaceID+"\x00"+connectorID]
	return value, found, nil
}

func readinessHandler(t *testing.T, sources SourceLister, evidence VerificationLookup) *Handler {
	t.Helper()
	return New(Config{Sources: sources, Evidence: evidence, Settings: enabledSettings{}, RootSecret: testRootSecret})
}

// verifiedEvidence 返回当前根密钥下 github-com 的验证标记。
func verifiedEvidence(t *testing.T, workspace string) *fakeEvidence {
	t.Helper()
	secret, err := agentsservice.GlobalConnectorEventSecret(testRootSecret, "github-com", "github")
	if err != nil {
		t.Fatal(err)
	}
	return &fakeEvidence{byKey: map[string]agentsservice.ConnectorEventVerification{
		agentsservice.GlobalConnectorEventScope + "\x00github-com": {Provider: "github", SecretFingerprint: agentsservice.ConnectorEventSecretFingerprint(secret)},
	}}
}

// TestConnectorsReadinessIncludesDisabledAndUnverified 覆盖就绪投影的主要语义：
// 启用且有当前指纹证据才 ready；禁用给 disabled；启用但没有证据给 not_configured；
// 无事件适配器的 provider 不出现；响应不含密钥或 URL。
func TestConnectorsReadinessIncludesDisabledAndUnverified(t *testing.T) {
	sources := fakeSources{sources: []ConnectorSource{
		{ID: "github-com", Name: "GitHub", Provider: "github", Enabled: true},
		{ID: "jira", Name: "Jira", Provider: "jira", Enabled: false},
		{ID: "linear", Name: "Linear", Provider: "linear", Enabled: true},
		{ID: "lark-bot", Name: "Lark", Provider: "lark", Enabled: true},
	}}
	handler := readinessHandler(t, sources, verifiedEvidence(t, "w"))
	recorder := serveAPI(t, handler, workspaceMember(), http.MethodGet, "/api/v1/connector-events/connectors?workspaceId=w")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), `"secret"`) || strings.Contains(recorder.Body.String(), `"webhookUrl"`) {
		t.Fatalf("readiness leaked sensitive fields: %s", recorder.Body.String())
	}
	data := envelopeData(t, recorder)
	connectors, ok := data["connectors"].([]any)
	if !ok || len(connectors) != 3 {
		t.Fatalf("connectors = %#v", data["connectors"])
	}
	byID := map[string]map[string]any{}
	for _, raw := range connectors {
		item := raw.(map[string]any)
		byID[item["id"].(string)] = item
	}
	if item := byID["github-com"]; item["ready"] != true || item["reason"] != nil || item["provider"] != "github" || item["name"] != "GitHub" {
		t.Fatalf("github = %#v", item)
	}
	if item := byID["jira"]; item["ready"] != false || item["reason"] != ConnectorReasonDisabled {
		t.Fatalf("jira = %#v", item)
	}
	if item := byID["linear"]; item["ready"] != false || item["reason"] != ConnectorReasonNotConfigured {
		t.Fatalf("linear = %#v", item)
	}
	if _, exists := byID["lark-bot"]; exists {
		t.Fatalf("unsupported provider was returned: %#v", byID["lark-bot"])
	}
}

// TestConnectorsReadinessBindsWorkspaceProviderAndFingerprint 覆盖证据绑定的三个维度：
// 其它工作区、provider 不一致、根密钥轮换（旧指纹）都不能让当前来源 ready。
func TestConnectorsReadinessBindsWorkspaceProviderAndFingerprint(t *testing.T) {
	source := ConnectorSource{ID: "github-com", Name: "GitHub", Provider: "github", Enabled: true}
	target := "/api/v1/connector-events/connectors?workspaceId=w"
	cases := map[string]*fakeEvidence{
		"other workspace": {byKey: map[string]agentsservice.ConnectorEventVerification{"w2\x00github-com": {Provider: "github", SecretFingerprint: strings.Repeat("f", 64)}}},
		"provider mismatch": {byKey: map[string]agentsservice.ConnectorEventVerification{
			agentsservice.GlobalConnectorEventScope + "\x00github-com": {Provider: "linear", SecretFingerprint: strings.Repeat("f", 64)},
		}},
		"rotated root secret": {byKey: map[string]agentsservice.ConnectorEventVerification{
			agentsservice.GlobalConnectorEventScope + "\x00github-com": {Provider: "github", SecretFingerprint: strings.Repeat("f", 64)},
		}},
	}
	for name, evidence := range cases {
		t.Run(name, func(t *testing.T) {
			handler := readinessHandler(t, fakeSources{sources: []ConnectorSource{source}}, evidence)
			recorder := serveAPI(t, handler, workspaceMember(), http.MethodGet, target)
			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
			}
			item := envelopeData(t, recorder)["connectors"].([]any)[0].(map[string]any)
			if item["ready"] != false || item["reason"] != ConnectorReasonNotConfigured {
				t.Fatalf("item = %#v", item)
			}
		})
	}
	// 禁用来源不应读取验证证据；启用来源才查询。
	evidence := &fakeEvidence{byKey: map[string]agentsservice.ConnectorEventVerification{}}
	handler := readinessHandler(t, fakeSources{sources: []ConnectorSource{
		{ID: "github-com", Name: "GitHub", Provider: "github", Enabled: true},
		{ID: "linear", Name: "Linear", Provider: "linear", Enabled: false},
	}}, evidence)
	if recorder := serveAPI(t, handler, workspaceMember(), http.MethodGet, target); recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}
	if evidence.calls != 1 {
		t.Fatalf("verification calls = %d, want 1", evidence.calls)
	}
}

// TestConnectorsReadinessAuthorizationAndFailures 覆盖 400/401/403/503 与
// “无法确认就绪”不伪装成空目录或未配置。
func TestConnectorsReadinessAuthorizationAndFailures(t *testing.T) {
	source := ConnectorSource{ID: "github-com", Name: "GitHub", Provider: "github", Enabled: true}
	evidence := &fakeEvidence{byKey: map[string]agentsservice.ConnectorEventVerification{}}
	for name, tc := range map[string]struct {
		handler   *Handler
		principal iam.Principal
		target    string
		want      int
	}{
		"missing workspace": {readinessHandler(t, fakeSources{}, evidence), workspaceMember(), "/api/v1/connector-events/connectors", http.StatusBadRequest},
		"unauthenticated":   {readinessHandler(t, fakeSources{}, evidence), iam.Principal{}, "/api/v1/connector-events/connectors?workspaceId=w", http.StatusUnauthorized},
		"foreign workspace": {readinessHandler(t, fakeSources{}, evidence), workspaceMember(), "/api/v1/connector-events/connectors?workspaceId=other", http.StatusForbidden},
		"source failure":    {readinessHandler(t, fakeSources{err: errors.New("directory unavailable")}, evidence), workspaceMember(), "/api/v1/connector-events/connectors?workspaceId=w", http.StatusServiceUnavailable},
		"evidence failure":  {readinessHandler(t, fakeSources{sources: []ConnectorSource{source}}, &fakeEvidence{err: errors.New("verification unavailable")}), workspaceMember(), "/api/v1/connector-events/connectors?workspaceId=w", http.StatusServiceUnavailable},
		"no sources port":   {New(Config{Evidence: evidence, Settings: enabledSettings{}, RootSecret: testRootSecret}), workspaceMember(), "/api/v1/connector-events/connectors?workspaceId=w", http.StatusServiceUnavailable},
		"no evidence port":  {New(Config{Sources: fakeSources{}, RootSecret: testRootSecret}), workspaceMember(), "/api/v1/connector-events/connectors?workspaceId=w", http.StatusServiceUnavailable},
		"missing root":      {New(Config{Sources: fakeSources{sources: []ConnectorSource{source}}, Evidence: evidence, Settings: enabledSettings{}}), workspaceMember(), "/api/v1/connector-events/connectors?workspaceId=w", http.StatusOK},
	} {
		t.Run(name, func(t *testing.T) {
			recorder := serveAPI(t, tc.handler, tc.principal, http.MethodGet, tc.target)
			if recorder.Code != tc.want {
				t.Fatalf("status = %d, want %d, body = %s", recorder.Code, tc.want, recorder.Body.String())
			}
			if name != "missing root" {
				return
			}
			item := envelopeData(t, recorder)["connectors"].([]any)[0].(map[string]any)
			if item["ready"] != false || item["reason"] != ConnectorReasonNotConfigured {
				t.Fatalf("missing root item = %#v", item)
			}
		})
	}
}

type enabledSettings struct{}

func (enabledSettings) WebhookSettings(_ context.Context, id string) (agentsservice.ConnectorWebhookSettings, error) {
	return agentsservice.ConnectorWebhookSettings{ConnectorID: id, Enabled: true}, nil
}
func (enabledSettings) SaveWebhookSettings(context.Context, string, bool, uint64) (agentsservice.ConnectorWebhookSettings, error) {
	return agentsservice.ConnectorWebhookSettings{}, nil
}
