package application

import (
	"context"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/chatbridge"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	appassistant "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/assistant"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/edition"
	appdiag "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/sandboxdiagnostics"
	appskybot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/skybot"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
)

// roleLate 持有先声明、后赋值的角色运行时。前面创建的闭包通过这个指针读取，
// 读取时拿到最终值，与原来闭包捕获 Run 局部变量的语义相同。
type roleLate struct {
	automatic *roleAutoRuntime
}

func (l *roleLate) bindings() roleLateBindings {
	return roleLateBindings{automatic: &l.automatic}
}

func (l *roleLate) currentAutomatic() *roleAutoRuntime { return l.automatic }

// collabLayer 是第三层装配的结果：任务应用、工作区、角色、Lark 和 Workspace Agent Worker。
type collabLayer struct {
	tasks     workspaceTasks
	workspace workspaceModule
	late      *roleLate
	roles     roleModule
	lark      larkModule
	sessions  workerModule
}

// assembleCollaboration 按原来的顺序装配协作层。这一层只在 Serve 中运行，所以迁移总是执行。
// assemble_smoke_test.go 用假 Agent Sandbox 工厂和真实任务管理器运行这个函数。
func assembleCollaboration(life *lifecycle, f foundation, s services, x *execution) (collabLayer, error) {
	c := collabLayer{late: &roleLate{}}
	var err error
	if f.skybotPersonal != nil && x.remoteManager != nil {
		if err = x.remoteManager.SetPersonalTaskExecutor(f.skybotPersonal); err != nil {
			return c, err
		}
	}
	if s.marketplace.SkybotCapabilities != nil && x.developmentEnvironmentService != nil {
		if err = s.marketplace.SkybotCapabilities.SetSandbox(x.developmentEnvironmentService); err != nil {
			return c, err
		}
	}
	if c.tasks, err = startWorkspaceTasks(life, s.knowledge.base, x.remoteManager, f.stores.postgresPool, f.identity.service, f.stores.userStateService, false); err != nil {
		return c, err
	}
	if c.workspace, err = buildWorkspace(newWorkspaceDeps(f, s, x, c)); err != nil {
		return c, err
	}
	if f.skybotPersonal != nil {
		ctx, cancel := context.WithCancel(life.Context())
		if err = c.workspace.conversations.local.SetPersonalChat(ctx, f.skybotPersonal); err != nil {
			cancel()
			return c, err
		}
		life.OnStop(cancel)
	}
	if x.diagnostics != nil {
		c.workspace.sandboxDiagnostics = &appdiag.Service{Transport: x.diagnostics, Development: x.developmentEnvironmentService, Tasks: x.remoteManager, Chat: c.workspace.application, Models: s.memory.models, Principals: f.identity.service}
		if err = configureDiagnosticCollection(f, s, c.workspace.sandboxDiagnostics); err != nil {
			return c, err
		}
		c.workspace.application.SandboxDiagnostics = c.workspace.sandboxDiagnostics
	}
	if c.roles, err = buildRoles(newRoleDeps(life, f, s, x, c)); err != nil {
		return c, err
	}
	if c.roles.sessions.bridge != nil {
		if err = c.workspace.application.SetDiagnosticQueryBridge(c.roles.sessions.bridge); err != nil {
			return c, err
		}
	}
	if c.lark, err = buildLark(newLarkDependencies(f, s, x, c)); err != nil {
		return c, err
	}
	if c.workspace.scheduleStore != nil && c.lark.PlatformNotifications != nil {
		if err = appskybot.BindScheduleRunNotifier(c.workspace.scheduleStore, c.lark.PlatformNotifications.source, f.identity.service, f.stores.webhookConfig.ConsolePublicBaseURL); err != nil {
			return c, err
		}
	}
	if c.workspace.proposals != nil {
		publisher := &consoleAssetOperations{bridge: c.lark.Operations, proposals: c.workspace.proposals, assets: f.stores.marketplaceAssetService}
		if err = c.workspace.proposals.SetAssetPublishExecutor(publisher); err != nil {
			return c, err
		}
	}
	c.sessions, err = buildWorker(newWorkerDependencies(f, s, x, c))
	return c, err
}

func newWorkspaceDeps(f foundation, s services, x *execution, c collabLayer) workspaceDeps {
	return workspaceDeps{
		tasks: c.tasks.application, pool: f.stores.postgresPool, serverless: f.stores.serverlessRepository, flows: s.planning.FlowRegistry, stages: s.planning.StageRegistry,
		git: f.stores.gitRegistry, localConnector: f.localConnector, development: x.developmentEnvironmentService, identities: f.identity.service, models: s.memory.models, gatewayRegistry: f.stores.gatewayRegistry,
		personalMemory: s.memory.personal, repository: f.stores.workspaceAgentRepository, knowledgeBase: s.knowledge.base,
		marketplace: f.stores.marketplaceAssetService, capabilities: s.marketplace.CapabilityRegistry, skillDrafts: s.marketplace.SkillWorkspace,
		environments: s.marketplace.EnvironmentConfig, skybotCapabilities: s.marketplace.SkybotCapabilities, observability: f.stores.observabilityRunService, flowDesign: s.planning.FlowDesignRuntime,
		contexts: s.memory.contexts, runtime: s.agentRuntime,
		conversationStore: f.stores.conversationStore, managedE2B: x.managedE2B, modelProxy: x.modelProxy, gitProxy: x.gitProxy,
	}
}

