package application

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxcatalogtest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxsettingstest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/toolchaintest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	executionTestRunnerImage      = "registry.example/fusion/runner@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	executionTestDevelopmentImage = "registry.example/fusion/dev@sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	executionTestTokenKey         = "0123456789abcdef0123456789abcdef"
)

// requireExecutionFailure 断言 err 是指定退出码和日志消息的启动失败，返回它的原因和日志属性。
func requireExecutionFailure(t *testing.T, err error, code int, message string) (cause string, attrs []any) {
	t.Helper()
	failure, ok := errors.AsType[*startupFailure](err)
	if !ok || failure.code != code || failure.message != message {
		t.Fatalf("err = %v, want startup failure [%d] %q", err, code, message)
	}
	if failure.err != nil {
		cause = failure.err.Error()
	}
	return cause, failure.attrs
}

// startTestE2BServer 启动测试用的最小标准 E2B HTTP 替身，并在测试结束时关闭。
func startTestE2BServer(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && (r.URL.Path == "/sandboxes" || r.URL.Path == "/templates"):
			_ = json.NewEncoder(w).Encode([]e2bclient.SandboxInfo{})
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-test", TemplateID: defaultE2BTaskTemplateID, ClientID: "local"})
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// configureTestManagedE2BEnv 注入标准 E2B 启动测试所需环境变量。
func configureTestManagedE2BEnv(t *testing.T) string {
	t.Helper()
	apiURL := startTestE2BServer(t)
	t.Setenv("FUSION_MANAGED_E2B_ENABLED", "true")
	t.Setenv("FUSION_MANAGED_E2B_API_URL", apiURL)
	t.Setenv("FUSION_MANAGED_E2B_API_KEY", "test-e2b-api-key")
	t.Setenv("FUSION_MANAGED_E2B_DATA_PROXY_ADDR", strings.TrimPrefix(apiURL, "http://"))
	t.Setenv("FUSION_MANAGED_TRANSCRIPT_S3_MEMORY", "true")
	return apiURL
}

// newExecutionTestInputs 用内存仓库创建执行域需要的目录、运行时设置和 Toolchain 服务。
func newExecutionTestInputs(t *testing.T, runnerImage string) executionInputs {
	t.Helper()
	settings, err := sandboxsettings.New(t.Context(), sandboxsettingstest.NewMemoryRepository(), sandboxsettings.DefaultCatalog(runnerImage, executionTestDevelopmentImage))
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := sandboxcatalog.New(sandboxcatalogtest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	toolchains, err := toolchain.New(toolchaintest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	return executionInputs{
		opts:             Options{DriverMode: "kubernetes", RunnerImage: runnerImage, DevelopmentEnvironmentImage: executionTestDevelopmentImage, SandboxNamespace: "fusion", SandboxInstallationID: "fusion-local"},
		taskProviderMode: e2bProviderID, developmentProviderMode: "agent-sandbox", resolvedRuntimeDir: t.TempDir(),
		sandboxCatalogService: catalog, sandboxRuntimeService: settings, toolchainService: toolchains, knowledgeBaseService: &knowledge.Service{},
	}
}

func newExecutionTestKeyProvider(t *testing.T) *llmgateway.AESKeyProvider {
	t.Helper()
	keys, err := llmgateway.NewAESKeyProvider("execution-test", []byte(executionTestTokenKey))
	if err != nil {
		t.Fatal(err)
	}
	return keys
}

func newExecutionTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestRequireKubernetesDriverAcceptsOnlyTheExactMode(t *testing.T) {
	t.Parallel()
	if err := requireKubernetesDriver("kubernetes"); err != nil {
		t.Fatalf("kubernetes rejected: %v", err)
	}
	cause, attrs := requireExecutionFailure(t, requireKubernetesDriver(" kubernetes"), 2, "unsupported execution mode; local fake/opencode modes were removed, use kubernetes Runner V1")
	if cause != "" || len(attrs) != 2 || attrs[0] != "mode" || attrs[1] != " kubernetes" {
		t.Fatalf("cause = %q, attrs = %v", cause, attrs)
	}
}

func TestResolveExecutionEndpointsDefaultsToTheSandboxNamespace(t *testing.T) {
	t.Parallel()
	defaults := resolveExecutionEndpoints(Options{SandboxNamespace: "team"})
	if defaults.internalBaseURL != "http://fusion-control-plane.team.svc.cluster.local:8080" || defaults.taskProxyAddress != "fusion-control-plane.team.svc.cluster.local:8082" {
		t.Fatalf("defaults = %+v", defaults)
	}
	configured := resolveExecutionEndpoints(Options{SandboxNamespace: "team", SandboxInternalBaseURL: " http://cp.internal:8080/ ", SandboxTaskProxyAddress: " proxy:8082 "})
	if configured.internalBaseURL != "http://cp.internal:8080" || configured.taskProxyAddress != "proxy:8082" {
		t.Fatalf("configured = %+v", configured)
	}
}

func TestRemoteManagerRefReportsMissingTaskBeforeTheManagerExists(t *testing.T) {
	t.Parallel()
	ref := &remoteManagerRef{}
	access := connectorTaskAccess(ref.authorizeConnectorRead)
	if err := access(context.Background(), "task-1", "user-1", "workspace-1"); !errors.Is(err, remotetask.ErrTaskNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestOpenSecretLeaseBrokerMigratesUnlessUpgrading(t *testing.T) {
	t.Parallel()
	keys := newExecutionTestKeyProvider(t)
	requireExecutionFailure(t, func() error { _, err := openSecretLeaseBroker(nil, keys, false); return err }(), 1, "configure PostgreSQL Secret Lease broker")
	pool := newExecutionTestPool(t)
	broker, err := openSecretLeaseBroker(pool, keys, false)
	if err != nil || broker == nil {
		t.Fatalf("broker = %v, %v", broker, err)
	}
	if _, err = openSecretLeaseBroker(pool, keys, true); err != nil {
		t.Fatalf("upgrade broker: %v", err)
	}
	pool.Close()
	_, err = openSecretLeaseBroker(pool, keys, false)
	if cause, _ := requireExecutionFailure(t, err, 1, "migrate PostgreSQL Secret Lease broker"); cause == "" {
		t.Fatal("migration failure has no cause")
	}
}
