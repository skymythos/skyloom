package trackerconnector_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	trackerconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/trackerconnectortest"
)

// jiraSiteURL 是测试用部署级 Jira 站点；mock 的 accessible-resources 必须返回
// 同一 authority，Complete 才能选中 cloud id。
const jiraSiteURL = "https://acme.atlassian.net"

// saveJiraConnector 保存一个启用中的 jira connector 并返回持久化定义。
func saveJiraConnector(t *testing.T, registry *trackerconnector.Registry, id string) trackerconnector.Connector {
	t.Helper()
	connector, err := registry.Save(adminContext(), trackerconnector.SaveRequest{Connector: trackerconnector.Connector{
		ID: id, Name: "Acme Jira", Provider: trackerconnector.ProviderJira, BaseURL: jiraSiteURL, Enabled: true,
	}})
	if err != nil {
		t.Fatal(err)
	}
	return connector
}

// saveJiraOAuthConfig 保存部署级 OAuth app 配置。
func saveJiraOAuthConfig(t *testing.T, registry *trackerconnector.Registry, connectorID string) {
	t.Helper()
	if _, err := registry.SaveOAuthConfig(adminContext(), trackerconnector.SaveOAuthConfigRequest{
		ConnectorID: connectorID, ClientID: "client-1", ClientSecret: "client-secret-1",
	}); err != nil {
		t.Fatal(err)
	}
}

// fakeJWT 构造一个只有 payload 有意义的 JWT（用于 account_id 提取测试）。
func fakeJWT(subject string) string {
	payload, _ := json.Marshal(map[string]string{"sub": subject})
	return "header." + base64.RawURLEncoding.EncodeToString(payload) + ".signature"
}

// workspaceUserContext 返回可访问工作区 w 的登录用户（OAuth 方法要求 workspace
// 访问权）。
func workspaceUserContext(userID string) context.Context {
	return identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: userID, WorkspaceIDs: []string{"w"}})
}

// multiWorkspaceUserContext 返回可访问 w 与 w2 的用户，用于跨工作区隔离测试。
func multiWorkspaceUserContext(userID string) context.Context {
	return identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: userID, WorkspaceIDs: []string{"w", "w2"}})
}

// oauthMockServer 是 Atlassian token / accessible-resources 端点的 httptest double。
// 每个测试可调整状态码、token 与资源列表；所有请求都被记录供断言。
type oauthMockServer struct {
	t   *testing.T
	srv *httptest.Server

	mu              sync.Mutex
	tokenRequests   []url.Values
	resourceCalls   int
	tokenStatus     int
	resourceStatus  int
	accessToken     string
	refreshToken    string
	expiresIn       int64
	resources       []trackerconnector.AtlassianResource
	resourceAuth    string
	resourceAuthSet bool
	issueStatus     int
	issueBody       string
	lastIssuePath   string
	lastIssueAuth   string
}

// newOAuthMockServer 返回默认成功的 mock：token 端点发 access/refresh token，
// resources 端点返回与 jiraSiteURL 匹配的 cloud-1。
func newOAuthMockServer(t *testing.T) *oauthMockServer {
	t.Helper()
	server := &oauthMockServer{
		t:              t,
		accessToken:    fakeJWT("account-42"),
		refreshToken:   "refresh-token-1",
		expiresIn:      3600,
		tokenStatus:    http.StatusOK,
		issueStatus:    http.StatusOK,
		issueBody:      defaultJiraIssueBody,
		resourceStatus: http.StatusOK,
		resources: []trackerconnector.AtlassianResource{{
			ID: "cloud-1", URL: jiraSiteURL, Name: "Acme",
			Scopes: []string{"read:jira-work", "offline_access"},
		}},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/token", server.serveToken)
	mux.HandleFunc("/resources", server.serveResources)
	mux.HandleFunc("/jira/", server.serveIssue)
	server.srv = httptest.NewServer(mux)
	t.Cleanup(server.srv.Close)
	return server
}

// URL 返回 mock 的完整路径。
func (m *oauthMockServer) URL(path string) string { return m.srv.URL + path }

// setTokenResponse 调整 token 端点的响应。
func (m *oauthMockServer) setTokenResponse(status int, access, refresh string, expiresIn int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tokenStatus, m.accessToken, m.refreshToken, m.expiresIn = status, access, refresh, expiresIn
}

// setResourceResponse 调整 resources 端点的状态与列表。
func (m *oauthMockServer) setResourceResponse(status int, resources []trackerconnector.AtlassianResource) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.resourceStatus, m.resources = status, resources
}

// lastTokenRequest 返回最近一次 token 请求的表单。
func (m *oauthMockServer) lastTokenRequest() url.Values {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.tokenRequests) == 0 {
		return nil
	}
	return m.tokenRequests[len(m.tokenRequests)-1]
}

