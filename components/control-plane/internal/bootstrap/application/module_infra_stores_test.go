package application

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

// infraMigrationOrder 固定基础设施升级顺序，新增迁移必须同步核对失败阶段。
var infraMigrationOrder = []string{
	"migrate PostgreSQL secret vault store",
	"migrate PostgreSQL LLM gateway store",
	"migrate PostgreSQL webhook configuration store",
	"migrate PostgreSQL Git connector store",
	"migrate PostgreSQL tracker connector store",
	"migrate PostgreSQL capability registry",
	"migrate PostgreSQL Marketplace asset store",
	"migrate PostgreSQL Skill workspace",
	"migrate PostgreSQL Skill synchronization",
	"migrate PostgreSQL project knowledge",
	"migrate PostgreSQL knowledge control",
	"migrate PostgreSQL enterprise connector",
	"migrate PostgreSQL custom connector",
	"migrate work merge request cache",
	"migrate PostgreSQL Development Environment quota store",
	"migrate historical Workspace schema",
	"migrate PostgreSQL conversation authority store",
	"migrate PostgreSQL Workspace Agent",
	"migrate PostgreSQL Role Agent store",
	"initialize recovery commands",
	"migrate PostgreSQL Bot schema",
	"migrate PostgreSQL Serverless store",
	"migrate PostgreSQL Sandbox Runtime Settings",
	"migrate PostgreSQL Sandbox Catalog",
	"migrate PostgreSQL Toolchain Catalog",
	"migrate PostgreSQL Task orchestration",
	"migrate PostgreSQL Observability Run index",
	"migrate observation content audit",
	"migrate RBAC store",
}

