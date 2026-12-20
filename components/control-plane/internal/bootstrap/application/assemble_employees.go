package application

import (
	"context"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/chatbridge"
	"net/http"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/edition"
	workspacechat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupmaterials"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	groupRuntime "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/group"
	employeehttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/employee"
	groupchathttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/groupchat"
	learninghttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/learning"
)

// employees 是员工目录、员工学习和员工分析运行时。
type employees struct {
	store    *employee.PostgresStore
	service  *employee.Service
	learning *employeelearning.Service
	analysis employeeAnalysis
	recalls  employeelearning.RecallQueries
}

// buildEmployees 迁移员工目录，创建员工服务和员工学习，并接到角色自动协作和工作区 Agent。
// 这一层只在 Serve 中运行，所以迁移总是执行。
func buildEmployees(f foundation, s services, x *execution, c collabLayer) (employees, error) {
	pool, app, automatic := f.stores.postgresPool, c.workspace.application, c.late.automatic
	if err := migrateForStartup(false, func(ctx context.Context) error {
		if _, e := pool.Exec(ctx, employee.SchemaSQL); e != nil {
			return e
		}
		_, e := pool.Exec(ctx, employee.CultivationSchemaSQL)
		return e
	}); err != nil {
		return employees{}, failStartup(2, "migrate employee directory", nil, "reason", "migration_failed")
	}
	roles := employeeRoleResolver{assets: f.stores.marketplaceAssetService, roles: c.roles.agents.service}
	targets := employeeLiveTargets{development: x.developmentEnvironmentService, chat: app, models: s.memory.models}
	readiness := employeeReadinessResolver{current: c.late.currentAutomatic, capabilities: managedRoleCapabilities{registry: s.marketplace.CapabilityRegistry, assets: f.stores.marketplaceAssetService}, execution: employeeExecutionReadiness(targets), root: employeeExecutionReadiness(targets)}
	e := employees{store: employee.NewPostgresStore(pool)}
	analysis := employeeAnalysis{runtime: s.agentRuntime, models: s.memory.models.Personal(), runtimeSettings: c.workspace.runtimeSettings}
	learningCopier := &employeeLearningCopier{}
	e.service = employee.New(employee.Config{
		RootInstructions: workspacechat.NativeBaseInstructions(), Store: e.store, Roles: roles, Readiness: readiness,
		Preparer:       employeeProfilePreparer{current: c.late.currentAutomatic, readiness: readiness},
		Cultivation:    employee.NewCultivationPostgresStore(pool),
		Planner:        employeeCultivationPlanner{analysis: analysis},
		Materials:      employeeCultivationMaterials{knowledge: s.knowledge.base, lark: s.connectors.enterprise},
		SkillPublisher: employeeCultivationSkills{capabilities: s.marketplace.CapabilityRegistry},
		SkillResolver:  employeeCultivationSkills{capabilities: s.marketplace.CapabilityRegistry},
		Previewer:      employeePreview{runtime: s.agentRuntime, models: s.memory.models.Personal(), skills: s.marketplace.CapabilityRegistry, runtimeSettings: c.workspace.runtimeSettings},
		Feedback:       e.store,
		SharePublisher: employeeSharePublisher{assets: f.stores.marketplaceAssetService},
		LearningCopier: learningCopier,
	})
	if c.workspace.resourceReceipt != nil {
		c.workspace.resourceReceipt.Employees = e.service
	}
	if err := c.roles.agents.service.SetEmployeeResolver(employeeRuntimeResolver(e.service)); err != nil {
		return e, failStartup(2, "configure employee runtime", nil, "reason", "employee_resolver_failed")
	}
	automatic.employees = e.service
	s.planning.EmployeeWorkNodes.directory = e.service
	s.planning.EmployeeWorkNodes.roles = c.roles.agents.service
	s.planning.EmployeeWorkNodes.profiles = automatic.repo
	e.analysis = analysis
	publisher := &employeeFormationPublisher{capabilities: s.marketplace.CapabilityRegistry, skillWorkspace: s.marketplace.SkillWorkspace, assets: f.stores.marketplaceAssetService, employees: e.service}
	sources := employeeLearningSources{memorySince: f.stores.projectMemoryRuntime.epoch, chat: learningConversationHistory{app}, runs: automatic.repo, uses: automatic, members: automatic, groups: s.knowledge.groupChat, tasks: c.tasks.application.Tasks, employees: e.service}
	if c.workspace.sandboxDiagnostics != nil {
		sources.diagnostics = c.workspace.sandboxDiagnostics.Executions
	}
	learning, learningErr := newEmployeeLearning(f.stores.projectMemoryRuntime, e.service, sources, publisher, employeelearning.Config{RuntimeDisabled: !s.memory.runtimeEnabled, Distiller: s.memory.storeEngine, Planner: e.analysis})
	if learningErr != nil {
		return e, failStartup(2, "configure employee file memory", nil, "reason", "learning_setup_failed")
	}
	publisher.learning = learning
	learningCopier.learning = learning
	if err := e.service.SetFeedbackRecords(learning); err != nil {
		return e, failStartup(2, "configure employee feedback records", nil, "reason", "feedback_records_failed")
	}
	if c.workspace.sandboxDiagnostics != nil {
		c.workspace.sandboxDiagnostics.Methods = &diagnosticLearningMethods{sources: sources, learning: learning}
	}
	automatic.learning = learning
	e.learning = learning
	s.planning.EmployeeWorkNodes.learning = learning
	e.recalls = employeeRecalls{chat: app, personal: s.memory.personal, learning: learning, sources: sources, groups: sources.groups, employees: e.service}
	if err := app.SetInstructionResolver(employeeInstructions{base: chatInstructionResolver{personal: f.identity.service, skills: s.marketplace.CapabilityRegistry}, employees: e.service, learning: learning}); err != nil {
		return e, StartupError(2)
	}
	return e, nil
}

