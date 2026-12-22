package application

import (
	"context"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/integrations"
)

// newRoleLoops 收集角色后台循环。接口字段只在具体指针非 nil 时赋值，与原来的写法相同。
func newRoleLoops(c collabLayer) roleLoops {
	loops := roleLoops{contributions: c.roles.agents.memory.contributions, chatWorker: c.sessions.Worker, cloneWorker: c.roles.cloneWorker}
	if c.late.automatic != nil {
		loops.automatic = c.late.automatic
	}
	return loops
}

// startCollaborationLoops 启动角色后台循环和学习后台循环。学习数据源绑定失败时返回启动失败。
func startCollaborationLoops(life *lifecycle, sv serving, cowork coworkLayer, f foundation, s services, x *execution, c collabLayer, e employees, g groupExecutions) error {
	identities, chat, development := f.identity.service, c.workspace.application, f.stores.developmentEnvironmentRepository
	life.Go("group-sandbox-lifecycle", func() { runGroupSandboxLifecycle(sv.ctx, g.sandboxes, s.knowledge.groupChat, c.lark.GroupPurges) })
	life.Go("project-thread-dispatch", func() { runProjectThreadDispatches(sv.ctx, chat) })
	life.Go("runner-project-dispatch-preparation", func() { integrations.RunRunnerDispatchPreparations(sv.ctx, chat) })
	life.Go("project-workbench", func() { integrations.RunProjectWorkbenches(sv.ctx, chat) })
	if c.workspace.wakeWorker != nil {
		life.Go("sandbox-wake-worker", func() { c.workspace.wakeWorker.Run(sv.ctx) })
	}
	if c.workspace.schedulePoller != nil {
		life.Go("skybot-schedule-poller", func() { c.workspace.schedulePoller.Run(sv.ctx) })
	}
	if c.workspace.scheduleReconciler != nil {
		life.Go("skybot-schedule-reconciler", func() { c.workspace.scheduleReconciler.Run(sv.ctx) })
	}
	roles := newRoleLoops(c)
	roles.cloneRecovery = func(ctx context.Context) {
		runRepositoryCloneRecovery(ctx, development, identities, c.workspace.conversations.local)
	}
	startRoleBackground(life, sv.ctx, roles)
	learning := conversationLearning{memorySince: f.stores.projectMemoryRuntime.epoch, runtimeDisabled: !s.memory.runtimeEnabled, hosted: f.stores.workspaceAgentRepository, local: c.workspace.conversations.local, chat: learningConversationHistory{chat}, principals: identities, memory: s.memory.personal, employees: e.service, employeeLearning: e.learning}
	if diagnostic := c.workspace.sandboxDiagnostics; diagnostic != nil {
		if methods, ok := diagnostic.Methods.(*diagnosticLearningMethods); ok && methods != nil {
			runtime := &diagnosticLearningRuntime{runtimeDisabled: !s.memory.runtimeEnabled, executions: diagnostic.Executions, principals: identities, sources: methods.sources, learning: e.learning}
			learning.diagnostics = runtime
			life.Go("diagnostic-learning", func() { runDiagnosticLearning(sv.ctx, runtime) })
		}
	}
	observability := conversationObservability{local: c.workspace.conversations.local, principals: identities, runs: f.stores.observabilityRunService, detail: x.remoteManager}
	life.Go("conversation-observability", func() { runConversationObservability(sv.ctx, development, observability) })
	return startLearningBackground(life, sv.ctx, cowork.ctx, learningLoops{
		continuations: func(ctx context.Context) {
			runCollaborationContinuations(ctx, development, identities, chat, c.roles.agents.service)
		},
		bindSources:   func() error { return s.memory.distillation.SetSourceLoader(learning) },
		conversations: func(ctx context.Context) { runConversationLearning(ctx, development, learning) },
		tasks: func(ctx context.Context) {
			runTaskLearning(ctx, taskLearningRuntime{runtimeDisabled: !s.memory.runtimeEnabled, refs: f.stores.taskRepository, tasks: x.remoteManager, principals: identities, employees: e.service, learning: e.learning, credentials: e.analysis})
		},
		groupReplies: func(ctx context.Context) {
			runGroupChatReplies(ctx, g.receipts, g.executor, s.knowledge.groupChat, identities)
		},
		formation: func(ctx context.Context) {
			runEmployeeFormation(ctx, f.stores.postgresPool, identities, e.service, e.learning)
		},
	})
}

// newConnectorLoops 收集连接器后台循环。没有 Lark 控制器或文档同步调度器时对应字段保持 nil 接口。
func newConnectorLoops(s services, c collabLayer) connectorLoops {
	loops := connectorLoops{signal: s.connectors.larkConfigSignal}
	if c.lark.Controller != nil {
		loops.lark = c.lark.Controller
	}
	if s.connectors.documentSyncSched != nil {
		loops.documents = s.connectors.documentSyncSched
	}
	return loops
}

// startPlatformLoops 启动连接器、开发环境、记忆和 LightRAG 模型桥后台任务，并在收到停止信号时关闭全部服务器。
func startPlatformLoops(life *lifecycle, sv serving, f foundation, s services, x *execution, c collabLayer, srv *servers) {
	startConnectorBackground(life, sv.ctx, sv.stop, newConnectorLoops(s, c))
	startMaaSBackground(life, sv.ctx, f.maas)
	startRBACBackground(life, sv.ctx, f.stores.authorizer.RunSync)
	startGatewayKeyManagement(life, sv.ctx, f)
	if x.developmentEnvironmentService != nil {
		startDevelopmentBackground(life, sv.ctx, x.developmentEnvironmentService)
	}
	startMemoryBackground(life, sv.ctx, s.memory.evidenceRelay, s.memory.taskRelay)
	if s.memory.runtimeEnabled && s.memory.nativeEngine != nil && f.stores.postgresPool != nil {
		startAgentMemoryLoops(life, sv.ctx, f.stores.postgresPool, s.memory.coreCache, s.memory.nativeEngine)
	}
	startLightRAGModelBridge(life, sv.stop, srv.lightRAG)
	startShutdownOnSignal(life, sv.ctx.Done(), shutdownTargets{
		console: srv.console, webhook: srv.webhook, projectMemory: f.stores.projectMemoryRuntime.server, sandboxAccess: srv.sandboxAccess, gitProxy: srv.gitProxy, lightRAG: srv.lightRAG,
	})
}

func startRBACBackground(life *lifecycle, parent context.Context, runSync func(context.Context)) {
	if runSync == nil {
		return
	}
	ctx, cancel := context.WithCancel(parent)
	life.GoAndWait("rbac-cache-sync", func() {
		runSync(ctx)
	})
	life.OnStop(cancel)
}