func newRoleDeps(life *lifecycle, f foundation, s services, x *execution, c collabLayer) roleDeps {
	return roleDeps{
		life: life, pool: f.stores.postgresPool, upgrade: false, memory: f.stores.projectMemoryRuntime, workspace: c.workspace,
		late:           c.late.bindings(),
		roleRepository: f.stores.roleAgentRepository, identities: f.identity.service, users: f.stores.identityRepository, marketplace: f.stores.marketplaceAssetService,
		groups: s.knowledge.groupChat, development: x.developmentEnvironmentService, models: s.memory.models, capabilities: s.marketplace.CapabilityRegistry,
		environments: s.marketplace.EnvironmentConfig, keyProvider: f.keyProvider, organizationIM: s.connectors.enterprise,
		observability: f.stores.observabilityRunService, git: f.stores.gitRegistry, distiller: s.memory.storeEngine,
		personalMemory: s.memory.personal, flowDesign: s.planning.FlowDesignRuntime, repository: f.stores.workspaceAgentRepository,
		provisioner: x.capabilityProvisioner, remoteManager: x.remoteManager, customConnectors: s.connectors.custom,
		secretLeases: x.managedRoleSecretLeases, mcpPolicy: f.opts.MCPPolicy, gitProxyAddress: f.opts.GitProxyAddress,
	}
}

func newLarkDependencies(f foundation, s services, x *execution, c collabLayer) larkDependencies {
	return larkDependencies{
		Pool: f.stores.postgresPool, ConsoleBase: f.stores.webhookConfig.ConsolePublicBaseURL, Upgrade: false, Connectors: s.connectors.enterprise, Identity: f.identity.service,
		Runtime: s.agentRuntime, Models: s.memory.models, Interactions: c.tasks.interactions.lark, WorkspaceAgent: c.workspace.application,
		RoleAgents: c.roles.agents.service, Capabilities: s.marketplace.CapabilityRegistry, Tasks: c.tasks.application,
		Development: x.developmentEnvironmentService, Knowledge: s.knowledge.base, Git: f.stores.gitRegistry, Gateways: f.stores.gatewayRegistry,
		ModelPolicies: f.stores.modelPolicyService, Flows: s.planning.FlowRegistry, GroupChats: s.knowledge.groupChat, Governance: c.roles.governance,
		RuntimeSettings: c.workspace.runtimeSettings, MCPPolicy: f.opts.MCPPolicy,
	}
}

func newWorkerDependencies(f foundation, s services, x *execution, c collabLayer) workerDependencies {
	return workerDependencies{
		Worker:    newWorkspaceAgentWorkerConfig(f, s, c),
		NewWorker: workspaceagent.NewWorker, LocalConversations: c.workspace.conversations.client,
		Identity: f.identity.service, SandboxRuntime: x.remoteManager, SandboxGatewayURL: f.opts.SandboxGatewayURL,
	}
}

func newWorkspaceAgentWorkerConfig(f foundation, s services, c collabLayer) workspaceagent.WorkerConfig {
	return workspaceagent.WorkerConfig{
		AgentSessions: c.workspace.conversations.service, RequireAgentSessions: true, ActionModes: c.workspace.actionModes,
		SessionCapabilities: c.roles.sessions.bridge, RequireSessionCapabilities: true,
		SelectedMCP:           c.workspace.application,
		InstalledCapabilities: appskybot.NewCapabilitiesBridge(s.marketplace.SkybotCapabilities),
		GroupMemories:         edition.AdaptGroupMemoryService(s.knowledge.groupChat),
		LocalConnector:        f.localConnector,
		MCPPolicy:             f.opts.MCPPolicy,
		NativeInteractions:    true,
		Repository:            c.workspace.conversations.chat, Runtime: s.agentRuntime, Principals: f.identity.service,
		PersonalMemory: s.memory.personal, Models: s.memory.models,
		QueryTools: c.workspace.queryTools, ToolAuthorizer: c.workspace.queryAuthorizer, Proposals: c.workspace.proposals,
		PlatformAssistant:         c.workspace.application,
		SandboxDiagnostics:        appdiag.Delegator(c.workspace.sandboxDiagnostics),
		AssistantOperations:       newNativePlatformOperationTools(&consoleAssetOperations{bridge: c.lark.Operations, proposals: c.workspace.proposals, assets: f.stores.marketplaceAssetService}, f.identity.service, c.lark.Operations, s.marketplace.SkybotCapabilities),
		DesignTools:               s.planning.FlowDesignRuntime,
		CollaborationTools:        c.roles.tools,
		WorkflowTools:             c.workspace.chatWorkflowTools,
		ProjectTools:              c.workspace.application,
		Schedules:                 c.workspace.scheduleStore,
		SchedulePoller:            c.workspace.schedulePoller,
		ThreadPublisher:           chatbridge.ThreadMergeRequestPublisher{Registry: f.stores.gitRegistry},
		KnowledgeTools:            &workspaceagent.KnowledgeTools{Service: s.knowledge.base, Policy: appassistant.NewBuiltinAgentToolPolicy(f.stores.marketplaceAssetService)},
		AuthorizationWaits:        c.workspace.authWaits,
		ObservabilityRuns:         f.stores.observabilityRunService,
		Telemetry:                 f.cfg.otelRuntime.Recorder,
		CaptureObservationContent: f.cfg.captureObservationContent,
		WorkerID:                  "workspace-agent-" + c.lark.Hostname, LeaseTTL: 3 * time.Minute, PollInterval: 500 * time.Millisecond,
		RuntimeBudget:        agentruntime.RuntimeBudget{Timeout: workspaceagent.DefaultAssistantTurnTimeout, MaxModelCalls: 16, MaxToolCalls: 32},
		RuntimeSettings:      c.workspace.runtimeSettings,
		ConsolePublicBaseURL: f.stores.webhookConfig.ConsolePublicBaseURL,
	}
}
