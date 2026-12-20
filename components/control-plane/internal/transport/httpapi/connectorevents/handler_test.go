package connectorevents

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// fakeLookup 是 Connector 目录端口的内存实现。
type fakeLookup struct {
	connectors map[string]string
	disabled   map[string]bool
	err        error
}

func (f fakeLookup) ResolveEventConnector(_ context.Context, connectorID string) (string, bool, error) {
	if f.err != nil {
		return "", false, f.err
	}
	provider, ok := f.connectors[connectorID]
	if !ok {
		return "", false, nil
	}
	return provider, !f.disabled[connectorID], nil
}

// testRootSecret 是部署根密钥的测试值；入口密钥由它派生。
var testRootSecret = strings.Repeat("r", 32)

func testHandler(lookup ConnectorLookup, rootSecret, baseURL string) *Handler {
	return New(Config{Connectors: lookup, RootSecret: rootSecret, PublicBaseURL: baseURL})
}

func defaultLookup() fakeLookup {
	return fakeLookup{connectors: map[string]string{"github-com": "github", "gitlab-com": "gitlab"}}
}

func workspaceMember() iam.Principal {
	return iam.Principal{SubjectID: "member", WorkspaceIDs: []string{"w"}, Memberships: []iam.Membership{{WorkspaceID: "w", Role: iam.WorkspaceMember}}}
}

func workspaceAdmin() iam.Principal {
	return iam.Principal{SubjectID: "admin", WorkspaceIDs: []string{"w"}, Memberships: []iam.Membership{{WorkspaceID: "w", Role: iam.WorkspaceAdmin}}}
}

