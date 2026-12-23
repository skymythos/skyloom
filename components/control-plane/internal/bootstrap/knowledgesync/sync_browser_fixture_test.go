package knowledgesync

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/maasintegration"
	customconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/customconnectortest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	trackerconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/trackerconnectortest"
	httpcapability "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/capability"
	httpconnectorevents "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/connectorevents"
	httpconsolestate "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/consolestate"
	httpidempotency "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/idempotency"
	httpidentity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/identity"
	httpknowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/knowledge"
	httpmaas "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/maasintegration"
	openapikeyhttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/openapikey"
	httpplatform "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/platformconfig"
	httpresponse "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	httpruntime "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/runtimeadmin"
	httptrackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/trackerconnector"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestKnowledgeSyncBrowserFixture 仅在显式启用时提供回环验收服务；生产dist与领域HTTP层均不插桩。
// IAM会话及授权真实执行，任务/知识/幂等使用独立PG；供应商和索引边界复用集成夹具。
func TestKnowledgeSyncBrowserFixture(t *testing.T) {
	if os.Getenv("FUSION_KNOWLEDGE_SYNC_BROWSER") != "1" {
		t.Skip("opt-in browser harness")
	}
	root, err := filepath.Abs("../../../../..")
	if err != nil {
		t.Fatal(err)
	}
	artifacts := os.Getenv("FUSION_KNOWLEDGE_SYNC_BROWSER_DIR")
	if artifacts == "" {
		artifacts = ".fusion/knowledge-sync-verify/browser"
	}
	directory := filepath.Join(root, artifacts)
	if err = os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	pool, fixture := knowledgeSyncBrowserPostgres(t)
	knowledgeSyncBrowserAccounts(t, fixture)
	mux := knowledgeSyncBrowserMux(t, fixture, pool, filepath.Join(root, "components/console/web/dist"))
	listener, err := net.Listen("tcp", "127.0.0.1:4195")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Addr: listener.Addr().String(), Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	info := map[string]any{"baseUrl": "http://" + listener.Addr().String(), "workspaceId": knowledgeSyncApplicationWorkspace, "knowledgeBaseId": fixture.base.ID, "password": "local-browser-verify-password", "accounts": map[string]string{"owner": "owner@example.invalid", "member": "member@example.invalid", "platform": "platform@example.invalid"}, "boundaries": []string{"Lark/GitHub upstream metadata/content", "index backend"}}
	encoded, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(directory, "setup.json"), encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Log("browser harness ready on loopback port 4195")
	knowledgeSyncBrowserWait(t, server, done, filepath.Join(directory, "stop"))
}

func knowledgeSyncBrowserPostgres(t *testing.T) (*pgxpool.Pool, *knowledgeSyncApplicationFixture) {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	tasks, err := documentsync.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = tasks.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	bases, err := knowledge.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = bases.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	fixture := newKnowledgeSyncApplicationFixtureWithRepositories(t, tasks, bases)
	fixture.tree.documents["docx:guide"] = fixture.tree.documents["wiki:root"][:1]
	fixture.tree.documents["docx:secret"] = fixture.tree.documents["wiki:private"][:1]
	fixture.service.tree = knowledgeSyncBrowserTree{knowledgeSyncApplicationTree: fixture.tree}
	fixture.service.git = knowledgeSyncBrowserGit{source: fixture.connectors}
	return pool, fixture
}

