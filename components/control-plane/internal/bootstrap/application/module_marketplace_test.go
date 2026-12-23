package application

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxcatalogtest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxsettingstest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/skillsynctest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/skillworkspacetest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/toolchaintest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
)

type fakeGitCredentials struct{}

func (fakeGitCredentials) ResolveReadOnlySync(context.Context, gitconnector.ReadOnlySyncRequest) (gitconnector.ResolvedSyncCredential, error) {
	return gitconnector.ResolvedSyncCredential{}, errPlanningFixture
}

// useFakeCapabilityS3 把能力包存储的环境变量指向一个总是报告桶已存在的本地 S3 替身。
func useFakeCapabilityS3(t *testing.T) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	t.Cleanup(server.Close)
	endpoint, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{
		"FUSION_CAPABILITY_S3_ENDPOINT": endpoint.Host, "FUSION_CAPABILITY_S3_ACCESS_KEY": "access", "FUSION_CAPABILITY_S3_SECRET_KEY": "secret",
		"FUSION_CAPABILITY_S3_BUCKET": "capabilities", "FUSION_CAPABILITY_S3_REGION": "us-east-1", "FUSION_CAPABILITY_S3_SECURE": "0",
	} {
		t.Setenv(key, value)
	}
}

func lazyPool(t *testing.T, dsn string) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func validMarketplaceDependencies(t *testing.T, pool *pgxpool.Pool) marketplaceDependencies {
	t.Helper()
	assets, err := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	models, err := workspaceagent.NewPlatformModelResolver(fakePlanningGateway{})
	if err != nil {
		t.Fatal(err)
	}
	keys, err := llmgateway.NewAESKeyProvider("local-v1", []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	return marketplaceDependencies{
		postgresPool: pool, sandboxRuntimeRepository: sandboxsettingstest.NewMemoryRepository(), sandboxCatalogRepository: sandboxcatalogtest.NewMemoryRepository(),
		toolchainRepository: toolchaintest.NewMemoryRepository(), capabilityMetadata: capabilityregistry.NewMemory(), skillWorkspaceRepository: skillworkspacetest.NewMemoryRepository(),
		skillSyncRepository: skillsynctest.NewMemoryRepository(), gitCredentials: fakeGitCredentials{}, marketplaceAssets: assets,
		workspaceAgentModels: models, keyProvider: keys, runnerImage: "registry.example/fusion-runner:v1", developmentEnvironmentImage: "registry.example/development:v1",
	}
}

func TestBuildMarketplaceMigratesAndStartsSkillSync(t *testing.T) {
	useFakeCapabilityS3(t)
	pool := lazyPool(t, pgtest.Isolated(t))
	life := newLifecycle()
	services, err := buildMarketplace(life, false, validMarketplaceDependencies(t, pool))
	if err != nil {
		t.Fatal(err)
	}
	defer life.Close()
	if services.SandboxRuntime == nil || services.SandboxCatalog == nil || services.Toolchain == nil || services.CapabilityBlobs == nil || services.CapabilityRegistry == nil || services.EnvironmentConfig == nil || services.SkillWorkspace == nil || services.SkillSync == nil {
		t.Fatalf("services = %#v", services)
	}
	if !slices.Equal(life.background, []string{"skill-sync-scheduler"}) || len(life.stops) != 1 {
		t.Fatalf("background = %v, stops = %d", life.background, len(life.stops))
	}
	var exists bool
	if err = pool.QueryRow(t.Context(), `SELECT to_regclass('environment_config_environments') IS NOT NULL`).Scan(&exists); err != nil || !exists {
		t.Fatalf("migrated tables = %v, error %v", exists, err)
	}
}

func TestBuildMarketplaceUpgradeSkipsMigrationAndScheduler(t *testing.T) {
	useFakeCapabilityS3(t)
	life := newLifecycle()
	services, err := buildMarketplace(life, true, validMarketplaceDependencies(t, lazyPool(t, "postgres://fusion@127.0.0.1:1/unreachable")))
	if err != nil || services.SkillSync == nil {
		t.Fatalf("upgrade services = %#v, error %v", services, err)
	}
	if len(life.background) != 0 || len(life.stops) != 0 {
		t.Fatalf("upgrade started background = %v, stops = %d", life.background, len(life.stops))
	}
}

func TestBuildMarketplaceReportsTheFailingStep(t *testing.T) {
	useFakeCapabilityS3(t)
	unreachable := lazyPool(t, "postgres://fusion@127.0.0.1:1/unreachable")
	for _, test := range []struct {
		name    string
		upgrade bool
		mutate  func(*marketplaceDependencies)
		code    int
		message string
	}{
		{"sandbox settings", true, func(d *marketplaceDependencies) { d.sandboxRuntimeRepository = nil }, 1, "open Sandbox Runtime Settings"},
		{"sandbox catalog", true, func(d *marketplaceDependencies) { d.sandboxCatalogRepository = nil }, 1, "open Sandbox Catalog service"},
		{"toolchain", true, func(d *marketplaceDependencies) { d.toolchainRepository = nil }, 1, "open Toolchain Catalog service"},
		{"capability registry", true, func(d *marketplaceDependencies) { d.capabilityMetadata = nil }, 1, "open capability registry"},
		{"environment repository", true, func(d *marketplaceDependencies) { d.postgresPool = nil }, 1, "configure logical environment repository"},
		{"environment migration", false, func(*marketplaceDependencies) {}, 1, "migrate logical environment repository"},
		{"environment service", true, func(d *marketplaceDependencies) { d.keyProvider = nil }, 1, "configure logical environment service"},
		{"skill workspace", true, func(d *marketplaceDependencies) { d.skillWorkspaceRepository = nil }, 1, "open Skill workspace service"},
		{"skill reader", true, func(d *marketplaceDependencies) { d.gitCredentials = nil }, 1, "open Skill Git reader"},
		{"skill coordinator", true, func(d *marketplaceDependencies) { d.skillSyncRepository = nil }, 1, "open Skill synchronization coordinator"},
	} {
		t.Run(test.name, func(t *testing.T) {
			deps := validMarketplaceDependencies(t, unreachable)
			test.mutate(&deps)
			life := newLifecycle()
			defer life.Close()
			_, err := buildMarketplace(life, test.upgrade, deps)
			assertStartupFailure(t, err, test.code, test.message)
			if len(life.background) != 0 {
				t.Fatalf("failed build started %v", life.background)
			}
		})
	}
}

func TestMarketplaceStepsRejectMissingDependencies(t *testing.T) {
	t.Setenv("FUSION_CAPABILITY_S3_ENDPOINT", "")
	_, _, err := openCapabilityRegistry(t.Context(), capabilityregistry.NewMemory())
	assertStartupFailure(t, err, 1, "open S3 capability blob store")
	assets, err := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	assertStartupFailure(t, configureMarketplaceAssets(assets, nil, nil, mcpendpoint.Policy{}, nil), 2, "connect Marketplace packages")
	_, err = startSkillSync(newLifecycle(), true, skillsynctest.NewMemoryRepository(), fakeGitCredentials{}, nil)
	assertStartupFailure(t, err, 1, "open Skill Git publisher")
}

func assertStartupFailure(t *testing.T, err error, code int, message string) {
	t.Helper()
	failure, ok := errors.AsType[*startupFailure](err)
	if !ok || failure.code != code || failure.message != message || failure.err == nil {
		t.Fatalf("startup failure = %#v, want [%d] %q", err, code, message)
	}
}