func testKeyProvider(t *testing.T) *llmgateway.AESKeyProvider {
	t.Helper()
	provider, err := llmgateway.NewAESKeyProvider("local-v1", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func setInfraEnvironment(t *testing.T, databaseURL string) {
	t.Helper()
	tokenFile := filepath.Join(t.TempDir(), "memory.token")
	if err := os.WriteFile(tokenFile, []byte("memory-token-0123456789abcdef0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FUSION_DATABASE_URL", databaseURL)
	t.Setenv("FUSION_DIAGNOSTIC_ROOT", t.TempDir())
	t.Setenv("FUSION_PROJECT_MEMORY_URL", "http://127.0.0.1:8085")
	t.Setenv("FUSION_PROJECT_MEMORY_MASTER_TOKEN_FILE", tokenFile)
	t.Setenv("FUSION_PROJECT_MEMORY_LISTEN", "127.0.0.1:0")
	t.Setenv("FUSION_ALLOW_ANONYMOUS_PUBLIC_GIT", "1")
	t.Setenv("FUSION_BUILTIN_EMBEDDING_BASE_URL", "")
	t.Setenv("FUSION_BUILTIN_EMBEDDING_API_KEY", "")
	t.Setenv("FUSION_LEGACY_TASK_STATE_PATH", "")
}

func publicTableCount(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()
	var count int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM information_schema.tables WHERE table_schema = 'public'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func requireInfraStores(t *testing.T, stores *infra) {
	t.Helper()
	present := []bool{
		stores.postgresPool != nil, stores.identityRepository != nil, stores.projectMemoryRuntime != nil,
		stores.gatewayRegistry != nil, stores.webhookConfig != nil, stores.gitRegistry != nil, stores.trackerRegistry != nil, stores.capabilityMetadata != nil,
		stores.marketplaceAssetService != nil, stores.skillWorkspaceRepository != nil, stores.skillSyncRepository != nil,
		stores.projectKnowledgeRepository != nil, stores.knowledgeBaseRepository != nil, stores.enterpriseConnectorRepository != nil,
		stores.customConnectorRepository != nil, stores.memoryRepository != nil, stores.developmentEnvironmentRepository != nil,
		stores.userStateService != nil, stores.modelPolicyService != nil, stores.connectorDefinitionService != nil,
		stores.workspaceAgentRepository != nil, stores.roleAgentRepository != nil,
		stores.recoveryCommands.Pool != nil, stores.serverlessRepository != nil,
		stores.sandboxRuntimeRepository != nil, stores.sandboxCatalogRepository != nil, stores.toolchainRepository != nil,
		stores.taskRepository != nil, stores.observabilityRunService != nil, stores.contentAccessAudit != nil,
		stores.authorizer.Authorizer != nil,
	}
	if index := slices.Index(present, false); index >= 0 {
		t.Fatalf("infra field %d is nil", index)
	}
	if !filepath.IsAbs(stores.diagnosticRoot) {
		t.Fatalf("memory root = %q", stores.diagnosticRoot)
	}
}

func TestOpenInfraSkipsMigrationsForUpgradeOperationThenMigrates(t *testing.T) {
	setInfraEnvironment(t, pgtest.Isolated(t))
	life := newLifecycle()
	defer life.Close()
	opener := newInfraOpener(life, true, testKeyProvider(t))
	if err := opener.openDatabase(); err != nil {
		t.Fatalf("open database: %v", err)
	}
	identityOnly := publicTableCount(t, opener.stores.postgresPool)
	stores, err := openInfra(life, true, testKeyProvider(t))
	if err != nil {
		t.Fatalf("open upgrade infra: %v", err)
	}
	requireInfraStores(t, stores)
	if got := publicTableCount(t, stores.postgresPool); got != identityOnly {
		t.Fatalf("upgrade operation created tables: %d -> %d", identityOnly, got)
	}
	// 第二次打开前先关闭第一次的文件记忆写锁和连接池。
	life.Close()
	migrateLife := newLifecycle()
	defer migrateLife.Close()
	t.Setenv("FUSION_BUILTIN_EMBEDDING_BASE_URL", "https://embedding.example.test/v1")
	t.Setenv("FUSION_BUILTIN_EMBEDDING_API_KEY", "embedding-key")
	stores, err = openInfra(migrateLife, false, testKeyProvider(t))
	if err != nil {
		t.Fatalf("open infra: %v", err)
	}
	requireInfraStores(t, stores)
	if got := publicTableCount(t, stores.postgresPool); got <= identityOnly {
		t.Fatalf("migrations created no tables: %d -> %d", identityOnly, got)
	}
}

func TestOpenInfraRunsMigrationsInOriginalOrder(t *testing.T) {
	setInfraEnvironment(t, pgtest.Isolated(t))
	life := newLifecycle()
	defer life.Close()
	base := newInfraOpener(life, false, testKeyProvider(t))
	if err := base.openDatabase(); err != nil {
		t.Fatalf("open database: %v", err)
	}
	var failures []string
	for failAt := 1; failAt <= len(infraMigrationOrder)+1; failAt++ {
		opener := *base
		opener.life = newLifecycle()
		calls := 0
		opener.migrate = func(skipMigrations bool, _ func(context.Context) error) error {
			if skipMigrations {
				t.Fatal("migrate received the upgrade flag")
			}
			calls++
			if calls == failAt {
				return errors.New("injected migration failure")
			}
			return nil
		}
		err := runInfraSteps(opener.steps()[1:])
		opener.life.Close()
		if failAt > len(infraMigrationOrder) {
			if err != nil {
				t.Fatalf("all migrations pass: %v", err)
			}
			requireInfraStores(t, &opener.stores)
			continue
		}
		failure, ok := errors.AsType[*startupFailure](err)
		if !ok {
			t.Fatalf("failAt %d: error = %v", failAt, err)
		}
		wantCode := 1
		if failure.message == "initialize recovery commands" {
			wantCode = 2
		}
		if failure.code != wantCode {
			t.Fatalf("%s: code = %d, want %d", failure.message, failure.code, wantCode)
		}
		failures = append(failures, failure.message)
	}
	if !slices.Equal(failures, infraMigrationOrder) {
		t.Fatalf("migration order = %q\nwant %q", failures, infraMigrationOrder)
	}
}

func TestOpenInfraStepsRejectMissingPool(t *testing.T) {
	t.Parallel()
	life := newLifecycle()
	defer life.Close()
	opener := newInfraOpener(life, false, testKeyProvider(t))
	opener.stores.diagnosticRoot = t.TempDir()
	opener.migrate = func(bool, func(context.Context) error) error { return nil }
	var failures []string
	for _, step := range opener.steps()[1:] {
		if failure, ok := errors.AsType[*startupFailure](step()); ok {
			failures = append(failures, failure.message)
		}
	}
	want := []string{
		"configure PostgreSQL capability registry",
		"configure PostgreSQL project knowledge",
		"open memory records",
		"configure user state repository",
		"configure PostgreSQL Workspace Agent",
		"configure PostgreSQL Serverless store",
		"configure PostgreSQL Task orchestration",
	}
	if !slices.Equal(failures, want) {
		t.Fatalf("failures = %q\nwant %q", failures, want)
	}
}

func TestOpenInfraDatabaseFailures(t *testing.T) {
	databaseURL := pgtest.Isolated(t)
	cases := []struct {
		name    string
		env     map[string]string
		message string
	}{
		{name: "missing database", env: map[string]string{"FUSION_DATABASE_URL": " "}, message: "configure persistence"},
		{name: "unreachable database", env: map[string]string{"FUSION_DATABASE_URL": "postgres://fusion@127.0.0.1:1/fusion?connect_timeout=1"}, message: "open PostgreSQL identity store"},
		{name: "relative memory root", env: map[string]string{"FUSION_DIAGNOSTIC_ROOT": "memory"}, message: "diagnostics require absolute FUSION_DIAGNOSTIC_ROOT"},
		{name: "project memory", env: map[string]string{"FUSION_PROJECT_MEMORY_URL": ""}, message: "configure project memory runtime"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setInfraEnvironment(t, databaseURL)
			for name, value := range tc.env {
				t.Setenv(name, value)
			}
			life := newLifecycle()
			defer life.Close()
			_, err := openInfra(life, true, testKeyProvider(t))
			requireStartupFailure(t, err, 1, tc.message)
		})
	}
}

func TestOpenInfraReportsEmbeddingAndMemoryFailures(t *testing.T) {
	setInfraEnvironment(t, pgtest.Isolated(t))
	t.Setenv("FUSION_BUILTIN_EMBEDDING_API_KEY", "embedding-key")
	life := newLifecycle()
	defer life.Close()
	_, err := openInfra(life, true, testKeyProvider(t))
	requireStartupFailure(t, err, 1, "initialize built-in Embedding Gateway")

	opener := newInfraOpener(life, true, testKeyProvider(t))
	opener.stores.diagnosticRoot = filepath.Join(t.TempDir(), "missing", "\x00")
	requireStartupFailure(t, opener.openWorkspaceStores(), 1, "open memory records")
}

func TestImportLegacyTaskState(t *testing.T) {
	setInfraEnvironment(t, pgtest.Isolated(t))
	life := newLifecycle()
	defer life.Close()
	stores, err := openInfra(life, false, testKeyProvider(t))
	if err != nil {
		t.Fatalf("open infra: %v", err)
	}
	t.Setenv("FUSION_LEGACY_TASK_STATE_PATH", filepath.Join(t.TempDir(), "missing.json"))
	requireStartupFailure(t, importLegacyTaskState(life.Context(), stores.taskRepository), 1, "import legacy Task state")

	legacyPath := filepath.Join(t.TempDir(), "tasks.json")
	if err = os.WriteFile(legacyPath, []byte(`{"version":3,"records":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FUSION_LEGACY_TASK_STATE_PATH", legacyPath)
	if err = importLegacyTaskState(life.Context(), stores.taskRepository); err != nil {
		t.Fatalf("import empty legacy state: %v", err)
	}
}