func knowledgeSyncBrowserAccounts(t *testing.T, f *knowledgeSyncApplicationFixture) {
	t.Helper()
	for _, principal := range []iam.Principal{f.owner, f.member, f.platform} {
		var random [32]byte
		if _, err := rand.Read(random[:]); err != nil {
			t.Fatal(err)
		}
		token := base64.RawURLEncoding.EncodeToString(random[:])
		hash := sha256.Sum256([]byte(token))
		now := time.Now().UTC()
		if err := f.identityRepository.CreateSession(t.Context(), iam.Session{ID: uuid.NewString(), UserID: principal.SubjectID, TokenHash: hash[:], CreatedAt: now, LastSeenAt: now, IdleExpires: now.Add(time.Hour), AbsoluteEnds: now.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
		if err := f.identities.ChangePassword(t.Context(), token, "", "local-browser-verify-password"); err != nil {
			t.Fatal(err)
		}
		progress, err := f.identities.SaveAccountOnboarding(t.Context(), principal, iam.SaveAccountOnboardingInput{Action: "complete-setup"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.identities.SaveAccountOnboarding(t.Context(), principal, iam.SaveAccountOnboardingInput{Action: "dismiss-tour", ExpectedRevision: progress.Revision}); err != nil {
			t.Fatal(err)
		}
	}
}

func knowledgeSyncBrowserMux(t *testing.T, f *knowledgeSyncApplicationFixture, pool *pgxpool.Pool, dist string) *http.ServeMux {
	t.Helper()
	mux := http.NewServeMux()
	auth := iam.NewSessionAuthenticator(f.identities)
	store := httpidempotency.NewPostgresStore(pool)
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	protect := func(next http.Handler) http.Handler { return auth.Middleware(httpidempotency.Middleware(store, next)) }
	mux.Handle("POST /auth/login", auth.LoginHandler())
	mux.Handle("POST /auth/logout", auth.LogoutHandler())
	identity := httpidentity.New(httpidentity.Config{Onboarding: f.identities, Organizations: f.identities, PersonalInstructions: f.identities, OnboardingConnectors: knowledgeSyncBrowserDefinitions{source: f.connectors}})
	handleAll(mux, []string{"/api/v1/auth/", "/api/v1/account/", "/api/v1/organization/", "/api/v1/workspace/", "/api/v1/team/"}, protect(identity))
	knowledgeHandler := httpknowledge.New(httpknowledge.Config{Knowledge: f.knowledge})
	handleAll(mux, knowledgeHandler.Paths(), protect(knowledgeHandler))
	syncHandler := SyncHTTP{Service: f.service}
	RegisterSyncRoutes(mux, syncHandler, protect, syncHandler.ImportMiddleware(protect, store))
	openApiKeyHandler := openapikeyhttp.Handler{Service: *f.openApiKeys}
	handleAll(mux, openApiKeyHandler.Paths(), protect(openApiKeyHandler))
	knowledgeSyncBrowserPlatform(t, mux, f, pool, protect)
	knowledgeSyncBrowserMaaS(t, mux, f, pool, auth.Middleware)
	knowledgeSyncBrowserOptionalCatalog(mux, protect)
	knowledgeSyncBrowserNotifications(t, mux, auth, pool)
	// 未配置的开发机保持真实503，验收证据明确记录此非目标服务限制。
	runtime := httpruntime.New(httpruntime.Services{})
	handleAll(mux, []string{"/api/v1/development-environment/", "/api/v1/serverless/", "/api/v1/agent-runtime/", "/api/v1/sandbox-access/"}, protect(runtime))
	mux.Handle("/api/", http.NotFoundHandler())
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.Handle("/", http.FileServer(http.Dir(dist)))
	return mux
}

func knowledgeSyncBrowserMaaS(t *testing.T, mux *http.ServeMux, f *knowledgeSyncApplicationFixture, pool *pgxpool.Pool, auth func(http.Handler) http.Handler) {
	t.Helper()
	store := maasintegration.NewPostgresStore(pool)
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	service, err := maasintegration.NewService(maasintegration.Config{}, store, f.identityRepository, f.identities, nil)
	if err != nil {
		t.Fatal(err)
	}
	// 与生产装配一致，保留命令实时鉴权；未选择的真实部署不创建账号或访问上游。
	handler := httpmaas.New(service)
	handleEachWrapped(mux, handler.Paths(), auth, handler)
}

func knowledgeSyncBrowserOptionalCatalog(mux *http.ServeMux, protect func(http.Handler) http.Handler) {
	// 个人模型凭据与 MCP 未装配，使用正式处理器的503；平台模型目录仍读取真实PG。
	models := httpplatform.New(httpplatform.Config{})
	mux.Handle("GET /api/v1/user-llm-credential/status", protect(models))
	capabilities := httpcapability.New(httpcapability.Config{})
	mux.Handle("GET /api/v1/marketplace/asset-list", protect(capabilities))
	mux.Handle("GET /api/v1/capability/list", protect(capabilities))
}

func knowledgeSyncBrowserPlatform(t *testing.T, mux *http.ServeMux, f *knowledgeSyncApplicationFixture, pool *pgxpool.Pool, protect func(http.Handler) http.Handler) {
	t.Helper()
	keys, err := llmgateway.NewAESKeyProvider("browser-local", bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	if err = iam.NewPostgresRepository(pool).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	models := llmgateway.NewPostgresRepository(pool)
	if err = models.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	custom, err := customconnector.New(customconnector.Config{Repository: customconnectortest.NewMemoryRepository(), Cipher: keys, Exchanger: customconnector.NewHTTPExchanger(&http.Client{Timeout: time.Second})})
	if err != nil {
		t.Fatal(err)
	}
	platform := httpplatform.New(httpplatform.Config{LLMGateways: llmgateway.NewService(models, keys), Knowledge: f.knowledge, CustomConnectors: custom, Enterprise: knowledgeSyncBrowserEnterprise{source: f.connectors}, GitConnectors: knowledgeSyncBrowserGit{source: f.connectors}, ConnectorDefinitions: knowledgeSyncBrowserDefinitions{source: f.connectors}})
	handleAll(mux, platform.Paths(), protect(platform))
	events := httpconnectorevents.New(httpconnectorevents.Config{})
	handleAll(mux, events.Paths(), protect(events))
	trackerHandler := httptrackerconnector.New(httptrackerconnector.Config{Connectors: trackerconnector.NewService(trackerconnectortest.NewMemoryRepository(), keys)})
	handleAll(mux, trackerHandler.Paths(), protect(trackerHandler))
	mux.HandleFunc("GET "+httptrackerconnector.OAuthCallbackPath, trackerHandler.OAuthCallback)
	enterprise := knowledgeSyncBrowserEnterprise{source: f.connectors}
	mux.HandleFunc("GET /auth/enterprise/providers", func(w http.ResponseWriter, r *http.Request) {
		httpresponse.OK(w, r, map[string]any{"providers": enterprise.ListProviderStatuses(r.Context(), iam.DefaultOrganizationID)})
	})
}

func handleAll(mux *http.ServeMux, patterns []string, handler http.Handler) {
	for _, pattern := range patterns {
		mux.Handle(pattern, handler)
	}
}

func handleEachWrapped(mux *http.ServeMux, patterns []string, wrap func(http.Handler) http.Handler, handler http.Handler) {
	for _, pattern := range patterns {
		mux.Handle(pattern, wrap(handler))
	}
}

func knowledgeSyncBrowserNotifications(t *testing.T, mux *http.ServeMux, auth *iam.SessionAuthenticator, _ *pgxpool.Pool) {
	t.Helper()
	// 身份服务使用真实MemoryRepository；未装配依赖PG身份表的通知订阅，真实handler返回503。
	// Console沿既有legacy策略读取，不提供伪造的授权快照或通知成功状态。
	handler := httpconsolestate.New(httpconsolestate.Config{Revalidate: auth.AuthenticateRequest})
	mux.Handle("GET /api/v1/console/state-events", auth.Middleware(handler))
}

func knowledgeSyncBrowserWait(t *testing.T, server *http.Server, done <-chan error, stop string) {
	t.Helper()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				t.Fatal(err)
			}
			return
		case <-ticker.C:
			if _, err := os.Stat(stop); err == nil {
				_ = server.Close()
				return
			}
		case <-t.Context().Done():
			return
		}
	}
}
