package trackerconnectorhttp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// ---- fakeTrackerConnector 的 OAuth 方法（结构体字段定义在 handler_test.go） ----

func (f *fakeTrackerConnector) SaveOAuthConfig(_ context.Context, input trackerconnector.SaveOAuthConfigRequest) (trackerconnector.OAuthConfigStatus, error) {
	f.configSaved = input
	return f.configStatus, f.configErr
}

func (f *fakeTrackerConnector) OAuthConfigStatus(_ context.Context, connectorID string) (trackerconnector.OAuthConfigStatus, error) {
	f.configConnectorID = connectorID
	return f.configStatus, f.configErr
}

func (f *fakeTrackerConnector) BeginAuthorization(_ context.Context, connectorID, workspaceID, returnTo string) (trackerconnector.AuthorizationBegin, error) {
	f.beginInput = [3]string{connectorID, workspaceID, returnTo}
	return f.begin, f.oauthErr
}

func (f *fakeTrackerConnector) FinishAuthorizationCallback(_ context.Context, state, code string) (trackerconnector.OAuthCallbackResult, error) {
	f.callbackState, f.callbackCode = state, code
	return f.callback, f.callbackErr
}

func (f *fakeTrackerConnector) GrantStatus(_ context.Context, connectorID, workspaceID string) (trackerconnector.OAuthGrantStatus, error) {
	status := f.grantStatus
	status.ConnectorID, status.WorkspaceID = connectorID, workspaceID
	return status, f.grantErr
}

func (f *fakeTrackerConnector) RefreshGrant(_ context.Context, connectorID, workspaceID string) (trackerconnector.OAuthGrantStatus, error) {
	status := f.grantStatus
	status.ConnectorID, status.WorkspaceID = connectorID, workspaceID
	return status, f.grantErr
}

func (f *fakeTrackerConnector) RevokeGrant(_ context.Context, connectorID, workspaceID string, expectedRevision uint64) error {
	f.revokedConnector, f.revokedWorkspace, f.revokedRevision = connectorID, workspaceID, expectedRevision
	return f.revokeErr
}

func (f *fakeTrackerConnector) GetRemoteIssueForWorkspace(_ context.Context, connectorID, workspaceID, issueURL string) (trackerconnector.RemoteIssue, error) {
	f.issueWorkspaceCalled = true
	f.issueWorkspaceInput = [3]string{connectorID, workspaceID, issueURL}
	return f.issue, f.issueErr
}

// workspaceMemberPrincipal 是可以访问工作区 w 的普通成员（OAuth 端点需要 workspace 访问权）。
func workspaceMemberPrincipal() iam.Principal {
	return iam.Principal{SubjectID: "member", WorkspaceIDs: []string{"w"}}
}

func decodeData(t *testing.T, body envelope) map[string]any {
	t.Helper()
	var data map[string]any
	if err := json.Unmarshal(body.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", body.Data, err)
	}
	return data
}

func oauthFake() *fakeTrackerConnector {
	fake := sampleFake()
	fake.begin = trackerconnector.AuthorizationBegin{AuthorizationURL: "https://auth.atlassian.com/authorize?client_id=client-1", ExpiresAt: time.Unix(1790000000, 0).UTC()}
	fake.grantStatus = trackerconnector.OAuthGrantStatus{Authorized: true, CloudID: "cloud-1", AccountID: "account-42", Revision: 2}
	fake.configStatus = trackerconnector.OAuthConfigStatus{ConnectorID: "jira-acme", ClientID: "client-1", SecretConfigured: true, Revision: 1}
	fake.callback = trackerconnector.OAuthCallbackResult{ConnectorID: "jira-acme", ReturnTo: "/connectors/jira?tab=oauth", Completion: trackerconnector.AuthorizationCompletion{CloudID: "cloud-1", ReturnTo: "/connectors/jira?tab=oauth"}}
	return fake
}