// serveToken 处理 POST /token：校验 Basic 认证并返回 token JSON。
func (m *oauthMockServer) serveToken(writer http.ResponseWriter, request *http.Request) {
	if err := request.ParseForm(); err != nil {
		http.Error(writer, "bad form", http.StatusBadRequest)
		return
	}
	user, password, hasBasic := request.BasicAuth()
	if request.Method != http.MethodPost || !hasBasic || user != "client-1" || password != "client-secret-1" {
		http.Error(writer, "unauthorized", http.StatusUnauthorized)
		return
	}
	m.mu.Lock()
	m.tokenRequests = append(m.tokenRequests, request.PostForm)
	status, access, refresh, expiresIn := m.tokenStatus, m.accessToken, m.refreshToken, m.expiresIn
	m.mu.Unlock()
	writer.Header().Set("Content-Type", "application/json")
	if status != http.StatusOK {
		writer.WriteHeader(status)
		_, _ = writer.Write([]byte(`{"error":"invalid_grant"}`))
		return
	}
	_ = json.NewEncoder(writer).Encode(map[string]any{
		"access_token": access, "refresh_token": refresh, "expires_in": expiresIn,
		"scope": "read:jira-work offline_access", "token_type": "Bearer",
	})
}

// defaultJiraIssueBody 是 mock 的 issue 响应：summary/status/project/ADF description。
const defaultJiraIssueBody = `{"key":"PROJ-7","fields":{"summary":"Fix login","status":{"name":"In Progress"},"project":{"key":"PROJ"},"description":{"type":"doc","version":1,"content":[{"type":"paragraph","content":[{"type":"text","text":"Body with "},{"type":"text","text":"bold","marks":[{"type":"strong"}]}]}]}}}`

// setIssueResponse 调整 mock issue 端点的状态与响应体。
func (m *oauthMockServer) setIssueResponse(status int, body string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.issueStatus, m.issueBody = status, body
}

// lastIssueRequest 返回最近一次 issue 请求的路径与 Authorization 头。
func (m *oauthMockServer) lastIssueRequest() (string, string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastIssuePath, m.lastIssueAuth
}

// serveIssue 处理 GET /jira/... 的 Jira REST issue 请求。
func (m *oauthMockServer) serveIssue(writer http.ResponseWriter, request *http.Request) {
	m.mu.Lock()
	m.lastIssuePath, m.lastIssueAuth = request.URL.Path, request.Header.Get("Authorization")
	status, body := m.issueStatus, m.issueBody
	m.mu.Unlock()
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	if status == http.StatusOK {
		_, _ = writer.Write([]byte(body))
	}
}

// serveResources 处理 GET /resources：要求 Bearer access token。
func (m *oauthMockServer) serveResources(writer http.ResponseWriter, request *http.Request) {
	authorization := request.Header.Get("Authorization")
	m.mu.Lock()
	m.resourceCalls++
	m.resourceAuth = authorization
	m.resourceAuthSet = true
	status, resources := m.resourceStatus, m.resources
	m.mu.Unlock()
	if request.Method != http.MethodGet || !strings.HasPrefix(authorization, "Bearer ") {
		http.Error(writer, "unauthorized", http.StatusUnauthorized)
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	if status != http.StatusOK {
		writer.WriteHeader(status)
		return
	}
	_ = json.NewEncoder(writer).Encode(resources)
}

// newOAuthRegistry 装配一个带 mock 端点与已配置 jira app 的 registry。
func newOAuthRegistry(t *testing.T, server *oauthMockServer) (*trackerconnector.Registry, *trackerconnectortest.MemoryRepository) {
	t.Helper()
	registry, repository, _ := newTestRegistry(t, trackerconnector.WithOAuthSettings(trackerconnector.OAuthSettings{
		RedirectURI:            "https://fusion.example/api/v1/tracker-connectors/oauth/callback",
		AuthorizeURL:           server.URL("/authorize"),
		TokenURL:               server.URL("/token"),
		AccessibleResourcesURL: server.URL("/resources"),
		JiraAPIBaseURL:         server.URL("/jira"),
	}))
	saveJiraConnector(t, registry, "jira-acme")
	saveJiraOAuthConfig(t, registry, "jira-acme")
	return registry, repository
}

// beginAuthorization 发起授权并返回 begin 与从 URL 中取回的原 state。
func beginAuthorization(t *testing.T, registry *trackerconnector.Registry, ctx context.Context, returnTo string) (trackerconnector.AuthorizationBegin, string) {
	t.Helper()
	begin, err := registry.BeginAuthorization(ctx, "jira-acme", "w", returnTo)
	if err != nil {
		t.Fatal(err)
	}
	return begin, authorizationState(t, begin)
}

// authorizationState 从授权 URL 的 query 中取回 state。
func authorizationState(t *testing.T, begin trackerconnector.AuthorizationBegin) string {
	t.Helper()
	parsed, err := url.Parse(begin.AuthorizationURL)
	if err != nil {
		t.Fatal(err)
	}
	state := parsed.Query().Get("state")
	if state == "" {
		t.Fatalf("authorization url has no state: %s", begin.AuthorizationURL)
	}
	return state
}
