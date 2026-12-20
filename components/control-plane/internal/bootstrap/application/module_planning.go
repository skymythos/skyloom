package application

import (
	"context"
	appenv "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/envbinding"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/integrations"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	flowdesign "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/authoring"
	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	workflowschema "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/schema/workflow"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat/assettools"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	planningasset "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/assettools"
	flowcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/catalog"
	planningstore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/store"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	workflowmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/workflow"
	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
	"github.com/jackc/pgx/v5/pgxpool"
)

// planningDependencies 列出流程规划段用到的前面段落的对象。
type planningDependencies struct {
	statistics                *observabilityrun.Service
	postgresPool              *pgxpool.Pool
	capabilityRegistry        *capabilityregistry.Registry
	marketplaceAssets         *assetlibrary.Service
	workspaceAgentModels      *workspaceagent.PlatformModelResolver
	workspaceAgentRuntime     agentruntime.Runtime
	workflowMemory            workflowmemory.Bridge
	otel                      *observability.OTelRuntime
	captureObservationContent bool
	plannerCandidateTools     bool
}

// planningServices 是流程规划段为后续段落提供的服务和回调。
type planningServices struct {
	EmployeeWorkNodes     *employeeWorkNodeResolver
	StageRegistry         *stageregistry.PostgresRepository
	FlowRegistry          *flowregistry.PostgresRepository
	PlanningRepository    *planningstore.PostgresRepository
	GeneratedPromotion    *flowdesign.PostgresPromotion
	FlowDesign            *flowdesign.Service
	FlowDesignRuntime     *assettools.RuntimeAdapter
	ValidateFlowInputs    func(context.Context, remotetask.CreateRequest) error
	PlanFlow              func(context.Context, remotetask.CreateRequest, string) (flowplanner.Snapshot, error)
	ResolvePersonalMemory func(context.Context, remotetask.CreateRequest, string) (remotetask.PersonalMemorySnapshot, error)
	ResolveProjectMemory  func(context.Context, remotetask.CreateRequest, string) (remotetask.ProjectMemorySnapshot, error)
}

// buildPlanning 装配 WorkNode 与 Flow 注册表、Flow Design、Flow Planner 和任务创建时的规划回调。
// 升级一次性命令跳过迁移。
func buildPlanning(skipMigrations bool, deps planningDependencies) (planningServices, error) {
	var services planningServices
	var err error
	if services.StageRegistry, services.FlowRegistry, services.PlanningRepository, err = openWorkflowRegistries(deps.postgresPool, skipMigrations); err != nil {
		return planningServices{}, err
	}
	services.GeneratedPromotion = flowdesign.NewPostgresPromotion(deps.postgresPool, services.FlowRegistry, services.PlanningRepository)
	services.FlowDesign = flowdesign.New(services.FlowRegistry, services.StageRegistry)
	if services.FlowDesignRuntime, err = assettools.NewRuntimeAdapter(services.FlowDesign, services.FlowRegistry, services.StageRegistry); err != nil {
		return planningServices{}, failStartup(1, "configure governed Flow Design runtime", err)
	}
	plannerCatalog, err := flowcatalog.New(flowcatalog.Config{Flows: services.FlowRegistry, WorkNodes: services.StageRegistry})
	if err != nil {
		return planningServices{}, failStartup(1, "configure Flow and WorkNode catalog", err)
	}
	planner, planningStore, err := newFlowPlanner(deps, services.FlowRegistry, plannerCatalog, services.PlanningRepository)
	if err != nil {
		return planningServices{}, err
	}
	services.ValidateFlowInputs = flowInputValidator{flows: services.FlowRegistry}.validate
	services.EmployeeWorkNodes = &employeeWorkNodeResolver{models: deps.workspaceAgentModels}
	services.PlanFlow = taskFlowPlanner{
		employees: services.EmployeeWorkNodes,
		generated: services.PlanningRepository, planner: planner, store: planningStore,
		flows: services.FlowRegistry, catalog: plannerCatalog, capabilities: deps.capabilityRegistry, marketplace: deps.marketplaceAssets,
		artifacts: appenv.ArtifactAuthorizer{Agents: deps.marketplaceAssets, Capabilities: deps.capabilityRegistry},
	}.plan
	memory := taskMemoryResolver{bridge: deps.workflowMemory}
	services.ResolvePersonalMemory = memory.personal
	services.ResolveProjectMemory = memory.project
	return services, nil
}

// openWorkflowRegistries 打开 WorkNode 注册表、Flow 注册表和规划仓库，并在启动时迁移。
func openWorkflowRegistries(pool *pgxpool.Pool, skipMigrations bool) (*stageregistry.PostgresRepository, *flowregistry.PostgresRepository, *planningstore.PostgresRepository, error) {
	stageRegistry, err := stageregistry.NewPostgresRepository(pool)
	if err != nil {
		return nil, nil, nil, failStartup(1, "configure PostgreSQL WorkNode registry", err)
	}
	if err = migrateForStartup(skipMigrations, stageRegistry.Migrate); err != nil {
		return nil, nil, nil, failStartup(1, "migrate PostgreSQL WorkNode registry", err)
	}
	flowRegistry, err := flowregistry.NewPostgresRepository(pool)
	if err != nil {
		return nil, nil, nil, failStartup(1, "configure PostgreSQL Flow registry", err)
	}
	if err = migrateForStartup(skipMigrations, func(ctx context.Context) error { return workflowschema.Migrate(ctx, pool) }); err != nil {
		return nil, nil, nil, failStartup(1, "migrate PostgreSQL Flow registry", err)
	}
	planningRepository, err := planningstore.NewPostgresRepository(pool)
	if err != nil {
		return nil, nil, nil, failStartup(1, "create planning repository", err)
	}
	return stageRegistry, flowRegistry, planningRepository, nil
}

// newFlowPlanner 创建智能 Flow Planner。开启候选工具时，规划过程保存到规划仓库。
func newFlowPlanner(deps planningDependencies, flows planningasset.FlowRegistry, plannerCatalog planningasset.WorkflowCatalog, planningRepository *planningstore.PostgresRepository) (*flowplanner.Service, flowplanner.PlanningStore, error) {
	planningAssets, err := planningasset.New(planningasset.Config{Flows: flows, Workflow: plannerCatalog, Capabilities: deps.capabilityRegistry})
	if err != nil {
		return nil, nil, failStartup(1, "configure planning asset discovery", err)
	}
	planningToolSessions, err := planningasset.NewRuntimeSessionFactory(planningAssets)
	if err != nil {
		return nil, nil, failStartup(1, "configure planning tool sessions", err)
	}
	observer := planningCallObserver{captureContent: deps.captureObservationContent, otel: deps.otel, statistics: deps.statistics}
	plannerAgent, err := flowplanner.NewRuntimeAgent(flowplanner.RuntimeAgentConfig{UseCandidateTools: deps.plannerCandidateTools, Runtime: deps.workspaceAgentRuntime, Models: integrations.PersonalPlanningModels(deps.workspaceAgentModels), ToolSessions: planningToolSessions, CaptureObservationContent: deps.captureObservationContent, ObservePlanningCall: observer.observe})
	if err != nil {
		return nil, nil, failStartup(1, "configure intelligent Flow Planner Agent", err)
	}
	var planningStore flowplanner.PlanningStore
	if deps.plannerCandidateTools {
		planningStore = planningRepository
	}
	planner, err := flowplanner.New(flowplanner.Config{Agent: plannerAgent, PlanningStore: planningStore})
	if err != nil {
		return nil, nil, failStartup(1, "configure Flow Planner", err)
	}
	return planner, planningStore, nil
}
