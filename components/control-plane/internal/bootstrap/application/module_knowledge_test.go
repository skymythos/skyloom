package application

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store/memstore"

	"github.com/jackc/pgx/v5/pgxpool"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	projectknowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/project"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func moduleTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func moduleTestKeyProvider(t *testing.T) *llmgateway.AESKeyProvider {
	t.Helper()
	keys, err := llmgateway.NewAESKeyProvider("test-v1", []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	return keys
}

func moduleTestGatewayRegistry(t *testing.T, pool *pgxpool.Pool, keys *llmgateway.AESKeyProvider) *llmgateway.Registry {
	t.Helper()
	return llmgateway.NewService(llmgateway.NewPostgresRepository(pool), keys)
}

func TestBuildIdentityBootstrapsPublicGitSitesOnce(t *testing.T) {
	pool := moduleTestPool(t)
	ctx := context.Background()
	identityRepository := identity.NewPostgresRepository(pool)
	gitRepository := gitconnector.NewPostgresRepository(pool)
	for _, migrate := range []func(context.Context) error{identityRepository.Migrate, gitRepository.Migrate} {
		if err := migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	registry := gitconnector.NewService(gitRepository, moduleTestKeyProvider(t))
	t.Setenv("FUSION_SETUP_TOKEN", "setup-token")
	for range 2 {
		module, err := buildIdentity(identityRepository, registry)
		if err != nil {
			t.Fatal(err)
		}
		if module.service == nil || module.session == nil || module.authenticator == nil || module.authMode != "postgres_session" {
			t.Fatalf("module = %+v", module)
		}
		if module.setupHandler == nil {
			t.Fatal("setup handler is nil")
		}
	}
	member := identity.WithPrincipal(ctx, identity.Principal{SubjectID: "member"})
	if available, err := registry.ListAvailable(member); err != nil || len(available) != 0 {
		t.Fatalf("disabled defaults are available: %#v, %v", available, err)
	}
	admin := identity.WithPrincipal(ctx, identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	saved := make(map[string]gitconnector.Connector)
	for _, id := range []string{"github-com", "gitlab-com"} {
		connector, err := gitRepository.GetConnector(ctx, id)
		if err != nil || connector.Enabled || connector.Revision != 1 || connector.APIBaseURL == "" {
			t.Fatalf("public Git site %s = %+v, error = %v", id, connector, err)
		}
		connector.Enabled, connector.Name = true, "Company "+connector.Name
		if saved[id], err = registry.Save(admin, gitconnector.SaveRequest{Connector: connector, ExpectedRevision: 1}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := buildIdentity(identityRepository, registry); err != nil {
		t.Fatal(err)
	}
	for id, want := range saved {
		connector, err := gitRepository.GetConnector(ctx, id)
		if err != nil || connector != want || connector.Revision != 2 {
			t.Fatalf("admin Git site %s after restart = %+v, error = %v; want %+v", id, connector, err, want)
		}
	}
}

func TestBuildIdentityReportsGitBootstrapFailure(t *testing.T) {
	t.Parallel()
	pool := moduleTestPool(t)
	pool.Close()
	registry := gitconnector.NewService(gitconnector.NewPostgresRepository(pool), moduleTestKeyProvider(t))
	_, err := buildIdentity(identity.NewPostgresRepository(pool), registry)
	requireStartupFailure(t, err, 1, "bootstrap Git connector")
	if errors.Unwrap(err) == nil {
		t.Fatal("failure does not wrap the cause")
	}
}

func knowledgeTestEnv(t *testing.T) {
	t.Helper()
	t.Setenv("FUSION_LIGHTRAG_NAMESPACE_ASSERTION_KEY", strings.Repeat("a", 32))
	t.Setenv("FUSION_KNOWLEDGE_S3_ENDPOINT", "http://127.0.0.1:9")
	t.Setenv("FUSION_KNOWLEDGE_S3_BUCKET", "knowledge")
	t.Setenv("FUSION_KNOWLEDGE_S3_ACCESS_KEY", "access")
	t.Setenv("FUSION_KNOWLEDGE_S3_SECRET_KEY", "secret")
	t.Setenv("FUSION_LIGHTRAG_ORG_ID", "")
	t.Setenv("FUSION_LIGHTRAG_BASE_URL", "")
	t.Setenv("FUSION_LIGHTRAG_API_KEY", "")
}

func newKnowledgeTestDeps(t *testing.T) knowledgeDeps {
	t.Helper()
	pool := moduleTestPool(t)
	ctx := context.Background()
	projectRepository, err := projectknowledge.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	baseRepository, err := knowledge.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	identityRepository := identity.NewPostgresRepository(pool)
	for _, migrate := range []func(context.Context) error{identityRepository.Migrate, projectRepository.Migrate, baseRepository.Migrate} {
		if err = migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	keys := moduleTestKeyProvider(t)
	return knowledgeDeps{memory: memstore.New(), pool: pool, projectRepo: projectRepository, baseRepo: baseRepository, keyProvider: keys, gatewayRegistry: moduleTestGatewayRegistry(t, pool, keys), identity: identity.NewService(identityRepository)}
}

func TestBuildKnowledgeAssemblesServices(t *testing.T) {
	knowledgeTestEnv(t)
	deps := newKnowledgeTestDeps(t)
	module, err := buildKnowledge(t.Context(), deps)
	if err != nil {
		t.Fatal(err)
	}
	if module.projects == nil || module.sources == nil || module.groupChat == nil || module.base == nil {
		t.Fatalf("module = %+v", module)
	}
}

func TestBuildKnowledgeSkipsMigrationForUpgradeOperation(t *testing.T) {
	knowledgeTestEnv(t)
	deps := newKnowledgeTestDeps(t)
	deps.skipMigrations = true
	if _, err := buildKnowledge(t.Context(), deps); err != nil {
		t.Fatal(err)
	}
}

func TestBuildKnowledgeReportsConfigurationFailures(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(t *testing.T, deps *knowledgeDeps)
		code    int
		message string
	}{
		{"project repository missing", func(_ *testing.T, deps *knowledgeDeps) { deps.projectRepo = nil }, 1, "open project knowledge service"},
		{"object storage invalid", func(t *testing.T, _ *knowledgeDeps) { t.Setenv("FUSION_KNOWLEDGE_S3_BUCKET", "") }, 1, "configure Knowledge source object storage"},
		{"assertion key too short", func(t *testing.T, _ *knowledgeDeps) { t.Setenv("FUSION_LIGHTRAG_NAMESPACE_ASSERTION_KEY", "short") }, 1, "configure LightRAG backend"},
		{"repository missing", func(_ *testing.T, deps *knowledgeDeps) { deps.baseRepo = nil }, 1, "open knowledge base service"},
		{"incomplete LightRAG bootstrap", func(t *testing.T, _ *knowledgeDeps) { t.Setenv("FUSION_LIGHTRAG_ORG_ID", "org-1") }, 1, "incomplete LightRAG Runtime bootstrap configuration"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			knowledgeTestEnv(t)
			deps := newKnowledgeTestDeps(t)
			tc.mutate(t, &deps)
			_, err := buildKnowledge(t.Context(), deps)
			requireStartupFailure(t, err, tc.code, tc.message)
		})
	}
}

func TestOpenGroupChatFailureCodes(t *testing.T) {
	knowledgeTestEnv(t)
	pool := moduleTestPool(t)
	pool.Close()
	if _, err := openGroupChat(pool, nil, false); !errors.Is(err, StartupError(2)) {
		t.Fatalf("migration failure = %v, want StartupError(2)", err)
	}
	if _, err := openGroupChat(nil, nil, true); err == nil {
		t.Fatal("nil pool opened group chat")
	} else {
		requireStartupFailure(t, err, 2, "configure group chat authority")
	}
}

func TestMapWorkspaceValidation(t *testing.T) {
	t.Parallel()
	other := errors.New("database down")
	tests := []struct {
		name string
		in   error
		want error
	}{
		{"nil", nil, nil},
		{"identity not found", identity.ErrNotFound, knowledge.ErrNotFound},
		{"canceled", context.Canceled, context.Canceled},
		{"deadline", context.DeadlineExceeded, context.DeadlineExceeded},
		{"other", other, knowledge.ErrForbidden},
	}
	for _, tc := range tests {
		if got := mapWorkspaceValidation(tc.in); !errors.Is(got, tc.want) {
			t.Fatalf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestBootstrapLightRAGRuntime(t *testing.T) {
	knowledgeTestEnv(t)
	deps := newKnowledgeTestDeps(t)
	server := httptest.NewServer(nil)
	defer server.Close()
	backend, err := knowledge.NewLightRAGBackend(server.Client(), []byte(strings.Repeat("a", 32)))
	if err != nil {
		t.Fatal(err)
	}
	service, err := knowledge.New(knowledge.Config{Repository: deps.baseRepo, Backend: backend, Cipher: deps.keyProvider, GatewayModels: deps.gatewayRegistry})
	if err != nil {
		t.Fatal(err)
	}
	if err = bootstrapLightRAGRuntime(t.Context(), service); err != nil {
		t.Fatalf("empty configuration: %v", err)
	}
	t.Setenv("FUSION_LIGHTRAG_ORG_ID", "org-1")
	t.Setenv("FUSION_LIGHTRAG_BASE_URL", server.URL)
	t.Setenv("FUSION_LIGHTRAG_API_KEY", "key")
	for range 2 {
		if err = bootstrapLightRAGRuntime(t.Context(), service); err != nil {
			t.Fatalf("bootstrap: %v", err)
		}
	}
	binding, err := service.GetOrganizationRuntime(context.Background(), knowledge.Principal{SubjectID: "environment", SystemAdmin: true}, "org-1")
	if err != nil || binding.OrganizationID != "org-1" {
		t.Fatalf("binding = %+v, %v", binding, err)
	}
}

func TestBootstrapLightRAGRuntimeReportsFailure(t *testing.T) {
	knowledgeTestEnv(t)
	deps := newKnowledgeTestDeps(t)
	backend, err := knowledge.NewLightRAGBackend(httptest.NewServer(nil).Client(), []byte(strings.Repeat("a", 32)))
	if err != nil {
		t.Fatal(err)
	}
	service, err := knowledge.New(knowledge.Config{Repository: deps.baseRepo, Backend: backend, Cipher: deps.keyProvider})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FUSION_LIGHTRAG_ORG_ID", "org-1")
	t.Setenv("FUSION_LIGHTRAG_BASE_URL", "not a url")
	t.Setenv("FUSION_LIGHTRAG_API_KEY", "key")
	requireStartupFailure(t, bootstrapLightRAGRuntime(t.Context(), service), 1, "bootstrap LightRAG Org Runtime")
}

func TestWorkspaceResolversMapUnknownWorkspaceToNotFound(t *testing.T) {
	t.Parallel()
	deps := newKnowledgeTestDeps(t)
	ctx := context.Background()
	if err := workspaceValidator(deps.identity)(ctx, "missing-workspace"); !errors.Is(err, knowledge.ErrNotFound) {
		t.Fatalf("validator error = %v, want ErrNotFound", err)
	}
	if _, err := workspaceOrganizationResolver(deps.identity)(ctx, "missing-workspace"); !errors.Is(err, knowledge.ErrNotFound) {
		t.Fatalf("resolver error = %v, want ErrNotFound", err)
	}
}
