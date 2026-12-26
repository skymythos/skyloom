package application

import (
	"context"
	"encoding/json"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/chatbridge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/integrations"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/sessionmodel"
	appassistant "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/assistant"
	appknowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/knowledgesync"
	appskybot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/skybot"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/jackc/pgx/v5/pgxpool"
)

// workspaceConversations 是本地会话链路：会话工作区、本地会话客户端、请求准备器、本地会话仓储和 Turn 服务。
type workspaceConversations struct {
	sessionModels sessionmodel.Proxy
	service       *conversationworkspace.Service
	client        *conversationworkspace.AgentConversationClient
	preparer      *workspaceagent.LocalRequestPreparer
	local         *workspaceagent.LocalConversationRepository
	chat          workspaceagent.Repository
	turns         *workspaceagent.Service
}

func newWorkspaceConversations(deps workspaceDeps, runtimeSettings *workspaceagent.RuntimeSettingsService) (workspaceConversations, error) {
	sessionModels := newAgentSessionModels(deps.modelProxy)
	service, err := conversationworkspace.New(conversationworkspace.Config{AgentSessionModels: sessionModels, AgentGitCredentials: integrations.AgentGitCredentials(deps.git), GitProxy: deps.gitProxy, ResolveRuntime: conversationRuntimeResolver{development: developmentEndpointsOf(deps.development)}.resolve})
	if err != nil {
		return workspaceConversations{}, failStartup(2, "configure Conversation Workspace service", err)
	}
	client := service.AgentConversations(deps.identities.ResolveActivePrincipal)
	// 本地请求准备只读控制面的用户/Workspace 策略；会话历史由 Runner 读取，避免仓储与 Worker 循环依赖。
	policies, err := workspaceagent.NewActionModeService(deps.repository)
	if err != nil {
		return workspaceConversations{}, failStartup(2, "configure local conversation policy reader", err)
	}
	preparer, err := workspaceagent.NewLocalRequestPreparer(workspaceagent.LocalRequestPreparerConfig{
		Principals: deps.identities, Models: deps.models.Personal(), SmartApprovalModels: runtimeSettings, PersonalMemory: deps.personalMemory,
		ActionModes: policies, Transport: client, PGAuthority: deps.conversationStore,
	})
	if err != nil {
		return workspaceConversations{}, failStartup(2, "configure local conversation request preparer", err)
	}
	var pgPool *pgxpool.Pool
	if deps.conversationStore != nil {
		pgPool = deps.conversationStore.Pool()
	}
	local, err := workspaceagent.NewLocalConversationRepository(workspaceagent.LocalConversationRepositoryConfig{
		Repository: deps.repository, Transport: client, Prepare: preparer.Prepare,
		PGAuthority: deps.conversationStore, PGPool: pgPool,
		CloudExecutor: newManagedCloudChatExecutor(deps.managedE2B, deps.identities, deps.environments, runtimeSettings),
	})
	if err != nil {
		return workspaceConversations{}, failStartup(2, "configure local conversation repository", err)
	}
	deps.repository.AssistantOnly = true
	var chatRepository workspaceagent.Repository = local
	turns, err := workspaceagent.New(chatRepository)
	if err != nil {
		return workspaceConversations{}, failStartup(1, "open Workspace Agent turn service", err)
	}
	return workspaceConversations{sessionModels: sessionModels, service: service, client: client, preparer: preparer, local: local, chat: chatRepository, turns: turns}, nil
}

// conversationRuntimeResolver 为会话工作区解析当前用户的开发环境 Runtime。
type conversationRuntimeResolver struct{ development developmentEndpoints }

// endpoint 在上下文固定了云端目标时只解析该目标；目标不属于当前用户时返回 ErrUnavailable。
func (r conversationRuntimeResolver) endpoint(ctx context.Context, principal identity.Principal) (string, uint64, error) {
	pinned, ok := executionenvironment.RuntimeConstraintFromContext(ctx)
	if !ok {
		return r.development.ConversationWorkspaceEndpoint(ctx, principal)
	}
	if pinned.OwnerID != principal.SubjectID || pinned.Kind != collaboration.ExecutionTargetCloud || pinned.MachineID != "" {
		return "", 0, conversationworkspace.ErrUnavailable
	}
	return r.development.ConversationWorkspaceEndpointForTarget(ctx, principal, pinned.EnvironmentID, pinned.Generation)
}