// TestTrackerConnectorOAuthMemberEndpoints 覆盖 begin/status/refresh/revoke 的
// 认证、工作区隔离、成功响应与错误映射（409/401/503）。
func TestTrackerConnectorOAuthMemberEndpoints(t *testing.T) {
	fake := oauthFake()
	handler := New(Config{Connectors: fake})

	requireEnvelope(t, serve(t, handler, http.MethodPost, oauthBeginPath, `{}`, iam.Principal{}), http.StatusUnauthorized, "auth.unauthenticated")
	requireEnvelope(t, serve(t, handler, http.MethodPost, oauthBeginPath, `{"connectorId":"jira-acme","workspaceId":"w","unknown":true}`, workspaceMemberPrincipal()), http.StatusBadRequest, "http.invalid_request")
	requireEnvelope(t, serve(t, handler, http.MethodPost, oauthBeginPath, `{"connectorId":"jira-acme","workspaceId":"other"}`, workspaceMemberPrincipal()), http.StatusForbidden, "auth.forbidden")
	body := requireEnvelope(t, serve(t, handler, http.MethodPost, oauthBeginPath, `{"connectorId":"jira-acme","workspaceId":"w","returnTo":"/connectors/jira"}`, workspaceMemberPrincipal()), http.StatusOK, "ok")
	data := decodeData(t, body)
	if data["authorizationUrl"] != fake.begin.AuthorizationURL || data["expiresAt"] == nil {
		t.Fatalf("begin data = %#v", data)
	}
	if fake.beginInput != [3]string{"jira-acme", "w", "/connectors/jira"} {
		t.Fatalf("begin input = %#v", fake.beginInput)
	}

	fake.oauthErr = trackerconnector.ErrUnavailable
	requireEnvelope(t, serve(t, handler, http.MethodPost, oauthBeginPath, `{"connectorId":"jira-acme","workspaceId":"w"}`, workspaceMemberPrincipal()), http.StatusServiceUnavailable, "tracker_connector.unavailable")
	fake.oauthErr = nil

	requireEnvelope(t, serve(t, handler, http.MethodGet, oauthStatusPath, "", workspaceMemberPrincipal()), http.StatusBadRequest, "http.invalid_request")
	requireEnvelope(t, serve(t, handler, http.MethodGet, oauthStatusPath+"?connectorId=jira-acme&workspaceId=w", "", iam.Principal{}), http.StatusUnauthorized, "auth.unauthenticated")
	body = requireEnvelope(t, serve(t, handler, http.MethodGet, oauthStatusPath+"?connectorId=jira-acme&workspaceId=w", "", workspaceMemberPrincipal()), http.StatusOK, "ok")
	if data = decodeData(t, body); data["authorized"] != true || data["cloudId"] != "cloud-1" {
		t.Fatalf("status data = %#v", data)
	}

	refreshBody := `{"connectorId":"jira-acme","workspaceId":"w"}`
	fake.grantErr = trackerconnector.ErrRevisionConflict
	requireEnvelope(t, serve(t, handler, http.MethodPost, oauthRefreshPath, refreshBody, workspaceMemberPrincipal()), http.StatusConflict, "tracker_connector.revision_conflict")
	fake.grantErr = trackerconnector.ErrRemoteUnauthorized
	requireEnvelope(t, serve(t, handler, http.MethodPost, oauthRefreshPath, refreshBody, workspaceMemberPrincipal()), http.StatusUnauthorized, "tracker_connector.remote_unauthorized")
	fake.grantErr = nil
	requireEnvelope(t, serve(t, handler, http.MethodPost, oauthRefreshPath, refreshBody, workspaceMemberPrincipal()), http.StatusOK, "ok")

	requireEnvelope(t, serve(t, handler, http.MethodPost, oauthRevokePath, `{}`, iam.Principal{}), http.StatusUnauthorized, "auth.unauthenticated")
	fake.revokeErr = trackerconnector.ErrInvalid
	requireEnvelope(t, serve(t, handler, http.MethodPost, oauthRevokePath, `{"connectorId":"jira-acme","workspaceId":"w","expectedRevision":0}`, workspaceMemberPrincipal()), http.StatusBadRequest, "http.invalid_request")
	fake.revokeErr = trackerconnector.ErrRevisionConflict
	requireEnvelope(t, serve(t, handler, http.MethodPost, oauthRevokePath, `{"connectorId":"jira-acme","workspaceId":"w","expectedRevision":1}`, workspaceMemberPrincipal()), http.StatusConflict, "tracker_connector.revision_conflict")
	fake.revokeErr = nil
	body = requireEnvelope(t, serve(t, handler, http.MethodPost, oauthRevokePath, `{"connectorId":"jira-acme","workspaceId":"w","expectedRevision":2}`, workspaceMemberPrincipal()), http.StatusOK, "ok")
	if decodeData(t, body)["revoked"] != true || fake.revokedConnector != "jira-acme" || fake.revokedWorkspace != "w" || fake.revokedRevision != 2 {
		t.Fatalf("revoke = %#v / %q/%q/%d", body.Data, fake.revokedConnector, fake.revokedWorkspace, fake.revokedRevision)
	}
}

