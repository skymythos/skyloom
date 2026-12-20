package trackerconnectorhttp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

// fakeAtlassian 提供 token 交换与 accessible-resources 两个端点，记录收到的
// 表单，用于断言 authorization_code 交换与 refresh 轮换真的经过 HTTP。
type fakeAtlassian struct {
	mu     sync.Mutex
	forms  []url.Values
	server *httptest.Server
}

func newFakeAtlassian(t *testing.T) *fakeAtlassian {
	t.Helper()
	fake := &fakeAtlassian{}
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth/token", func(writer http.ResponseWriter, request *http.Request) {
		if err := request.ParseForm(); err != nil {
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		fake.mu.Lock()
		fake.forms = append(fake.forms, request.PostForm)
		fake.mu.Unlock()
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"access_token":"access-1","refresh_token":"refresh-1","token_type":"Bearer","scope":"read:jira-work offline_access","expires_in":3600}`))
	})
	mux.HandleFunc("/oauth/accessible-resources", func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`[{"id":"cloud-1","url":"https://acme.atlassian.net","name":"Acme","scopes":["read:jira-work"]}]`))
	})
	fake.server = httptest.NewServer(mux)
	t.Cleanup(fake.server.Close)
	return fake
}

func (f *fakeAtlassian) grantTypes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	types := make([]string, 0, len(f.forms))
	for _, form := range f.forms {
		types = append(types, form.Get("grant_type"))
	}
	return types
}

// newPostgresTrackerRegistry 在隔离数据库上迁移 identity 与 tracker 表，并注入
// 指向 fakeAtlassian 的 OAuth 端点，返回带一个 enabled jira connector 的服务。
func newPostgresTrackerRegistry(t *testing.T, fake *fakeAtlassian) *trackerconnector.Registry {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = iam.NewPostgresRepository(pool).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	// tracker 的授权/事务表以 uuid 外键引用 users，测试先写入 admin 与 member。
	for _, user := range []struct{ id, email string }{{adminUserID, "admin@example.com"}, {memberUserID, "member@example.com"}} {
		if _, err = pool.Exec(t.Context(), `INSERT INTO users(id,email,display_name,status,password_hash,created_at,updated_at) VALUES($1,$2,'Test User','active','not-a-real-hash',now(),now())`, user.id, user.email); err != nil {
			t.Fatal(err)
		}
	}
	repository := trackerconnector.NewPostgresRepository(pool)
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	keys, err := llmgateway.NewAESKeyProvider("test-v1", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	registry := trackerconnector.NewService(repository, keys, trackerconnector.WithOAuthSettings(trackerconnector.OAuthSettings{
		RedirectURI:            "https://fusion.example/api/v1/tracker-connectors/oauth/callback",
		TokenURL:               fake.server.URL + "/oauth/token",
		AccessibleResourcesURL: fake.server.URL + "/oauth/accessible-resources",
	}))
	admin := iam.WithPrincipal(context.Background(), iam.Principal{SubjectID: adminUserID, Roles: []iam.Role{iam.RoleSystemAdmin}})
	if _, err = registry.Save(admin, trackerconnector.SaveRequest{Connector: trackerconnector.Connector{
		ID: "jira-acme", Name: "Acme Jira", Provider: trackerconnector.ProviderJira, BaseURL: "https://acme.atlassian.net", Enabled: true,
	}}); err != nil {
		t.Fatal(err)
	}
	return registry
}

// TestPostgresTrackerOAuthHTTPFlow 覆盖 Jira OAuth 经 HTTP 的端到端：管理员 app
// 配置（secret 只写不读、CAS 409）、begin/status/callback/refresh/revoke 的
// state 事务与授权 CAS，以及 issue 端点的 Jira workspace 分支。
func TestPostgresTrackerOAuthHTTPFlow(t *testing.T) {
	fake := newFakeAtlassian(t)
	registry := newPostgresTrackerRegistry(t, fake)
	handler := New(Config{Connectors: registry})
	member := iamPrincipal(memberUserID, "w")
	admin := iamAdminPrincipal(adminUserID)

	save := `{"connectorId":"jira-acme","clientId":"client-1","clientSecret":"client-secret-1","expectedRevision":0}`
	requireEnvelope(t, serve(t, handler, http.MethodPost, adminOAuthConfigSavePath, save, admin), http.StatusOK, "ok")
	requireEnvelope(t, serve(t, handler, http.MethodPost, adminOAuthConfigSavePath, save, admin), http.StatusConflict, "tracker_connector.revision_conflict")
	configRecorder := serve(t, handler, http.MethodGet, adminOAuthConfigPath+"?connectorId=jira-acme", "", admin)
	config := requireEnvelope(t, configRecorder, http.StatusOK, "ok")
	if decodeData(t, config)["secretConfigured"] != true || strings.Contains(configRecorder.Body.String(), "client-secret-1") {
		t.Fatalf("oauth config status = %s", configRecorder.Body.String())
	}

	beginRecorder := serve(t, handler, http.MethodPost, oauthBeginPath, `{"connectorId":"jira-acme","workspaceId":"w","returnTo":"/connectors/jira"}`, member)
	begin := requireEnvelope(t, beginRecorder, http.StatusOK, "ok")
	authorizationURL, _ := decodeData(t, begin)["authorizationUrl"].(string)
	parsed, err := url.Parse(authorizationURL)
	if err != nil || parsed.Query().Get("redirect_uri") != "https://fusion.example/api/v1/tracker-connectors/oauth/callback" || len(parsed.Query().Get("state")) < 40 {
		t.Fatalf("authorization URL = %q, err = %v", authorizationURL, err)
	}
	state := parsed.Query().Get("state")
	callbackRecorder := serveCallback(t, handler, OAuthCallbackPath+"?state="+url.QueryEscape(state)+"&code=code-1", iam.Principal{})
	if callbackRecorder.Code != http.StatusFound || !redirectHas(callbackRecorder.Header().Get("Location"), "trackerAuthorization", "ok") || !redirectHas(callbackRecorder.Header().Get("Location"), "connectorId", "jira-acme") {
		t.Fatalf("callback = %d location = %q", callbackRecorder.Code, callbackRecorder.Header().Get("Location"))
	}

	statusPath := oauthStatusPath + "?connectorId=jira-acme&workspaceId=w"
	status := requireEnvelope(t, serve(t, handler, http.MethodGet, statusPath, "", member), http.StatusOK, "ok")
	if data := decodeData(t, status); data["authorized"] != true || data["cloudId"] != "cloud-1" || data["revision"] != float64(1) {
		t.Fatalf("status after callback = %#v", data)
	}

	requireEnvelope(t, serve(t, handler, http.MethodPost, oauthRefreshPath, `{"connectorId":"jira-acme","workspaceId":"w"}`, member), http.StatusOK, "ok")
	status = requireEnvelope(t, serve(t, handler, http.MethodGet, statusPath, "", member), http.StatusOK, "ok")
	if data := decodeData(t, status); data["revision"] != float64(2) {
		t.Fatalf("revision after refresh = %#v", data)
	}
	if grants := fake.grantTypes(); len(grants) != 2 || grants[0] != "authorization_code" || grants[1] != "refresh_token" {
		t.Fatalf("token grant types = %#v", grants)
	}

	requireEnvelope(t, serve(t, handler, http.MethodPost, oauthRevokePath, `{"connectorId":"jira-acme","workspaceId":"w","expectedRevision":99}`, member), http.StatusConflict, "tracker_connector.revision_conflict")
	requireEnvelope(t, serve(t, handler, http.MethodPost, oauthRevokePath, `{"connectorId":"jira-acme","workspaceId":"w","expectedRevision":2}`, member), http.StatusOK, "ok")
	status = requireEnvelope(t, serve(t, handler, http.MethodGet, statusPath, "", member), http.StatusOK, "ok")
	if data := decodeData(t, status); data["authorized"] != false {
		t.Fatalf("status after revoke = %#v", data)
	}

	issue := issuePath + "?connectorId=jira-acme&uri=" + url.QueryEscape("https://acme.atlassian.net/browse/DAL-1")
	requireEnvelope(t, serve(t, handler, http.MethodGet, issue, "", member), http.StatusBadRequest, "tracker_connector.workspace_required")
	requireEnvelope(t, serve(t, handler, http.MethodGet, issue+"&workspaceId=w", "", member), http.StatusPreconditionFailed, "tracker_connector.credential_unavailable")
}

const (
	memberUserID = "11111111-1111-1111-1111-111111111111"
	adminUserID  = "22222222-2222-2222-2222-222222222222"
)

// iamPrincipal 是带工作区访问权的成员 principal。
func iamPrincipal(userID, workspaceID string) iam.Principal {
	return iam.Principal{SubjectID: userID, WorkspaceIDs: []string{workspaceID}}
}

// iamAdminPrincipal 是系统管理员 principal（平台操作员与域层 admin 双重门槛）。
func iamAdminPrincipal(userID string) iam.Principal {
	return iam.Principal{SubjectID: userID, Roles: []iam.Role{iam.RoleSystemAdmin}}
}