// groupExecutions 是群聊执行的回执仓库和执行器，后台任务也使用它们。
type groupExecutions struct {
	sandboxes *groupRuntime.Service
	receipts  postgresGroupExecutions
	executor  groupChatExecution
}

// wireGroupExecution 注册员工路由，迁移群聊执行表，并把群聊执行接到 Lark 共享群、角色渠道和群聊路由。
func wireGroupExecution(mux *http.ServeMux, f foundation, s services, x *execution, c collabLayer, e employees) (groupExecutions, error) {
	app, automatic, local := c.workspace.application, c.late.automatic, c.workspace.conversations.local
	employeeHandler := employeehttp.New(employeehttp.Config{Service: e.service, Cultivation: e.service, Learning: e.learning, Records: e.learning, WorkNodeDefinition: s.planning.EmployeeWorkNodes.definition})
	handleEachWrapped(mux, employeeHandler.Paths(), f.identity.authenticator.Middleware, employeeHandler)
	app.ResolveEmployeeAssignment = employeeAssignment(e.service)
	if err := app.SetGroupMemories(edition.AdaptGroupMemoryService(s.knowledge.groupChat)); err != nil {
		return groupExecutions{}, StartupError(2)
	}
	if err := migrateForStartup(false, func(ctx context.Context) error {
		_, err := f.stores.postgresPool.Exec(ctx, groupExecutionSchema)
		return err
	}); err != nil {
		return groupExecutions{}, StartupError(2)
	}
	g := groupExecutions{receipts: postgresGroupExecutions{pool: f.stores.postgresPool, bodies: s.knowledge.sources}}
	materials := &groupmaterials.Service{Pool: f.stores.postgresPool, Bodies: s.knowledge.sources}
	if err := materials.Migrate(f.life.Context()); err != nil {
		return g, StartupError(2)
	}
	local.GroupExecutions = g.receipts.ConversationIDs
	var err error
	g.sandboxes, err = newGroupSandboxes(f, s, x, c, materials)
	if err != nil {
		return g, failStartup(2, "configure group sandboxes", err)
	}
	router := groupSandboxRouter{pool: f.stores.postgresPool, runtime: g.sandboxes}
	if err := c.workspace.conversations.service.SetConversationRuntimeResolver(router.resolve); err != nil {
		return g, failStartup(2, "configure group sandbox routing", err)
	}
	automatic.mainTargets = groupExecutionTargets{router: router, fallback: automatic.mainTargets}
	g.executor = groupChatExecution{sandboxes: g.sandboxes, materials: materials, groups: s.knowledge.groupChat, employees: e.service, chat: app, runner: local, targets: automatic.mainTargets, receipts: g.receipts, members: &groupMemberReplies{repo: automatic.repo, executions: automatic.control.executions}}
	g.executor.reports = func() *workReports { return automatic.reports }
	if err := attachSharedGroups(f, s, c, e, g.executor); err != nil {
		return g, err
	}
	return g, registerGroupChatRoutes(mux, f, s, e, g.executor)
}

// attachSharedGroups 把群聊执行接到 Lark 共享群。没有对应运行时时跳过。
func attachSharedGroups(_ foundation, _ services, c collabLayer, e employees, executor groupChatExecution) error {
	if shared := c.lark.SharedGroups; shared != nil {
		shared.deliveryAuthority = workDeliveryAuthority(c.late.currentAutomatic)
		if err := shared.SetExecution(e.service, executor); err != nil {
			return StartupError(2)
		}
	}
	return nil
}

// registerGroupChatRoutes 创建群聊 HTTP 处理器并注册群聊和学习路由。
func registerGroupChatRoutes(mux *http.ServeMux, f foundation, s services, e employees, executor groupChatExecution) error {
	auth := f.identity.authenticator.Middleware
	groupChatHandler, groupChatErr := groupchathttp.NewWithExecution(s.knowledge.groupChat, groupChatRoleUse(e.service), executor)
	if groupChatErr != nil {
		return StartupError(2)
	}
	if err := groupChatHandler.SetSandboxWorks(chatbridge.GroupSandboxWorks{Pool: f.stores.postgresPool}); err != nil {
		return StartupError(2)
	}
	if err := groupChatHandler.SetCurrentPrincipalResolver(f.identity.service.ResolveActivePrincipal); err != nil {
		return StartupError(2)
	}
	if err := groupChatHandler.SetDisplayNames(f.stores.identityRepository, e.store); err != nil {
		return StartupError(2)
	}
	handleEachWrapped(mux, groupChatHandler.Paths(), auth, groupChatHandler)
	learningHandler := &learninghttp.Handler{Service: e.learning, Recalls: e.recalls}
	handleEachWrapped(mux, learningHandler.Paths(), auth, learningHandler)
	return nil
}