// queryConversationIDs 执行一条只返回会话 ID 的查询，返回非空 ID 的集合。
func queryConversationIDs(ctx context.Context, pool *pgxpool.Pool, query string, args ...any) (map[string]struct{}, error) {
	rows, queryErr := pool.Query(ctx, query, args...)
	if queryErr != nil {
		return nil, queryErr
	}
	defer rows.Close()
	found := map[string]struct{}{}
	for rows.Next() {
		var id string
		if scanErr := rows.Scan(&id); scanErr != nil {
			return nil, scanErr
		}
		if id != "" {
			found[id] = struct{}{}
		}
	}
	return found, rows.Err()
}

func addWorkspaceQueryTools(module *workspaceModule, deps workspaceDeps) error {
	developmentTool, err := workspaceagent.NewDevelopmentEnvironmentsListQueryTool(deps.development)
	if err != nil {
		return failStartup(2, "configure Development Environment Agent Bot Query Tool", err)
	}
	pageQuery := &appassistant.PageResourceQuery{
		ToolPolicy: appassistant.NewBuiltinAgentToolPolicy(deps.marketplace), Tasks: deps.tasks.Tasks,
		Knowledge: deps.knowledgeBase, Flows: deps.flows, WorkNodes: deps.stages,
		Marketplace: deps.marketplace, Capabilities: deps.capabilities, SkillDrafts: deps.skillDrafts,
		Environments: deps.environments, Observability: deps.observability, Conversations: module.conversations.turns,
	}
	module.assistantPageQuery = pageQuery
	registrations := workspaceQueryToolRegistrations(deps, developmentTool)
	if deps.capabilities != nil && deps.marketplace != nil {
		catalog := newEmployeeCapabilityCatalog(deps.capabilities, deps.marketplace)
		searchTool, searchErr := workspaceagent.NewEmployeeCapabilitySearchTool(catalog)
		if searchErr != nil {
			return failStartup(2, "configure Employee capability search Query Tool", searchErr)
		}
		getTool, getErr := workspaceagent.NewEmployeeCapabilityGetTool(catalog)
		if getErr != nil {
			return failStartup(2, "configure Employee capability get Query Tool", getErr)
		}
		registrations = append(registrations, searchTool, getTool)
	}
	module.queryTools, module.queryAuthorizer, err = appassistant.NewQueryTools(pageQuery, module.conversations.turns, registrations...)
	if err != nil {
		return failStartup(2, "configure Workspace Agent Query Tool registry", err)
	}
	return nil
}

