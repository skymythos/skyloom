package application

import (
	"context"
	"errors"
	"reflect"
	goruntime "runtime"
	"strings"
	"testing"

	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/requirement"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/recovery"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/secretlease"
	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	sandboxruntime "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// newBuildExecutionInputs 返回可以创建真实任务管理器的执行域输入：PostgreSQL 任务仓库、恢复命令、需求快照和连接器密钥。
func newBuildExecutionInputs(t *testing.T) executionInputs {
	t.Helper()
	t.Setenv("FUSION_SANDBOX_TOKEN_KEY", executionTestTokenKey)
	t.Setenv("FUSION_RUNTIME_SNAPSHOT_S3_ENDPOINT", "")
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	configureTestManagedE2BEnv(t)
	in := newExecutionTestInputs(t, executionTestRunnerImage)
	in.postgresPool = newExecutionTestPool(t)
	in.keyProvider = newExecutionTestKeyProvider(t)
	taskRepository, err := remotetask.NewPostgresRepository(in.postgresPool)
	if err != nil {
		t.Fatal(err)
	}
	in.taskRepository = taskRepository
	in.recoveryCommands = recovery.PostgresStore{Pool: in.postgresPool}
	for _, migrate := range []func(context.Context) error{identity.NewPostgresRepository(in.postgresPool).Migrate, taskRepository.Migrate, in.recoveryCommands.Migrate} {
		if err = migrate(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	store, err := requirement.NewFilesystemStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	in.requirementSnapshots, in.customConnectorService = store, executionCustomConnectors{}
	in.developmentEnvironmentRepository = developmentenvironment.NewPostgresRepository(nil)
	return in
}

// fakeAgentSandboxFactory 返回一个记录调用次数的 Agent Sandbox 工厂，并检查它收到的 broker。
func fakeAgentSandboxFactory(t *testing.T, calls *int, err error) agentSandboxFactory {
	return func(opts Options, broker *secretlease.PostgresBroker) (sandboxruntime.Provider, error) {
		*calls++
		if broker == nil || opts.SandboxNamespace != "fusion" {
			t.Errorf("factory input = %+v, broker = %v", opts, broker)
		}
		if err != nil {
			return nil, err
		}
		return &executionFakeProvider{name: "agent"}, nil
	}
}

func newBuildTestLifecycle(t *testing.T) *lifecycle {
	t.Helper()
	life := newLifecycle()
	t.Cleanup(life.Close)
	return life
}

// buildTestExecution 用假 Agent Sandbox 装配执行域，并在测试结束时关闭任务管理器。
func buildTestExecution(t *testing.T, in executionInputs) *execution {
	t.Helper()
	calls := 0
	module, err := buildExecution(newBuildTestLifecycle(t), in, fakeAgentSandboxFactory(t, &calls, nil))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(module.remoteManager.Close)
	if calls != 1 {
		t.Fatalf("Agent Sandbox factory calls = %d, want 1 (development reuses the task adapter)", calls)
	}
	return module
}

func TestBuildExecutionWiresTheTaskManagerAndDevelopmentEnvironment(t *testing.T) {
	module := buildTestExecution(t, newBuildExecutionInputs(t))
	if module.remoteManager == nil || module.developmentEnvironmentService == nil || module.capabilityProvisioner == nil {
		t.Fatalf("module = %+v", module)
	}
	if module.platformCLISigner == nil || module.enterpriseDocumentBroker != nil {
		t.Fatalf("task services = %+v", module)
	}
	if _, ok := module.managedRoleSecretLeases.(*secretlease.PostgresBroker); !ok {
		t.Fatalf("managed role leases = %T", module.managedRoleSecretLeases)
	}
}

func TestBuildExecutionStopsAtTheFirstFailedStep(t *testing.T) {
	in := newExecutionTestInputs(t, executionTestRunnerImage)
	in.opts.DriverMode = "local"
	calls := 0
	_, err := buildExecution(newBuildTestLifecycle(t), in, fakeAgentSandboxFactory(t, &calls, nil))
	requireExecutionFailure(t, err, 2, "unsupported execution mode; local fake/opencode modes were removed, use kubernetes Runner V1")

	in.opts.DriverMode = "kubernetes"
	_, err = buildExecution(newBuildTestLifecycle(t), in, fakeAgentSandboxFactory(t, &calls, nil))
	requireExecutionFailure(t, err, 1, "configure PostgreSQL Secret Lease broker")
	if calls != 0 {
		t.Fatalf("factory called %d times before the broker exists", calls)
	}

	in = newBuildExecutionInputs(t)
	_, err = buildExecution(newBuildTestLifecycle(t), in, fakeAgentSandboxFactory(t, &calls, errors.New("no service account")))
	if cause, _ := requireExecutionFailure(t, err, 2, "create Development Environment Agent Sandbox adapter"); cause != "no service account" {
		t.Fatalf("cause = %q", cause)
	}

	t.Setenv("FUSION_MANAGED_E2B_API_URL", "")
	_, err = buildExecution(newBuildTestLifecycle(t), in, fakeAgentSandboxFactory(t, &calls, nil))
	requireExecutionFailure(t, err, 2, "load Managed E2B config")
	configureTestManagedE2BEnv(t)

	t.Setenv("FUSION_SANDBOX_TOKEN_KEY", "short")
	_, err = buildExecution(newBuildTestLifecycle(t), in, fakeAgentSandboxFactory(t, &calls, nil))
	requireExecutionFailure(t, err, 2, "configure task knowledge access")
}

func TestBuildExecutionServicesReportsTheManagerAndWitnessFailures(t *testing.T) {
	in := newBuildExecutionInputs(t)
	broker, err := openSecretLeaseBroker(in.postgresPool, in.keyProvider, false)
	if err != nil {
		t.Fatal(err)
	}
	endpoints := resolveExecutionEndpoints(in.opts)
	sandboxes := executionSandboxes{taskAdapter: &executionFakeProvider{name: "task"}, developmentAdapter: &executionFakeProvider{name: "development"}, templateRef: builtinGroupSandboxTemplateRef}

	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "ftp://otel")
	_, err = buildExecutionServices(in, broker, endpoints, sandboxes)
	if cause, _ := requireExecutionFailure(t, err, 2, "create remote task manager"); !strings.Contains(cause, "OTLP exporter endpoint") {
		t.Fatalf("cause = %q", cause)
	}

	// 目录服务为空时任务管理器已经创建，无法关闭它；用单独的数据库避免影响其他测试。
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	isolated := newBuildExecutionInputs(t)
	isolated.sandboxCatalogService = nil
	_, err = buildExecutionServices(isolated, broker, endpoints, sandboxes)
	requireExecutionFailure(t, err, 2, "configure Sandbox allocation witness")
}

// funcName 返回函数值对应的函数名，用于检查登记的关闭函数。
func funcName(fn func()) string {
	return goruntime.FuncForPC(reflect.ValueOf(fn).Pointer()).Name()
}

func TestStartWorkspaceTasksRegistersShutdownInOrder(t *testing.T) {
	in := newBuildExecutionInputs(t)
	manager := buildTestExecution(t, in).remoteManager
	life := newLifecycle()
	tasks, err := startWorkspaceTasks(life, &knowledge.Service{}, manager, in.postgresPool, &identity.Service{}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if tasks.application.Tasks == nil || tasks.interactions == nil || tasks.interactions.handler == nil {
		t.Fatalf("tasks = %+v", tasks)
	}
	if len(life.stops) != 2 || !strings.Contains(funcName(life.stops[0]), "ConfigureQuality") || !strings.Contains(funcName(life.stops[1]), "Manager).Close") {
		t.Fatalf("stops = %d, first = %s", len(life.stops), funcName(life.stops[0]))
	}
	life.Close()
}

func TestStartWorkspaceTasksReportsEachFailure(t *testing.T) {
	in := newBuildExecutionInputs(t)
	manager := buildTestExecution(t, in).remoteManager

	t.Setenv("FUSION_OBSERVABILITY_BACKEND", "greptimedb")
	t.Setenv("FUSION_OBSERVABILITY_QUERY_ENDPOINT", "ftp://greptime")
	life := newLifecycle()
	_, err := startWorkspaceTasks(life, &knowledge.Service{}, manager, in.postgresPool, &identity.Service{}, nil, false)
	requireExecutionFailure(t, err, 2, "configure knowledge quality")
	if len(life.stops) != 0 {
		t.Fatalf("stops = %d after the knowledge quality failure", len(life.stops))
	}

	t.Setenv("FUSION_OBSERVABILITY_BACKEND", "")
	closed := newExecutionTestPool(t)
	closed.Close()
	life = newLifecycle()
	_, err = startWorkspaceTasks(life, &knowledge.Service{}, manager, closed, &identity.Service{}, nil, false)
	requireExecutionFailure(t, err, 2, "configure unified interactions")
	if len(life.stops) != 2 {
		t.Fatalf("stops = %d, want the knowledge worker and the manager", len(life.stops))
	}
	life.Close()
}
