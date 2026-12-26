package application

import (
	"context"
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	serverless "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/function"
	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	appassistant "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/assistant"
	appknowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/knowledgesync"
	appdiag "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/sandboxdiagnostics"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat/assettools"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/conversationpg"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/gitproxy"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/skybotcapabilities"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/userstate"
	"github.com/jackc/pgx/v5/pgxpool"
)

// workspaceTasks 是任务编排提供给工作区的服务。
type workspaceTasks struct {
	application  taskcontract.Application
	interactions *interactionBundle
}

// startWorkspaceTasks 启动知识质量 worker，取出任务应用，并装配统一交互。
func startWorkspaceTasks(life *lifecycle, knowledgeBase *knowledge.Service, manager *remotetask.Manager, pool *pgxpool.Pool, identities *identity.Service, inbox *userstate.Service, upgrade bool) (workspaceTasks, error) {
	stopKnowledgeQuality, err := appknowledge.ConfigureQualityContext(life.Context(), knowledgeBase, manager)
	if err != nil {
		return workspaceTasks{}, failStartup(2, "configure knowledge quality", err)
	}
	life.OnStop(stopKnowledgeQuality)
	application := manager.Application()
	life.OnStop(manager.Close)
	interactions, err := configureInteractions(pool, manager, identities, inbox, upgrade)
	if err != nil {
		return workspaceTasks{}, failStartup(2, "configure unified interactions", err)
	}
	return workspaceTasks{application: application, interactions: interactions}, nil
}

// workspaceFlowDesign 是 Flow Design 运行时在工作区装配中用到的两个端口。
type workspaceFlowDesign interface {
	SetActionModeResolver(assettools.ActionModeResolver) error
	workspaceagent.DesignSessionAuthorizer
}

// workspaceDeps 是 buildWorkspace 用到的前面段落的服务。
type workspaceDeps struct {
	tasks              taskcontract.Application
	pool               *pgxpool.Pool
	serverless         *serverless.PostgresRepository
	flows              *flowregistry.PostgresRepository
	stages             *stageregistry.PostgresRepository
	git                *gitconnector.Registry
	localConnector     workspaceagent.LocalConnectorBridge
	development        *developmentenvironment.Service
	identities         *identity.Service
	models             *workspaceagent.PlatformModelResolver
	gatewayRegistry    *llmgateway.Registry
	personalMemory     personalmemory.Service
	repository         *workspaceagent.PostgresRepository
	knowledgeBase      *knowledge.Service
	marketplace        *assetlibrary.Service
	capabilities       *capabilityregistry.Registry
	skillDrafts        *skillworkspace.Service
	environments       *environmentconfig.Service
	skybotCapabilities *skybotcapabilities.Service
	observability      *observabilityrun.Service
	flowDesign         workspaceFlowDesign
	contexts           *workspaceagent.ContextAssembler
	runtime            agentruntime.Runtime
	conversationStore  *conversationpg.PostgresStore
	managedE2B         *managedE2BRuntime
	modelProxy         *managed.ModelProxy
	gitProxy           *gitproxy.Proxy
}

// workspaceModule 是工作区装配出的、后面段落要用的服务。
type workspaceModule struct {
	resourceReceipt    *workspaceagent.ResourceReceiptVerifier
	scheduleReceipt    *workspaceagent.SkybotScheduleReceiptVerifier
	sandboxDiagnostics *appdiag.Service
	serverless         *serverless.Service
	conversations      workspaceConversations
	assistantPageQuery *appassistant.PageResourceQuery
	queryTools         *workspaceagent.QueryToolRegistry
	queryAuthorizer    *workspaceagent.WorkspaceQueryToolAuthorizer
	proposals          *workspaceagent.ProposalService
	actionModes        *workspaceagent.ActionModeService
	chatWorkflowTools  *workspaceagent.WorkflowProposalTools
	application        *workspaceagent.Application
	runtimeSettings    *workspaceagent.RuntimeSettingsService
	wakeWorker         *workspaceagent.SandboxWakeWorker
	authWaits          workspaceagent.AuthorizationWaitStore
	scheduleStore      workspaceagent.SkybotScheduleStore
	schedulePoller     *workspaceagent.SkybotSchedulePoller
	scheduleReconciler *workspaceagent.SkybotScheduleRunReconciler
}

// buildWorkspace 装配 Serverless、本地会话、Query Tool、Action 提案与工作区 Agent 应用。
func buildWorkspace(deps workspaceDeps) (workspaceModule, error) {
	serverlessService, err := serverless.New(deps.serverless, deps.tasks.Tasks, deps.flows)
	if err != nil {
		return workspaceModule{}, failStartup(2, "configure Serverless service", err)
	}
	runtimeSettings, err := workspaceagent.NewRuntimeSettingsService(deps.repository)
	if err != nil {
		return workspaceModule{}, failStartup(2, "configure Workspace Agent runtime settings", err)
	}
	if deps.gatewayRegistry != nil {
		if err = runtimeSettings.SetPlatformModels(deps.gatewayRegistry); err != nil {
			return workspaceModule{}, failStartup(2, "bind platform models for runtime settings", err)
		}
	}
	conversations, err := newWorkspaceConversations(deps, runtimeSettings)
	if err != nil {
		return workspaceModule{}, err
	}
	module := workspaceModule{serverless: serverlessService, conversations: conversations, runtimeSettings: runtimeSettings}
	if err = addWorkspaceQueryTools(&module, deps); err != nil {
		return workspaceModule{}, err
	}
	if err = addWorkspaceActions(&module, deps); err != nil {
		return workspaceModule{}, err
	}
	if err = addWorkspaceApplication(&module, deps); err != nil {
		return workspaceModule{}, err
	}
	policy := appassistant.NewBuiltinAgentToolPolicy(deps.marketplace)
	module.queryTools.UseToolPolicy(policy)
	module.application.UseToolPolicy(policy)
	return module, nil
}

// startupStep 是一次按顺序执行的端口绑定。failure 用 failStartup(code, message, nil) 写出失败时的退出码和日志消息。
type startupStep struct {
	failure error
	run     func() error
}

// runStartupSteps 按顺序执行绑定，在第一个失败处停止，并把失败原因放进该步骤的启动失败中。
func runStartupSteps(steps ...startupStep) error {
	for _, step := range steps {
		if err := step.run(); err != nil {
			return withStartupCause(step.failure, err)
		}
	}
	return nil
}

// withStartupCause 返回一个带有 cause 的启动失败副本。failure 不是启动失败时直接返回 cause。
func withStartupCause(failure, cause error) error {
	found, ok := errors.AsType[*startupFailure](failure)
	if !ok {
		return cause
	}
	copied := *found
	copied.err = cause
	return &copied
}

// developmentEndpoints 是开发环境服务在工作区装配中用到的读取端口。
type developmentEndpoints interface {
	ConversationWorkspaceEndpoint(context.Context, identity.Principal) (string, uint64, error)
	ConversationWorkspaceEndpointForTarget(context.Context, identity.Principal, string, uint64) (string, uint64, error)
	Get(context.Context, identity.Principal) (developmentenvironment.Environment, error)
}

// developmentEndpointsOf 在 service 为 nil 时返回 nil 接口，保留原来对 nil 指针的判断。
func developmentEndpointsOf(service *developmentenvironment.Service) developmentEndpoints {
	if service == nil {
		return nil
	}
	return service
}