func workspaceQueryToolRegistrations(deps workspaceDeps, developmentTool workspaceagent.QueryToolRegistration) []workspaceagent.QueryToolRegistration {
	return []workspaceagent.QueryToolRegistration{
		{Definition: workspaceagent.QueryToolDefinition{Name: "workspace_tasks", Version: "v1", Description: "List the authorized Conversation Workspace tasks and their current platform status.", InputSchema: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object","required":["tasks","count"],"properties":{"tasks":{"type":"array"},"count":{"type":"integer"}},"additionalProperties":false}`), Timeout: 5 * time.Second, MaxOutputBytes: 64 << 10}, Executor: workspaceagent.QueryToolExecutorFunc(workspaceTaskOverview{tasks: deps.tasks.Tasks}.execute)},
		appknowledge.RecallRegistration(deps.knowledgeBase),
		developmentTool,
	}
}

// workspaceTaskOverview 是 workspace_tasks Query Tool：列出当前用户可访问 Workspace 中的任务。
type workspaceTaskOverview struct{ tasks taskcontract.TaskService }

type workspaceTaskSummary struct {
	ID     string                  `json:"id"`
	Title  string                  `json:"title"`
	Status taskcontract.TaskStatus `json:"status"`
	FlowID string                  `json:"flowId"`
}

func (o workspaceTaskOverview) execute(ctx context.Context, call workspaceagent.QueryToolCall) (json.RawMessage, error) {
	principal, ok := identity.PrincipalFromContext(ctx)
	if !ok || !principal.CanAccessWorkspace(call.WorkspaceID) {
		return nil, workspaceagent.ErrQueryToolAuthorization
	}
	values, err := integrations.ListWorkspaceTasks(ctx, o.tasks, call.WorkspaceID)
	if err != nil {
		return nil, err
	}
	result := make([]workspaceTaskSummary, 0, len(values))
	for _, value := range values {
		result = append(result, workspaceTaskSummary{ID: value.TaskID, Title: value.Title, Status: value.Status, FlowID: value.FlowID})
	}
	return json.Marshal(map[string]any{"tasks": result, "count": len(result)})
}

func addWorkspaceActions(module *workspaceModule, deps workspaceDeps) error {
	var proposalRepository workspaceagent.ProposalRepository = module.conversations.local
	var actionModeRepository workspaceagent.ActionModeRepository = module.conversations.local
	proposals, actionModes, err := newWorkspaceActionServices(proposalRepository, actionModeRepository, deps.flowDesign, deps.development, deps.marketplace)
	if err != nil {
		return err
	}
	module.resourceReceipt = &workspaceagent.ResourceReceiptVerifier{}
	module.scheduleReceipt = &workspaceagent.SkybotScheduleReceiptVerifier{}
	if deps.marketplace != nil {
		module.resourceReceipt.Assets = deps.marketplace
	}
	if deps.skillDrafts != nil {
		module.resourceReceipt.Skills = deps.skillDrafts
	}
	if deps.flows != nil {
		module.resourceReceipt.Flows = deps.flows
	}
	if deps.stages != nil {
		module.resourceReceipt.WorkNodes = deps.stages
	}
	developmentVerifier, err := workspaceagent.NewDevelopmentEnvironmentReceiptVerifier(deps.development)
	if err != nil {
		return err
	}
	employeeVerifier, err := workspaceagent.NewEmployeeReceiptVerifier(deps.marketplace)
	if err != nil {
		return err
	}
	if err = proposals.SetActionReceiptVerifier(workspaceagent.ActionReceiptVerifiersByKind{workspaceagent.ActionDevelopmentEnvironmentCreate: developmentVerifier, workspaceagent.ActionEmployeeCreate: employeeVerifier, workspaceagent.ActionResourceCreate: module.resourceReceipt, workspaceagent.ActionSkybotScheduleUpsert: module.scheduleReceipt}); err != nil {
		return err
	}
	module.proposals, module.actionModes = proposals, actionModes
	if deps.capabilities != nil && deps.marketplace != nil {
		selection := employeeCapabilitySelection{capabilities: managedRoleCapabilities{registry: deps.capabilities, assets: deps.marketplace}}
		if err = proposals.SetEmployeeCapabilityValidator(selection); err != nil {
			return failStartup(2, "bind Employee capability validator", err)
		}
	}
	module.chatWorkflowTools, err = newChatWorkflowTools(deps, proposals, actionModes, module.conversations.local)
	return err
}

func newWorkspaceActionServices(proposalRepository workspaceagent.ProposalRepository, actionModeRepository workspaceagent.ActionModeRepository, flowDesign workspaceFlowDesign, development workspaceagent.DevelopmentEnvironmentQueryService, employees workspaceagent.EmployeeDefinitionReader) (*workspaceagent.ProposalService, *workspaceagent.ActionModeService, error) {
	proposals, err := workspaceagent.NewProposalService(proposalRepository)
	if err != nil {
		return nil, nil, failStartup(2, "open Workspace Agent proposal service", err)
	}
	actionModes, err := workspaceagent.NewActionModeService(actionModeRepository)
	if err != nil {
		return nil, nil, failStartup(2, "open Workspace Agent action mode service", err)
	}
	if err = flowDesign.SetActionModeResolver(actionModes); err != nil {
		return nil, nil, failStartup(2, "bind governed Flow Design action mode resolver", err)
	}
	developmentVerifier, err := workspaceagent.NewDevelopmentEnvironmentReceiptVerifier(development)
	if err != nil {
		return nil, nil, failStartup(2, "configure Workspace Agent Action Form receipt verifier", err)
	}
	employeeVerifier, err := workspaceagent.NewEmployeeReceiptVerifier(employees)
	if err != nil {
		return nil, nil, failStartup(2, "configure Workspace Agent employee Action Form receipt verifier", err)
	}
	verifier := workspaceagent.ActionReceiptVerifiersByKind{workspaceagent.ActionDevelopmentEnvironmentCreate: developmentVerifier, workspaceagent.ActionEmployeeCreate: employeeVerifier}
	if err = proposals.SetActionReceiptVerifier(verifier); err != nil {
		return nil, nil, failStartup(2, "bind Workspace Agent Action Form receipt verifier", err)
	}
	return proposals, actionModes, nil
}

func newChatWorkflowTools(deps workspaceDeps, proposals *workspaceagent.ProposalService, actionModes *workspaceagent.ActionModeService, local *workspaceagent.LocalConversationRepository) (*workspaceagent.WorkflowProposalTools, error) {
	// Chat 与 Workflow 共用任务创建入口。执行器绑定可信身份和幂等键，
	// Task 应用层统一校验组织与模型策略，不能由 MCP 参数覆盖。
	chatTaskExecutor, err := workspaceagent.NewTaskActionExecutor(workspaceagent.TaskActionExecutorConfig{
		Tasks: deps.tasks.Tasks,
	})
	if err != nil {
		return nil, failStartup(2, "configure Chat Workflow task executor", err)
	}
	if err = proposals.SetActionExecutor(chatTaskExecutor); err != nil {
		return nil, failStartup(2, "bind Chat Workflow task executor", err)
	}
	tools, err := workspaceagent.NewWorkflowProposalTools(workspaceagent.WorkflowProposalToolsConfig{
		Proposals: proposals, ActionModes: actionModes, Tasks: deps.tasks.Tasks,
		TaskControl: deps.tasks.TaskControl, TaskDeleter: deps.tasks.Tasks, Principals: deps.identities,
		DefaultModel: deps.models.Personal().Lock,
	})
	if err != nil {
		return nil, failStartup(2, "configure Chat Workflow tools", err)
	}
	return tools, nil
}

func addWorkspaceApplication(module *workspaceModule, deps workspaceDeps) error {
	conversations := module.conversations
	application, err := workspaceagent.NewApplication(conversations.turns, deps.contexts, deps.models, module.proposals)
	if err != nil {
		return failStartup(2, "open Workspace Agent application", err)
	}
	if err = application.SetExecutionPreferenceRepository(deps.repository); err != nil {
		return failStartup(2, "bind Workspace Agent execution preference repository", err)
	}
	module.application = application
	module.assistantPageQuery.Threads = application
	if err = application.SetLocalConnector(deps.localConnector); err != nil {
		return err
	}
	if err = appskybot.RegisterRemoteConnectorBridge(deps.localConnector, application, deps.identities.ResolveActivePrincipal); err != nil {
		return err
	}
	application.ResolveProjectDispatchMachine = projectDispatchMachineResolver(deps.pool)
	if err = application.SetProjectDispatch(deps.repository, deps.identities); err != nil {
		return err
	}
	err = runStartupSteps(
		startupStep{failStartup(2, "configure personal Sandbox subscription status", nil), func() error {
			return application.SetSandboxSubscriptionStatus(func(ctx context.Context, p identity.Principal, workspaceID, provider string) agentbotv1.SubscriptionStatus {
				return appskybot.SubscriptionStatus(ctx, developmentEndpointsOf(deps.development), p, workspaceID, provider, "status")
			})
		}},
		startupStep{failStartup(2, "configure local conversation permission responder", nil), func() error {
			return application.SetLocalPermissionResponder(conversations.local)
		}},
		startupStep{failStartup(2, "configure transient side chat", nil), func() error {
			return application.SetSidecar(workspaceagent.SidecarConfig{
				Runtime: deps.runtime, QueryTools: module.queryTools, ToolAuthorizer: module.queryAuthorizer,
				DelegationPrincipals: deps.identities,
				RuntimeBudget:        agentruntime.RuntimeBudget{Timeout: workspaceagent.DefaultAssistantTurnTimeout, MaxModelCalls: 16, MaxToolCalls: 32},
				RuntimeSettings:      module.runtimeSettings,
			})
		}},
		startupStep{failStartup(2, "configure composer predictions", nil), func() error {
			return chatbridge.ConfigureComposerPredictions(application)
		}},
	)
	if err != nil {
		return err
	}

	return runStartupSteps(
		startupStep{failStartup(1, "configure instruction snapshots", nil), func() error {
			return application.SetInstructionResolver(chatInstructionResolver{personal: deps.identities, skills: deps.capabilities})
		}},
		startupStep{failStartup(1, "configure Chat Skill references", nil), func() error {
			resolver := chatbridge.ChatSkillResolver{Registry: deps.capabilities}
			if deps.marketplace != nil {
				resolver.Marketplace = deps.marketplace
			}
			if err := application.SetSkillReferenceResolver(resolver); err != nil {
				return err
			}
			var assetReader mcpAssetPolicyReader
			if deps.marketplace != nil {
				assetReader = deps.marketplace
			}
			if err := application.SetMCPResolver(chatMCPResolver{configurations: deps.environments, assets: assetReader}); err != nil {
				return err
			}
			if bridge := appskybot.NewCapabilitiesBridge(deps.skybotCapabilities); bridge != nil {
				if err := application.SetInstalledCapabilitiesResolver(bridge); err != nil {
					return err
				}
			}
			if err := application.SetMemberMCPUsageAuthorizer(chatbridge.ChatMemberMCPUsageAuthorizer{Assets: deps.marketplace, Registry: deps.capabilities}); err != nil {
				return err
			}
			if tasks, ok := deps.tasks.Tasks.(interface {
				SetSessionComposerResolver(taskcontract.SessionComposerResolver) error
			}); ok {
				if err := tasks.SetSessionComposerResolver(application); err != nil {
					return err
				}
			}
			return bindSandboxWakeRuntime(module, deps, application)
		}},
	)
}

func bindSandboxWakeRuntime(module *workspaceModule, deps workspaceDeps, app *workspaceagent.Application) error {
	if deps.pool != nil && deps.identities != nil {
		authWaitStore, err := workspaceagent.NewPostgresAuthorizationWaitStore(deps.pool)
		if err != nil {
			return err
		}
		if err = app.SetAuthorizationWaitStore(authWaitStore, deps.identities); err != nil {
			return err
		}
		module.authWaits = authWaitStore
	}
	if deps.pool == nil {
		return nil
	}
	var coord workspaceagent.SandboxEnvironmentCoordinator
	var worker *workspaceagent.SandboxWakeWorker
	if deps.development != nil {
		store, err := workspaceagent.NewSandboxWakeStore(deps.pool)
		if err != nil {
			return err
		}
		coord = chatbridge.DevelopmentWakeCoordinator{Service: deps.development}
		worker, err = workspaceagent.NewSandboxWakeWorker(app, store, deps.identities, coord)
		if err != nil {
			return err
		}
		if err = app.SetSandboxWake(coord, store, worker.Trigger); err != nil {
			return err
		}
		module.wakeWorker = worker
	}
	return bindSkybotSchedules(module, deps, app, coord, worker)
}

func bindSkybotSchedules(
	module *workspaceModule,
	deps workspaceDeps,
	app *workspaceagent.Application,
	coord workspaceagent.SandboxEnvironmentCoordinator,
	worker *workspaceagent.SandboxWakeWorker,
) error {
	schedStore, err := workspaceagent.NewPostgresScheduleStore(deps.pool)
	if err != nil {
		return err
	}
	poller, err := workspaceagent.NewSkybotSchedulePoller(schedStore, app, deps.identities)
	if err != nil {
		return err
	}
	if err = poller.SetActionModeReader(module.conversations.local); err != nil {
		return err
	}
	if coord != nil {
		if err = poller.SetSandboxCoordinator(coord); err != nil {
			return err
		}
	}
	if worker != nil {
		if err = worker.SetScheduleStore(schedStore); err != nil {
			return err
		}
	}
	reconciler, err := workspaceagent.NewSkybotScheduleRunReconciler(schedStore, deps.identities, coord, app)
	if err != nil {
		return err
	}
	if err = reconciler.SetDispatchRecovery(poller); err != nil {
		return err
	}
	module.scheduleStore = schedStore
	if module.scheduleReceipt != nil {
		module.scheduleReceipt.Schedules = schedStore
	}
	module.schedulePoller, module.scheduleReconciler = poller, reconciler
	return nil
}