func serveAPI(t *testing.T, handler *Handler, principal iam.Principal, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, target, nil)
	if principal.SubjectID != "" {
		request = request.WithContext(iam.WithPrincipal(request.Context(), principal))
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

// envelopeData 解码统一响应信封并返回 data；非 2xx 时返回完整 body 以便断言错误码。
func envelopeData(t *testing.T, recorder *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var envelope struct {
		Code string          `json:"code"`
		Info string          `json:"info"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("invalid envelope %q: %v", recorder.Body.String(), err)
	}
	var data map[string]any
	if len(envelope.Data) > 0 {
		if err := json.Unmarshal(envelope.Data, &data); err != nil {
			t.Fatalf("invalid data %q: %v", envelope.Data, err)
		}
	}
	data["_code"] = envelope.Code
	return data
}

// TestCatalogReturnsStaticProviderDirectory 覆盖目录读权限与结构：登录用户可读，
// 未认证 401；data.providers 覆盖 GitHub、Linear、Jira 的静态事件与字段描述。
func TestCatalogReturnsStaticProviderDirectory(t *testing.T) {
	handler := testHandler(defaultLookup(), testRootSecret, "")
	if recorder := serveAPI(t, handler, iam.Principal{}, http.MethodGet, "/api/v1/connector-events/catalog"); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated = %d", recorder.Code)
	}
	recorder := serveAPI(t, handler, workspaceMember(), http.MethodGet, "/api/v1/connector-events/catalog")
	if recorder.Code != http.StatusOK {
		t.Fatalf("catalog = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	data := envelopeData(t, recorder)
	providers, ok := data["providers"].([]any)
	if !ok || len(providers) != 3 {
		t.Fatalf("providers = %#v", data["providers"])
	}
	for index, wantProvider := range []string{"github", "linear", "jira"} {
		provider := providers[index].(map[string]any)
		events, ok := provider["events"].([]any)
		if !ok || len(events) == 0 || provider["provider"] != wantProvider {
			t.Fatalf("provider = %#v", provider)
		}
		event := events[0].(map[string]any)
		if event["type"] == "" || event["description"] == "" || len(event["fields"].([]any)) == 0 {
			t.Fatalf("event = %#v", event)
		}
		if field := event["fields"].([]any)[0].(map[string]any); field["name"] == "" || field["type"] == "" || field["description"] == "" {
			t.Fatalf("field = %#v", field)
		}
	}
	if recorder := serveAPI(t, handler, workspaceMember(), http.MethodPost, "/api/v1/connector-events/catalog"); recorder.Code != http.StatusNotFound {
		t.Fatalf("POST catalog = %d", recorder.Code)
	}
}

// TestIngressQueryValidation 覆盖非法参数：缺参数、未知参数、形状非法都是 400。
func TestIngressQueryValidation(t *testing.T) {
	handler := testHandler(defaultLookup(), testRootSecret, "")
	for _, target := range []string{
		"/api/v1/connector-events/ingress",
		"/api/v1/connector-events/ingress?workspaceId=w",
		"/api/v1/connector-events/ingress?workspaceId=w&connectorId=",
		"/api/v1/connector-events/ingress?workspaceId=w&connectorId=github-com&unknown=1",
		"/api/v1/connector-events/ingress?workspaceId=w&connectorId=Bad%20ID",
	} {
		recorder := serveAPI(t, handler, workspaceAdmin(), http.MethodGet, target)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("%s = %d, body = %s", target, recorder.Code, recorder.Body.String())
		}
	}
}

// TestIngressSecretOnlyVisibleToWorkspaceAdmin 断言 flow-trigger-get 的既有语义：
// 管理员得到 64 位 hex 密钥与完整 webhookUrl，普通成员只得到地址。
func TestIngressSecretOnlyVisibleToPlatformOperator(t *testing.T) {
	handler := testHandler(defaultLookup(), testRootSecret, "https://fusion.example/")
	target := "/api/v1/connector-events/ingress?workspaceId=w&connectorId=github-com"
	admin := serveAPI(t, handler, platformOperator(), http.MethodGet, target)
	if admin.Code != http.StatusOK {
		t.Fatalf("admin = %d, body = %s", admin.Code, admin.Body.String())
	}
	data := envelopeData(t, admin)
	wantSecret, err := agentsservice.GlobalConnectorEventSecret(testRootSecret, "github-com", "github")
	if err != nil || data["secret"] != wantSecret || len(wantSecret) != 64 {
		t.Fatalf("secret = %#v, want %q, err = %v", data["secret"], wantSecret, err)
	}
	if data["webhookUrl"] != "https://fusion.example/hooks/connectors/github-com" || data["path"] != "/hooks/connectors/github-com" || data["provider"] != "github" {
		t.Fatalf("view = %#v", data)
	}
	workspace := serveAPI(t, handler, workspaceAdmin(), http.MethodGet, target)
	if workspace.Code != http.StatusOK || strings.Contains(workspace.Body.String(), `"secret"`) {
		t.Fatalf("workspace admin = %d, body = %s", workspace.Code, workspace.Body.String())
	}
	member := serveAPI(t, handler, workspaceMember(), http.MethodGet, target)
	if member.Code != http.StatusOK || strings.Contains(member.Body.String(), `"secret"`) {
		t.Fatalf("member = %d, body = %s", member.Code, member.Body.String())
	}
	if body := envelopeData(t, member); body["webhookUrl"] != "https://fusion.example/hooks/connectors/github-com" {
		t.Fatalf("member view = %#v", body)
	}
}

// TestIngressAuthorizationAndUnavailable 覆盖 401/403/404/503 语义：
// 未认证 401；跨工作区 403；未知/禁用/无事件 provider 404；根密钥缺失 503。
func TestIngressAuthorizationAndUnavailable(t *testing.T) {
	target := "/api/v1/connector-events/ingress?workspaceId=w&connectorId=github-com"
	handler := testHandler(defaultLookup(), testRootSecret, "")
	if recorder := serveAPI(t, handler, iam.Principal{}, http.MethodGet, target); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated = %d", recorder.Code)
	}
	if recorder := serveAPI(t, handler, workspaceAdmin(), http.MethodGet, strings.Replace(target, "workspaceId=w", "workspaceId=other", 1)); recorder.Code != http.StatusForbidden {
		t.Fatalf("foreign workspace = %d", recorder.Code)
	}
	for name, lookup := range map[string]ConnectorLookup{
		"unknown":                  fakeLookup{connectors: map[string]string{}},
		"disabled":                 fakeLookup{connectors: map[string]string{"github-com": "github"}, disabled: map[string]bool{"github-com": true}},
		"provider without adapter": fakeLookup{connectors: map[string]string{"github-com": "gitlab"}},
	} {
		if recorder := serveAPI(t, testHandler(lookup, testRootSecret, ""), workspaceAdmin(), http.MethodGet, target); recorder.Code != http.StatusNotFound {
			t.Fatalf("%s = %d, body = %s", name, recorder.Code, recorder.Body.String())
		}
	}
	if recorder := serveAPI(t, testHandler(fakeLookup{err: errors.New("database down")}, testRootSecret, ""), workspaceAdmin(), http.MethodGet, target); recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("lookup failure = %d", recorder.Code)
	}
	unconfigured := testHandler(defaultLookup(), "", "")
	if recorder := serveAPI(t, unconfigured, platformOperator(), http.MethodGet, target); recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("admin without root secret = %d", recorder.Code)
	}
	if recorder := serveAPI(t, unconfigured, workspaceMember(), http.MethodGet, target); recorder.Code != http.StatusOK {
		t.Fatalf("member without root secret = %d, body = %s", recorder.Code, recorder.Body.String())
	}
}

// TestIngressWebhookURLWithoutPublicBaseURL 断言未配置 FUSION_PUBLIC_BASE_URL 时
// webhookUrl 只返回入口路径（与 flow-trigger-get 一致）。
func TestIngressWebhookURLWithoutPublicBaseURL(t *testing.T) {
	target := "/api/v1/connector-events/ingress?workspaceId=w&connectorId=github-com"
	data := envelopeData(t, serveAPI(t, testHandler(defaultLookup(), testRootSecret, ""), workspaceAdmin(), http.MethodGet, target))
	if data["webhookUrl"] != "/hooks/connectors/github-com" {
		t.Fatalf("webhookUrl = %#v", data["webhookUrl"])
	}
}

func platformOperator() iam.Principal {
	return iam.Principal{SubjectID: "ops", Roles: []iam.Role{iam.RolePlatformOperations}, WorkspaceIDs: []string{"w"}, Memberships: []iam.Membership{{WorkspaceID: "w", Role: iam.WorkspaceAdmin}}}
}