// TestTrackerConnectorOAuthAdminConfig 覆盖管理员 OAuth app 配置：非管理员 403、
// secret 只写不读、CAS 冲突 409、未配置 404。
func TestTrackerConnectorOAuthAdminConfig(t *testing.T) {
	fake := oauthFake()
	handler := New(Config{Connectors: fake})
	requireEnvelope(t, serve(t, handler, http.MethodGet, adminOAuthConfigPath+"?connectorId=jira-acme", "", iam.Principal{}), http.StatusUnauthorized, "auth.unauthenticated")
	requireEnvelope(t, serve(t, handler, http.MethodGet, adminOAuthConfigPath+"?connectorId=jira-acme", "", workspaceMemberPrincipal()), http.StatusForbidden, "auth.forbidden")

	recorder := serve(t, handler, http.MethodGet, adminOAuthConfigPath+"?connectorId=jira-acme", "", adminPrincipal())
	body := requireEnvelope(t, recorder, http.StatusOK, "ok")
	data := decodeData(t, body)
	if data["secretConfigured"] != true || data["clientId"] != "client-1" || fake.configConnectorID != "jira-acme" {
		t.Fatalf("config status = %#v", data)
	}
	for _, forbidden := range []string{"clientSecret", "super-secret"} {
		if strings.Contains(recorder.Body.String(), forbidden) {
			t.Fatalf("admin config leaked %q: %s", forbidden, recorder.Body.String())
		}
	}
	fake.configErr = trackerconnector.ErrNotFound
	requireEnvelope(t, serve(t, handler, http.MethodGet, adminOAuthConfigPath+"?connectorId=jira-acme", "", adminPrincipal()), http.StatusNotFound, "tracker_connector.not_found")
	fake.configErr = nil

	fake.configErr = trackerconnector.ErrInvalid
	requireEnvelope(t, serve(t, handler, http.MethodPost, adminOAuthConfigSavePath, `{"connectorId":"jira-acme","clientId":"client-1"}`, adminPrincipal()), http.StatusBadRequest, "http.invalid_request")
	fake.configErr = nil
	body = requireEnvelope(t, serve(t, handler, http.MethodPost, adminOAuthConfigSavePath, `{"connectorId":"jira-acme","clientId":"client-1","clientSecret":"super-secret","expectedRevision":0}`, adminPrincipal()), http.StatusOK, "ok")
	if fake.configSaved.ClientID != "client-1" || fake.configSaved.ClientSecret != "super-secret" || fake.configSaved.ExpectedRevision != 0 {
		t.Fatalf("saved config = %#v", fake.configSaved)
	}
	if decodeData(t, body)["secretConfigured"] != true {
		t.Fatalf("save response = %s", recorder.Body.String())
	}
	fake.configErr = trackerconnector.ErrRevisionConflict
	requireEnvelope(t, serve(t, handler, http.MethodPost, adminOAuthConfigSavePath, `{"connectorId":"jira-acme","clientId":"client-1","clientSecret":"rotated","expectedRevision":1}`, adminPrincipal()), http.StatusConflict, "tracker_connector.revision_conflict")
	requireEnvelope(t, serve(t, handler, http.MethodPost, adminOAuthConfigSavePath, `{"connectorId":"jira-acme","clientId":"client-1","clientSecret":"rotated","expectedRevision":1}`, workspaceMemberPrincipal()), http.StatusForbidden, "auth.forbidden")
}

