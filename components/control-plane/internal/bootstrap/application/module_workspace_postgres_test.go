package application

import (
	"context"
	"reflect"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

// workspacePersonalMemoryFixture 只用于构造；装配过程不读取个人记忆。
type workspacePersonalMemoryFixture struct{ personalmemory.Service }

func (workspacePersonalMemoryFixture) CreateSnapshot(context.Context, identity.Principal, personalmemory.CreateSnapshotRequest) (personalmemory.Snapshot, error) {
	return personalmemory.Snapshot{}, nil
}

func (workspacePersonalMemoryFixture) GetSnapshot(context.Context, identity.Principal, string) (personalmemory.Snapshot, error) {
	return personalmemory.Snapshot{}, nil
}

type workspacePlatformModelsFixture struct{}

func (workspacePlatformModelsFixture) ResolvePlatformAgentModel(context.Context) (llmgateway.ResolvedModel, error) {
	return llmgateway.ResolvedModel{}, nil
}

func (workspacePlatformModelsFixture) ResolvePlatformCredential(context.Context, string, uint64) (string, error) {
	return "", nil
}

type workspaceRuntimeFixture struct{ agentruntime.Runtime }

// workspaceModuleFixture 是一套只依赖 PostgreSQL 的工作区装配输入。
type workspaceModuleFixture struct {
	pool       *pgxpool.Pool
	repository *workspaceagent.PostgresRepository
	flowDesign *workspaceFlowDesignFixture
	deps       workspaceDeps
}

func newWorkspaceModuleFixture(t *testing.T) workspaceModuleFixture {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository, err := workspaceagent.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	memory := workspacePersonalMemoryFixture{}
	contexts, err := workspaceagent.NewContextAssembler(memory)
	if err != nil {
		t.Fatal(err)
	}
	models, err := workspaceagent.NewPlatformModelResolver(workspacePlatformModelsFixture{})
	if err != nil {
		t.Fatal(err)
	}
	flowDesign := &workspaceFlowDesignFixture{}
	deps := workspaceDeps{
		tasks: taskcontract.Application{Tasks: workspaceTaskServiceFixture{}}, pool: pool, models: models, personalMemory: memory,
		repository: repository, flowDesign: flowDesign, contexts: contexts, runtime: workspaceRuntimeFixture{},
	}
	return workspaceModuleFixture{pool: pool, repository: repository, flowDesign: flowDesign, deps: deps}
}

func (f workspaceModuleFixture) roleDeps(t *testing.T, life *lifecycle, workspace workspaceModule, late roleLateBindings) roleDeps {
	t.Helper()
	return roleDeps{
		life: life, pool: f.pool, memory: projectMemoryTestRuntime(t, f.pool), workspace: workspace, late: late, models: f.deps.models,
		personalMemory: f.deps.personalMemory, flowDesign: f.flowDesign, repository: f.repository,
		identities: identity.NewService(identitytest.NewMemoryRepository()),
	}
}

// assertLegacyCloneTransferBinding 防止组合根重新绑定 PG Git 执行队列。
func assertLegacyCloneTransferBinding(t *testing.T, worker *workspaceagent.RepositoryCloneWorker) {
	t.Helper()
	queue := reflect.ValueOf(worker).Elem().FieldByName("config").FieldByName("Repository")
	if queue.IsNil() || queue.Elem().Type() != reflect.TypeFor[workspaceagent.LegacyProjectRepositoryCloneTransfer]() {
		t.Fatal("production clone worker is not bound to the legacy transfer adapter")
	}
}

// 真实 PostgreSQL：buildWorkspace 与 buildRoles 按原顺序连接全部端口，迁移执行环境绑定表，
// 并把 Role IM 的两个关闭函数登记到同一个 lifecycle。
func TestBuildWorkspaceAndRolesAgainstRealPostgres(t *testing.T) {
	t.Setenv("FUSION_PUBLIC_BASE_URL", "")
	t.Setenv("FUSION_POD_IP", "")
	fixture := newWorkspaceModuleFixture(t)
	workspace, err := buildWorkspace(fixture.deps)
	if err != nil {
		t.Fatal(err)
	}
	if !fixture.repository.AssistantOnly || !fixture.flowDesign.resolver {
		t.Fatal("buildWorkspace did not configure the local conversation repository and the Flow Design resolver")
	}
	if workspace.application == nil || workspace.queryTools == nil || workspace.queryAuthorizer == nil || workspace.chatWorkflowTools == nil || workspace.serverless == nil {
		t.Fatalf("workspace module is incomplete: %+v", workspace)
	}
	if workspace.assistantPageQuery.Conversations != workspace.conversations.turns {
		t.Fatal("the Assistant page query does not read the Workspace Agent turns")
	}
	if workspace.assistantPageQuery.Threads != workspace.application {
		t.Fatal("the Assistant Thread diagnosis is not bound to the authorized project application")
	}

	var automatic *roleAutoRuntime
	life := newLifecycle()
	deps := fixture.roleDeps(t, life, workspace, roleLateBindings{automatic: &automatic})
	roles, err := buildRoles(deps)
	if err != nil {
		t.Fatal(err)
	}
	if roles.agents.service == nil || roles.agents.invoker == nil || roles.agents.local.Transport == nil || roles.tools == nil || roles.cloneWorker == nil {
		t.Fatalf("role module is incomplete: %+v", roles)
	}
	assertLegacyCloneTransferBinding(t, roles.cloneWorker)
	if roles.governance == nil {
		t.Fatal("the chat allowlist was not configured")
	}
	if roles.agents.memory.contributions == nil {
		t.Fatal("role memory files were not configured")
	}

	var table *string
	if err = fixture.pool.QueryRow(t.Context(), `SELECT to_regclass('execution_environment_bindings')::text`).Scan(&table); err != nil || table == nil {
		t.Fatalf("role execution bindings were not migrated: %v", err)
	}
	if workspace.conversations.client.Authorize == nil {
		t.Fatal("conversation mode authorization was not bound")
	}
	life.Close()
}

func TestBuildWorkspaceReportsEachConstructionStage(t *testing.T) {
	fixture := newWorkspaceModuleFixture(t)
	cases := []struct {
		name    string
		change  func(*workspaceDeps)
		code    int
		message string
	}{
		{"tasks", func(d *workspaceDeps) { d.tasks = taskcontract.Application{} }, 2, "configure Serverless service"},
		{"personal memory", func(d *workspaceDeps) { d.personalMemory = nil }, 2, "configure local conversation request preparer"},
		{"repository", func(d *workspaceDeps) { d.repository = nil }, 2, "configure local conversation repository"},
		{"flow design", func(d *workspaceDeps) { d.flowDesign = &workspaceFlowDesignFixture{err: context.Canceled} }, 2, "bind governed Flow Design action mode resolver"},
		{"contexts", func(d *workspaceDeps) { d.contexts = nil }, 2, "open Workspace Agent application"},
		{"runtime", func(d *workspaceDeps) { d.runtime = nil }, 2, "configure transient side chat"},
	}
	for _, tc := range cases {
		deps := fixture.deps
		tc.change(&deps)
		_, err := buildWorkspace(deps)
		requireStartupFailure(t, err, tc.code, tc.message)
	}
}

func TestBuildRolesReportsEachConstructionStage(t *testing.T) {
	t.Setenv("FUSION_PUBLIC_BASE_URL", "")
	fixture := newWorkspaceModuleFixture(t)
	workspace, err := buildWorkspace(fixture.deps)
	if err != nil {
		t.Fatal(err)
	}
	var automatic *roleAutoRuntime
	late := roleLateBindings{automatic: &automatic}

	relative := fixture.roleDeps(t, newLifecycle(), workspace, late)
	relative.memory = nil
	_, err = buildRoles(relative)
	requireStartupFailure(t, err, 1, "configure role memory")

	closed, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	closed.Close()
	migration := fixture.roleDeps(t, newLifecycle(), workspace, late)
	migration.pool = closed
	_, err = buildRoles(migration)
	requireStartupFailure(t, err, 2, "configure role execution bindings")
}

func TestBindWorkspaceSessionsReportsEachBindingStage(t *testing.T) {
	_, err := bindWorkspaceSessions(roleDeps{})
	requireStartupFailure(t, err, 2, "bind Workspace Agent repository clone credentials")

	fixture := newWorkspaceModuleFixture(t)
	workspace, err := buildWorkspace(fixture.deps)
	if err != nil {
		t.Fatal(err)
	}
	_, err = bindWorkspaceSessions(roleDeps{workspace: workspace, repository: fixture.repository})
	requireStartupFailure(t, err, 2, "bind Workspace Agent clone profile reader")

	_, err = bindWorkspaceSessions(roleDeps{workspace: workspace, repository: fixture.repository, identities: identity.NewService(identitytest.NewMemoryRepository())})
	requireStartupFailure(t, err, 2, "bind Workspace Agent Design Session authorizer")
}

func TestBindWorkspaceSessionsCloneProfileDependency(t *testing.T) {
	t.Parallel()
	// 先验证身份服务缺失；补上后应继续到原有的 Design Session 阶段。
	workspace := workspaceModule{application: &workspaceagent.Application{}, conversations: workspaceConversations{local: &workspaceagent.LocalConversationRepository{}}}
	_, err := bindWorkspaceSessions(roleDeps{workspace: workspace})
	requireStartupFailure(t, err, 2, "bind Workspace Agent clone profile reader")
	_, err = bindWorkspaceSessions(roleDeps{workspace: workspace, identities: identity.NewService(identitytest.NewMemoryRepository())})
	requireStartupFailure(t, err, 2, "bind Workspace Agent Design Session authorizer")
}
