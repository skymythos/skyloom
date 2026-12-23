package application

import (
	"context"
	"errors"
	"testing"

	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxcatalogtest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxsettingstest"
	sandboxruntime "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// executionFakeProvider 是测试用的 Sandbox 提供方，同时支持持久工作区，只记录自己的名字。
type executionFakeProvider struct{ name string }

func (p *executionFakeProvider) Create(context.Context, sandboxruntime.SandboxSpec) (sandboxruntime.Handle, error) {
	return sandboxruntime.Handle{}, errors.New("not implemented")
}
func (p *executionFakeProvider) Get(context.Context, sandboxruntime.Handle) (sandboxruntime.Status, error) {
	return sandboxruntime.Status{}, errors.New("not implemented")
}
func (p *executionFakeProvider) List(context.Context) ([]sandboxruntime.Handle, error) {
	return nil, nil
}
func (p *executionFakeProvider) Bind(context.Context, sandboxruntime.Handle, string, string) error {
	return nil
}
func (p *executionFakeProvider) Delete(context.Context, sandboxruntime.Handle) error { return nil }
func (p *executionFakeProvider) Stop(context.Context, sandboxruntime.Handle) error   { return nil }
func (p *executionFakeProvider) Start(context.Context, sandboxruntime.Handle) error  { return nil }
func (p *executionFakeProvider) EnsurePersistentWorkspace(context.Context, sandboxruntime.PersistentWorkspace) (sandboxruntime.PersistentWorkspaceStatus, error) {
	return sandboxruntime.PersistentWorkspaceStatus{}, nil
}
func (p *executionFakeProvider) GetPersistentWorkspace(context.Context, string) (sandboxruntime.PersistentWorkspaceStatus, error) {
	return sandboxruntime.PersistentWorkspaceStatus{}, nil
}
func (p *executionFakeProvider) DeletePersistentWorkspace(context.Context, string, string) error {
	return nil
}

// countingAgentSandbox 返回一个 Agent Sandbox 工厂，记录调用次数；err 不为 nil 时工厂失败。
func countingAgentSandbox(calls *int, err error) func() (sandboxruntime.Provider, error) {
	return func() (sandboxruntime.Provider, error) {
		*calls++
		if err != nil {
			return nil, err
		}
		return &executionFakeProvider{name: "agent"}, nil
	}
}

// failingCatalogRepository 让 Sandbox 目录的指定操作失败。
type failingCatalogRepository struct {
	*sandboxcatalogtest.MemoryRepository
	failDefinition, failConnection bool
}

func (r *failingCatalogRepository) GetDefinition(ctx context.Context, id string) (sandboxcatalog.ProviderDefinition, error) {
	if r.failDefinition {
		return sandboxcatalog.ProviderDefinition{}, errors.New("definition store unavailable")
	}
	return r.MemoryRepository.GetDefinition(ctx, id)
}

func (r *failingCatalogRepository) SetConnectionStatuses(ctx context.Context, ids []string) error {
	if r.failConnection {
		return errors.New("connection store unavailable")
	}
	return r.MemoryRepository.SetConnectionStatuses(ctx, ids)
}

// failingSettingsRepository 在 fail 打开后让读取运行时设置失败。
type failingSettingsRepository struct {
	*sandboxsettingstest.MemoryRepository
	fail bool
}

func (r *failingSettingsRepository) Get(ctx context.Context) (sandboxsettings.Catalog, error) {
	if r.fail {
		return sandboxsettings.Catalog{}, errors.New("settings store unavailable")
	}
	return r.MemoryRepository.Get(ctx)
}

func newFailingCatalog(t *testing.T, repository *failingCatalogRepository) *sandboxcatalog.Service {
	t.Helper()
	catalog, err := sandboxcatalog.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func newFailingSettings(t *testing.T, repository *failingSettingsRepository) *sandboxsettings.Service {
	t.Helper()
	settings, err := sandboxsettings.New(t.Context(), repository, sandboxsettings.DefaultCatalog(executionTestRunnerImage, executionTestDevelopmentImage))
	if err != nil {
		t.Fatal(err)
	}
	repository.fail = true
	return settings
}

func TestOpenExecutionSandboxesMountsE2BTasksAndAgentSandboxDevelopment(t *testing.T) {
	configureTestManagedE2BEnv(t)
	life := newLifecycle()
	defer life.Close()
	in := newExecutionTestInputs(t, executionTestRunnerImage)
	rt, err := openManagedE2BRuntime(life, in)
	if err != nil {
		t.Fatalf("openManagedE2BRuntime: %v", err)
	}
	in.managedE2B = rt
	calls := 0
	sandboxes, err := openExecutionSandboxes(life, in, nil, countingAgentSandbox(&calls, nil))
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || sandboxes.taskAdapter == nil || sandboxes.developmentAdapter == nil || sandboxes.developmentAdapter == sandboxes.taskAdapter || sandboxes.templateRef != defaultE2BTaskTemplateID {
		t.Fatalf("calls = %d, sandboxes = %+v", calls, sandboxes)
	}
	if sandboxes.taskMountedID != defaultE2BTaskClusterID || sandboxes.agentsMountedID != defaultE2BAgentsClusterID || sandboxes.developmentMountedID != builtinMountedInstanceID() || sandboxes.resolveSandbox == nil {
		t.Fatalf("mounted = %+v", sandboxes)
	}
	catalog, err := in.sandboxRuntimeService.ResolveCatalog(t.Context())
	if err != nil || catalog.ClusterBootstrap == nil || catalog.ClusterBootstrap.Workflow != defaultE2BTaskClusterID || catalog.ClusterBootstrap.Agents != defaultE2BAgentsClusterID || catalog.ClusterBootstrap.Development != builtinMountedInstanceID() {
		t.Fatalf("catalog bootstrap = %+v, %v", catalog.ClusterBootstrap, err)
	}
}

func TestOpenExecutionSandboxesStopsAtTheFirstFailedStep(t *testing.T) {
	configureTestManagedE2BEnv(t)
	life := newLifecycle()
	defer life.Close()
	in := newExecutionTestInputs(t, executionTestRunnerImage)
	rt, err := openManagedE2BRuntime(life, in)
	if err != nil {
		t.Fatal(err)
	}
	in.managedE2B = rt
	calls := 0
	_, err = openExecutionSandboxes(life, in, nil, countingAgentSandbox(&calls, errors.New("no cluster")))
	requireExecutionFailure(t, err, 2, "create Development Environment Agent Sandbox adapter")

	in.developmentProviderMode = "e2b"
	_, err = openExecutionSandboxes(life, in, nil, countingAgentSandbox(&calls, nil))
	requireExecutionFailure(t, err, 2, "unsupported Development Environment Sandbox provider")

	in = newExecutionTestInputs(t, executionTestRunnerImage)
	in.managedE2B = rt
	in.sandboxCatalogService = newFailingCatalog(t, &failingCatalogRepository{MemoryRepository: sandboxcatalogtest.NewMemoryRepository(), failDefinition: true})
	_, err = openExecutionSandboxes(life, in, nil, countingAgentSandbox(&calls, nil))
	requireExecutionFailure(t, err, 2, "bootstrap Sandbox Provider catalog")

	in = newExecutionTestInputs(t, executionTestRunnerImage)
	in.managedE2B = rt
	in.sandboxCatalogService = newFailingCatalog(t, &failingCatalogRepository{MemoryRepository: sandboxcatalogtest.NewMemoryRepository(), failConnection: true})
	_, err = openExecutionSandboxes(life, in, nil, countingAgentSandbox(&calls, nil))
	requireExecutionFailure(t, err, 2, "record mounted Sandbox clusters")
}

func TestOpenTaskSandboxRejectsAnUnknownOrRetiredProvider(t *testing.T) {
	t.Parallel()
	for _, provider := range []string{"agent-sandbox", "cube", "external"} {
		in := newExecutionTestInputs(t, executionTestRunnerImage)
		in.taskProviderMode = provider
		_, err := openTaskSandbox(newLifecycle(), in, nil)
		_, attrs := requireExecutionFailure(t, err, 2, "unsupported Task Sandbox provider")
		if len(attrs) != 2 || attrs[0] != "provider" || attrs[1] != provider {
			t.Fatalf("attrs = %v", attrs)
		}
	}
	in := newExecutionTestInputs(t, executionTestRunnerImage)
	_, err := openTaskSandbox(newLifecycle(), in, nil)
	requireExecutionFailure(t, err, 2, "Task Sandbox provider e2b requires Managed E2B runtime")
}

func TestSelectDevelopmentSandboxCreatesAgentSandboxForDevelopment(t *testing.T) {
	t.Parallel()
	calls := 0
	development, err := selectDevelopmentSandbox("agent-sandbox", countingAgentSandbox(&calls, nil))
	if err != nil || calls != 1 || development == nil {
		t.Fatalf("development = %v, calls = %d, err = %v", development, calls, err)
	}
	_, err = selectDevelopmentSandbox("agent-sandbox", countingAgentSandbox(&calls, errors.New("no cluster")))
	requireExecutionFailure(t, err, 2, "create Development Environment Agent Sandbox adapter")
}

func TestBootstrapBuiltinSandboxCatalogFollowsTheProviderModes(t *testing.T) {
	t.Parallel()
	in := newExecutionTestInputs(t, executionTestRunnerImage)
	in.taskProviderMode, in.developmentProviderMode = e2bProviderID, "none"
	sandboxes := executionSandboxes{taskMountedID: "e2b-task-pool"}
	if err := bootstrapBuiltinSandboxCatalog(in, &sandboxes); err != nil || sandboxes.taskMountedID != "e2b-task-pool" || sandboxes.developmentMountedID != "" {
		t.Fatalf("skip = %+v, %v", sandboxes, err)
	}
	in.developmentProviderMode = "agent-sandbox"
	if err := bootstrapBuiltinSandboxCatalog(in, &sandboxes); err != nil {
		t.Fatal(err)
	}
	if sandboxes.taskMountedID != "e2b-task-pool" || sandboxes.developmentMountedID != builtinMountedInstanceID() || sandboxes.resolveSandbox != nil {
		t.Fatalf("e2b task = %+v", sandboxes)
	}
	in.sandboxRuntimeService = newFailingSettings(t, &failingSettingsRepository{MemoryRepository: sandboxsettingstest.NewMemoryRepository()})
	requireExecutionFailure(t, bootstrapBuiltinSandboxCatalog(in, &sandboxes), 2, "resolve Sandbox Runtime Profile for catalog")
}

func TestRuntimeAllocationWitnessRequiresBothSides(t *testing.T) {
	t.Parallel()
	if _, err := (runtimeAllocationWitness{}).ListActiveAllocations(t.Context()); err == nil {
		t.Fatal("incomplete witness succeeded")
	}
}

func TestRecordMountedSandboxClustersDeduplicatesAndReportsSettingsFailures(t *testing.T) {
	t.Parallel()
	in := newExecutionTestInputs(t, executionTestRunnerImage)
	if err := recordMountedSandboxClusters(t.Context(), in.sandboxCatalogService, in.sandboxRuntimeService, executionSandboxes{}); err != nil {
		t.Fatalf("empty = %v", err)
	}
	sandboxes := executionSandboxes{developmentMountedID: "cluster-a", taskMountedID: "cluster-b"}
	if err := recordMountedSandboxClusters(t.Context(), in.sandboxCatalogService, in.sandboxRuntimeService, sandboxes); err != nil {
		t.Fatal(err)
	}
	catalog, err := in.sandboxRuntimeService.ResolveCatalog(t.Context())
	if err != nil || catalog.ClusterBootstrap == nil || catalog.ClusterBootstrap.Development != "cluster-a" || catalog.ClusterBootstrap.Agents != "cluster-b" {
		t.Fatalf("bootstrap = %+v, %v", catalog.ClusterBootstrap, err)
	}
	settings := newFailingSettings(t, &failingSettingsRepository{MemoryRepository: sandboxsettingstest.NewMemoryRepository()})
	err = recordMountedSandboxClusters(t.Context(), in.sandboxCatalogService, settings, sandboxes)
	requireExecutionFailure(t, err, 2, "initialize mounted Sandbox cluster bindings")
}