// TestTrackerConnectorOAuthCallback 覆盖公开回调：state 缺失/未知 401、成功与
// 取消都 302 回发起页并附加结果参数、非法 returnTo 回退到站内根。
func TestTrackerConnectorOAuthCallback(t *testing.T) {
	handler := New(Config{Connectors: oauthFake()})
	requireEnvelope(t, serveCallback(t, handler, OAuthCallbackPath, iam.Principal{}), http.StatusUnauthorized, "tracker_connector.oauth_callback_invalid")
	requireEnvelope(t, serveCallback(t, handler, OAuthCallbackPath+"?state=", iam.Principal{}), http.StatusUnauthorized, "tracker_connector.oauth_callback_invalid")

	fake := oauthFake()
	var authorized []trackerconnector.OAuthCallbackResult
	handler = New(Config{
		Connectors: fake,
		OnOAuthAuthorized: func(res trackerconnector.OAuthCallbackResult) {
			authorized = append(authorized, res)
		},
	})
	unknown := oauthFake()
	unknown.callback = trackerconnector.OAuthCallbackResult{}
	unknown.callbackErr = trackerconnector.ErrInvalid
	requireEnvelope(t, serveCallback(t, New(Config{Connectors: unknown}), OAuthCallbackPath+"?state="+strings.Repeat("s", 32)+"&code=code-1", iam.Principal{}), http.StatusUnauthorized, "tracker_connector.oauth_callback_invalid")

	state := strings.Repeat("s", 32)
	recorder := serveCallback(t, handler, OAuthCallbackPath+"?state="+state+"&code=code-1", iam.Principal{})
	if recorder.Code != http.StatusFound || fake.callbackState != state || fake.callbackCode != "code-1" || len(authorized) != 1 || authorized[0].ConnectorID != "jira-acme" {
		t.Fatalf("success callback = %d state=%q code=%q authorized=%+v", recorder.Code, fake.callbackState, fake.callbackCode, authorized)
	}
	if !redirectHas(recorder.Header().Get("Location"), "trackerAuthorization", "ok") || !redirectHas(recorder.Header().Get("Location"), "connectorId", "jira-acme") {
		t.Fatalf("success location = %q", recorder.Header().Get("Location"))
	}

	// provider 回传 error：传输层传空 code，域层消费事务后回跳 error。
	fake.callbackErr = trackerconnector.ErrAuthorizationDenied
	recorder = serveCallback(t, handler, OAuthCallbackPath+"?state="+state+"&error=access_denied", iam.Principal{})
	if recorder.Code != http.StatusFound || fake.callbackCode != "" || !redirectHas(recorder.Header().Get("Location"), "trackerAuthorization", "error") {
		t.Fatalf("denied callback = %d code=%q location=%q", recorder.Code, fake.callbackCode, recorder.Header().Get("Location"))
	}

	// 事务存在但 token 交换失败：仍回跳 error，不泄露内部错误。
	fake.callbackErr = trackerconnector.ErrRemoteUnavailable
	recorder = serveCallback(t, handler, OAuthCallbackPath+"?state="+state+"&code=code-1", iam.Principal{})
	if recorder.Code != http.StatusFound || !redirectHas(recorder.Header().Get("Location"), "trackerAuthorization", "error") {
		t.Fatalf("failed callback = %d location=%q", recorder.Code, recorder.Header().Get("Location"))
	}

	// returnTo 不合法时回退到站内根，绝不跳转外部站点。
	fake.callbackErr = nil
	fake.callback.ReturnTo = "https://evil.example/phish"
	recorder = serveCallback(t, handler, OAuthCallbackPath+"?state="+state+"&code=code-1", iam.Principal{})
	location := recorder.Header().Get("Location")
	if recorder.Code != http.StatusFound || strings.Contains(location, "evil.example") || !strings.HasPrefix(location, "/") {
		t.Fatalf("unsafe returnTo location = %q", location)
	}
}

// redirectHas 判断 Location 的 query 是否包含期望值。
// serveCallback 直接调用公开 callback 方法；它不经 ServeHTTP 的路径表，
// bootstrap 用独立的 GET 路由注册它。
func serveCallback(t *testing.T, handler *Handler, target string, principal iam.Principal) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, target, nil)
	if principal.SubjectID != "" {
		request = request.WithContext(iam.WithPrincipal(request.Context(), principal))
	}
	recorder := httptest.NewRecorder()
	handler.OAuthCallback(recorder, request)
	return recorder
}

func redirectHas(location, key, want string) bool {
	parsed, err := url.Parse(location)
	if err != nil {
		return false
	}
	return parsed.Query().Get(key) == want
}

// TestTrackerConnectorIssueWorkspaceRouting 覆盖 issue 端点的 workspace 分支：
// Jira 无 workspaceId 400、有则走 GetRemoteIssueForWorkspace；Linear 保持旧行为；
// 未知 connector 404；跨工作区 403。
func TestTrackerConnectorIssueWorkspaceRouting(t *testing.T) {
	fake := sampleFake()
	fake.available = append(fake.available, trackerconnector.AvailableConnector{ID: "jira-acme", Name: "Acme Jira", Provider: trackerconnector.ProviderJira, BaseURL: "https://acme.atlassian.net", Enabled: true, Revision: 1})
	handler := New(Config{Connectors: fake})
	issue := "?connectorId=jira-acme&uri=https%3A%2F%2Facme.atlassian.net%2Fbrowse%2FDAL-1"
	requireEnvelope(t, serve(t, handler, http.MethodGet, issuePath+issue, "", workspaceMemberPrincipal()), http.StatusBadRequest, "tracker_connector.workspace_required")
	if fake.issueWorkspaceCalled || fake.issueConnectorID != "" {
		t.Fatal("jira without workspace reached the domain")
	}
	requireEnvelope(t, serve(t, handler, http.MethodGet, issuePath+"?connectorId=jira-acme&uri=x&workspaceId=other", "", workspaceMemberPrincipal()), http.StatusForbidden, "auth.forbidden")
	requireEnvelope(t, serve(t, handler, http.MethodGet, issuePath+issue+"&workspaceId=w", "", workspaceMemberPrincipal()), http.StatusOK, "ok")
	if !fake.issueWorkspaceCalled || fake.issueWorkspaceInput != [3]string{"jira-acme", "w", "https://acme.atlassian.net/browse/DAL-1"} {
		t.Fatalf("workspace issue input = %#v", fake.issueWorkspaceInput)
	}

	fake.issueWorkspaceCalled = false
	requireEnvelope(t, serve(t, handler, http.MethodGet, issuePath+"?connectorId=linear&uri=https%3A%2F%2Flinear.app%2Facme%2Fissue%2FENG-1", "", workspaceMemberPrincipal()), http.StatusOK, "ok")
	if fake.issueWorkspaceCalled || fake.issueConnectorID != "linear" {
		t.Fatalf("linear legacy path = %#v / %q", fake.issueWorkspaceInput, fake.issueConnectorID)
	}
	requireEnvelope(t, serve(t, handler, http.MethodGet, issuePath+"?connectorId=missing&uri=x", "", workspaceMemberPrincipal()), http.StatusNotFound, "tracker_connector.not_found")
	fake.listErr = errors.New("pool closed")
	requireEnvelope(t, serve(t, handler, http.MethodGet, issuePath+"?connectorId=linear&uri=x", "", workspaceMemberPrincipal()), http.StatusInternalServerError, "tracker_connector.operation_failed")
}

// TestTrackerConnectorOAuthNilService 断言未装配域服务时所有 OAuth 操作（含公开
// callback）返回 503，而不是 panic。
func TestTrackerConnectorOAuthNilService(t *testing.T) {
	handler := New(Config{})
	for _, target := range []struct{ method, path string }{
		{http.MethodPost, oauthBeginPath}, {http.MethodGet, oauthStatusPath}, {http.MethodPost, oauthRefreshPath}, {http.MethodPost, oauthRevokePath},
		{http.MethodGet, adminOAuthConfigPath}, {http.MethodPost, adminOAuthConfigSavePath},
	} {
		requireEnvelope(t, serve(t, handler, target.method, target.path, `{}`, adminPrincipal()), http.StatusServiceUnavailable, "tracker_connector.unavailable")
	}
	requireEnvelope(t, serveCallback(t, handler, OAuthCallbackPath+"?state=x", iam.Principal{}), http.StatusServiceUnavailable, "tracker_connector.unavailable")
}
