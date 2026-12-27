package application

import (
	"context"
	"errors"
	autopilotservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/integrations"
	"log/slog"
	"net/http"
	"os"

	appknowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/knowledgesync"
	appskybot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/skybot"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/taskqueue"
	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/platformcli"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"

	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	platformtelemetry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/telemetry"
	ideaccess "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/access/ide"
	httpcapability "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/capability"
	httpenvironmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/environmentconfig"
	httpevents "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/events"
	httpidempotency "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/idempotency"
	httpidentity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/identity"
	httpknowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/knowledge"
	httpmaasintegration "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/maasintegration"
	openapikeyhttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/openapikey"
	httpplatformconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/platformconfig"
	httppreviewticket "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/previewticket"
	httpruntimeadmin "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/runtimeadmin"
	httpskybotcapabilities "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/skybotcapabilities"
	httpskybotpersonal "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/skybotpersonal"
	httpsystemskill "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/systemskill"
	httptaskruntime "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/taskruntime"
	httpworkflow "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/workflow"
)

// registerAccessRoutes 注册认证、Lark 群绑定、文档同步、首次安装、内部和开发终端路由。
func registerAccessRoutes(mux *http.ServeMux, f foundation, s services, x *execution, c collabLayer, protectedHTTP func(http.Handler) http.Handler, agentBot ...*autopilotservice.Service) {
	authenticator := f.identity.authenticator
	if f.skybotPersonal != nil {
		browserSession := identity.NewSessionAuthenticator(f.identity.service)
		httpskybotpersonal.New(f.skybotPersonal, f.identity.service.ResolveActivePrincipal).Register(mux, browserSession.Middleware)
	}
	if f.localConnector != nil {
		browserSession := identity.NewSessionAuthenticator(f.identity.service)
		appskybot.RegisterLocalConnectorRoutes(mux, f.localConnector, browserSession.Middleware, f.localConnectorInternalToken)
	}
	var notifyAuth func(workspaceagent.ConnectorAuthorizationGrant)
	if c.workspace.application != nil {
		notifyAuth = c.workspace.application.NotifyConnectorAuthorization
	}
	registerAuthRoutes(mux, newAuthRoutes(s.connectors, authenticator, f.identity.service, notifyAuth))
	if f.oidc != nil {
		mux.Handle("/oidc/", f.oidc)
	}
	registerLarkChatBindingRoutes(mux, c.lark.HTTP, protectedHTTP)
	if c.lark.PlatformChannel != nil && c.lark.PlatformChannel.slackWebhook != nil {
		mux.Handle("POST /api/v1/channels/slack/events", c.lark.PlatformChannel.slackWebhook)
	}
	registerDocumentSyncRoutes(mux, s.connectors.documentSyncHTTP, protectedHTTP)
	knowledgeSync := s.connectors.knowledgeSyncHTTP
	appknowledge.RegisterSyncRoutes(mux, knowledgeSync, protectedHTTP, knowledgeSync.ImportMiddleware(protectedHTTP, httpidempotency.NewPostgresStore(f.stores.postgresPool)))
	if keySvc := openApiKeyServiceFromFoundation(f); keySvc != nil {
		openApiKeyHandler := openapikeyhttp.Handler{Service: *keySvc}
		handleAll(mux, openApiKeyHandler.Paths(), protectedHTTP(openApiKeyHandler))
	}
	registerSetupRoutes(mux, f.identity.setupHandler)
	registerPublicInternalRoutes(mux, os.LookupEnv, x)
	registerControlPlaneLarkGateway(mux, f, s, x, agentBot...)
	if x.developmentEnvironmentService != nil {
		registerDevelopmentTerminalRoute(mux, x.developmentEnvironmentService, authenticator.Middleware)
		browser := identity.NewSessionAuthenticator(f.identity.service)
		appskybot.RegisterSubscriptionRoutes(mux, x.developmentEnvironmentService, browser)
		registerNativeTerminalRoutes(mux, x.developmentEnvironmentService, browser)
		appskybot.RegisterScheduleRoutes(mux, c.workspace.scheduleStore, c.workspace.schedulePoller, c.workspace.application, browser)
	}
}

// newAuthRoutes 收集 /auth 路由的处理器。没有身份服务时，对应路由不注册。
func newAuthRoutes(connectors connectorsModule, authenticator controlPlaneAuthenticator, identities *identity.Service, notify ...func(workspaceagent.ConnectorAuthorizationGrant)) authRoutes {
	var grantNotifier func(workspaceagent.ConnectorAuthorizationGrant)
	if len(notify) > 0 {
		grantNotifier = notify[0]
	}
	enterprise := connectors.enterpriseHTTP
	customHTTP := integrations.CustomConnectorHTTP{Service: connectors.custom}
	if grantNotifier != nil {
		enterprise.OnContentGrant = func(conn enterpriseconnector.ContentConnection) {
			grantNotifier(workspaceagent.ConnectorAuthorizationGrant{
				UserID:             conn.OwnerUserID,
				WorkspaceID:        conn.WorkspaceID,
				ConnectorKind:      workspaceagent.ConnectorKindLark,
				ConnectorID:        conn.ID,
				Provider:           conn.Provider,
				CredentialRevision: conn.Revision,
			})
		}
		customHTTP.OnAuthorized = func(out customconnector.FinishOutcome) {
			grantNotifier(workspaceagent.ConnectorAuthorizationGrant{
				UserID:             out.OwnerUserID,
				WorkspaceID:        out.WorkspaceID,
				ConnectorKind:      workspaceagent.ConnectorKindCustomMCP,
				ConnectorID:        out.ConnectorID,
				CredentialRevision: out.Revision,
			})
		}
	}
	routes := authRoutes{enterprise: enterprise, customConnectorCallback: customHTTP.Finish, login: authenticator.LoginHandler(), logout: authenticator.LogoutHandler()}
	if identities != nil {
		routes.invitations = identities.InvitationHandler()
		routes.password = identities.PasswordHandler()
	}
	return routes
}

// newInternalRoutes 收集内部路由的处理器。没有能力供应器或企业文档代理时，对应路由不注册。
func newInternalRoutes(x *execution) internalRoutes {
	routes := internalRoutes{platformCLI: x.platformCLI, e2bPreview: x.e2bPreview, managedLLM: x.managedLLM, managedGit: x.managedGit, managedLive: x.managedLive, managedMCP: x.managedMCP}
	if x.capabilityProvisioner != nil {
		routes.capabilities = x.capabilityProvisioner.DownloadHandler()
	}
	if x.enterpriseDocumentBroker != nil {
		routes.enterpriseDocs = x.enterpriseDocumentBroker.Handler()
	}
	return routes
}

func configurePlatformCLIHandler(f foundation, s services, x *execution, c collabLayer) error {
	if x == nil || x.platformCLISigner == nil || f.identity.service == nil {
		return nil
	}
	handler, err := platformcli.New(buildPlatformCLIConfig(f, s, x, c))
	if err != nil {
		return failStartup(2, "configure platform CLI handler", err)
	}
	x.platformCLI = handler
	return nil
}

func buildPlatformCLIConfig(f foundation, s services, x *execution, c collabLayer) platformcli.Config {
	var workspaceKnowledge *workspaceagent.KnowledgeTools
	if s.knowledge.base != nil {
		workspaceKnowledge = &workspaceagent.KnowledgeTools{Service: s.knowledge.base}
	}
	var memoryStore store.Store
	if f.stores != nil && f.stores.projectMemoryRuntime != nil {
		memoryStore = f.stores.projectMemoryRuntime.store
	}
	return platformcli.Config{
		Signer:             x.platformCLISigner,
		Principals:         f.identity.service,
		VerifyExecution:    newPlatformCLIExecutionVerifier(x),
		Knowledge:          s.knowledge.base,
		WorkspaceKnowledge: workspaceKnowledge,
		QueryTools:         c.workspace.queryTools,
		Projects:           c.workspace.application,
		Memory:             memoryStore,
	}
}

func newPlatformCLIExecutionVerifier(x *execution) func(context.Context, platformcli.Claims) error {
	return func(ctx context.Context, claims platformcli.Claims) error {
		switch claims.ScopeKind {
		case platformcli.ScopeManagedRun:
			return verifyManagedRunActive(ctx, x.managedE2B, claims.WorkspaceID, claims.ExecutionID)
		case platformcli.ScopeTask:
			return verifyTaskActive(ctx, x, claims.WorkspaceID, claims.ExecutionID)
		default:
			return nil
		}
	}
}

func verifyManagedRunActive(ctx context.Context, runtime *managedE2BRuntime, workspaceID, runID string) error {
	if runtime == nil || runtime.store == nil {
		return nil
	}
	rec, err := runtime.store.GetRun(ctx, workspaceID, runID)
	if err != nil || rec.State != managed.StateRunning {
		return errors.New("managed run is no longer active")
	}
	return nil
}

func verifyTaskActive(ctx context.Context, x *execution, workspaceID, taskID string) error {
	if x.remoteManager == nil {
		return nil
	}
	snap, err := x.remoteManager.Snapshot(ctx, workspaceID, taskID)
	if err != nil || snap.Status == taskcontract.TaskCanceled || snap.Status == taskcontract.TaskCompleted || snap.Status == taskcontract.TaskFailed {
		return errors.New("task is no longer active")
	}
	return nil
}

// registerCatalogRoutes 注册身份、系统 Skill、Workflow、能力、知识和 Environment 配置路由。
func registerCatalogRoutes(mux *http.ServeMux, f foundation, s services, c collabLayer, protectedHTTP func(http.Handler) http.Handler) {
	platformTelemetryService, telemetryErr := platformtelemetry.NewInCluster()
	if telemetryErr != nil {
		slog.Warn("platform telemetry is unavailable", "error", telemetryErr)
	}
	registry := s.marketplace.CapabilityRegistry
	registerSystemSkillRoutes(mux, protectedHTTP(httpsystemskill.New(registry)))
	registerIdentityRoutes(mux, protectedHTTP(httpidentity.New(httpidentity.Config{
		EmbeddingRequired: f.cfg.embeddingRequired, Onboarding: f.identity.service, OnboardingConnectors: f.stores.connectorDefinitionService,
		PersonalInstructions: f.identity.service, Organizations: f.identity.service,
		EnterpriseConnectors: s.connectors.enterprise, PlatformTelemetry: platformTelemetryService,
		Authorizer:         f.stores.authorizer.Authorizer,
		WorkspaceRoles:     f.stores.authorizer.WorkspaceRoles,
		RequirementSources: f.cfg.enabledRequirementSources,
		// tracker 目录（Linear，P5 后 Jira）：把当前部署启用的 provider 追加到需求来源列表。
		TrackerRequirementSources: integrations.NewTrackerRequirementSources(f.stores.trackerRegistry),
	})))
	if f.stores.authorizer.MountRoutes != nil {
		f.stores.authorizer.MountRoutes(mux, protectedHTTP)
	}
	workflowHandler := httpworkflow.New(httpworkflow.Services{
		Flows: s.planning.FlowRegistry, Generated: s.planning.PlanningRepository, Promotion: s.planning.GeneratedPromotion, WorkNodes: s.planning.StageRegistry, Design: s.planning.FlowDesign,
		Dependencies: httpworkflow.NewDependencyValidator(registry, s.planning.StageRegistry, f.stores.gatewayRegistry),
		Employees:    s.planning.EmployeeWorkNodes.validateAssignment,
	})
	registerWorkflowRoutes(mux, protectedHTTP(workflowHandler))
	capabilityHandler := httpcapability.New(httpcapability.Config{
		MCPConfiguration:        s.marketplace.EnvironmentConfig,
		TemplateAssignments:     workflowHandler,
		ResolveMCPPublicBaseURL: f.stores.webhookConfig.ConsolePublicBaseURL,
		Capabilities:            registry, SkillWorkspace: s.marketplace.SkillWorkspace, SkillSync: s.marketplace.SkillSync,
		Marketplace: f.stores.marketplaceAssetService, PublisherNames: f.stores.identityRepository, Toolchains: s.marketplace.Toolchain,
	}).WithMCPPolicy(f.opts.MCPPolicy)
	registerCapabilityRoutes(mux, capabilityHandler, protectedHTTP)
	mux.HandleFunc("GET /api/v1/marketplace/mcp-oauth-callback", capabilityHandler.MCPOAuthCallback)
	knowledgeHandler := httpknowledge.New(httpknowledge.Config{
		Knowledge: s.knowledge.base, Projects: s.knowledge.projects, Memory: s.memory.personal,
	})
	registerKnowledgeQualityRoutes(mux, protectedHTTP(httpknowledge.NewQualityHandler(s.knowledge.base)))
	handleAll(mux, knowledgeHandler.Paths(), wrapKnowledgeOpenApiHTTP(f, protectedHTTP, knowledgeHandler))
	environmentConfigHandler := httpenvironmentconfig.New(s.marketplace.EnvironmentConfig)
	handleAll(mux, environmentConfigHandler.Paths(), protectedHTTP(environmentConfigHandler))
	if s.marketplace.SkybotCapabilities != nil {
		skybotCapabilitiesHandler := httpskybotcapabilities.New(s.marketplace.SkybotCapabilities)
		handleAll(mux, skybotCapabilitiesHandler.Paths(), protectedHTTP(skybotCapabilitiesHandler))
	}
}

// registerOperationsRoutes 注册平台配置、运行时管理、任务运行时、交互、Role IM 绑定、事件和 Console 路由。
func registerOperationsRoutes(mux *http.ServeMux, f foundation, s services, x *execution, c collabLayer, protectedHTTP func(http.Handler) http.Handler) {
	auth := newAuthWithRBAC(f)
	platformConfigHandler := httpplatformconfig.New(newPlatformConfig(f, s, c))
	handleAll(mux, platformConfigHandler.Paths(), protectedHTTP(platformConfigHandler))
	browserSession := identity.NewSessionAuthenticator(f.identity.service)
	platformConfigHandler.RegisterPersonalModelKeys(mux, browserSession.AuthenticateRequest, httpidempotency.NewPostgresStore(f.stores.postgresPool))
	mux.Handle("GET "+httpplatformconfig.GitOAuthCallbackPath, platformConfigHandler.GitOAuthBrowserCallback(auth))
	if f.maas != nil {
		maasHandler := httpmaasintegration.New(f.maas)
		// 选择和重试必须重查当前授权，不能回放通用缓存中的旧成功回执。
		handleEachWrapped(mux, maasHandler.Paths(), auth, maasHandler)
	}
	var trackerAuthorized func(trackerconnector.OAuthCallbackResult)
	if c.workspace.application != nil {
		trackerAuthorized = func(res trackerconnector.OAuthCallbackResult) {
			c.workspace.application.NotifyConnectorAuthorization(workspaceagent.ConnectorAuthorizationGrant{
				UserID:             res.Completion.UserID,
				WorkspaceID:        res.Completion.WorkspaceID,
				ConnectorKind:      workspaceagent.ConnectorKindTracker,
				ConnectorID:        res.ConnectorID,
				CredentialRevision: res.Completion.Revision,
			})
		}
	}
	registerTrackerConnectorRoutes(mux, newTrackerConnectorHandler(f.stores.trackerRegistry, trackerAuthorized), protectedHTTP)
	registerRuntimeAdminRoutes(mux, protectedHTTP(httpruntimeadmin.New(httpruntimeadmin.Services{
		DevelopmentEnvironments: x.developmentEnvironmentService,
		Serverless:              c.workspace.serverless,
		Runtime:                 c.tasks.application.Runtime,
		SandboxAccess:           c.sessions.SandboxAccess,
	})))
	taskRuntimeHandler := httptaskruntime.New(newTaskServices(f, x, c))
	registerTaskRuntimeRoutes(mux, taskRuntimeHandler, protectedHTTP)
	interactions := c.tasks.interactions
	// 交互服务拥有持久幂等与实时权限；通用HTTP响应缓存不能回放旧202或绕过撤权。
	handleEachWrapped(mux, interactions.handler.Paths(), auth, interactions.handler)
	registerEventRoutes(mux, auth(httpevents.NewTaskEventsHandler(c.tasks.application.Events)), auth(httpevents.NewChatEventsHandler(c.workspace.application)))
	if previewCfg, ok := httppreviewticket.ConfigFromEnv(); ok {
		var managedStore httppreviewticket.ManagedSandboxLookup
		var taskHandles httppreviewticket.TaskProviderLookup
		if x.managedE2B != nil {
			managedStore = x.managedE2B.store
			if p := x.managedE2B.taskProvider.Load(); p != nil {
				taskHandles = p
			}
		}
		previewCfg.AuthorizeSandbox = httppreviewticket.NewSandboxAuthorizer(httppreviewticket.SandboxAuthorizerDeps{ManagedRuns: managedStore, TaskHandles: taskHandles, Tasks: x.remoteManager, Development: x.developmentEnvironmentService})
		if previewHandler, err := httppreviewticket.New(previewCfg); err != nil {
			slog.Warn("preview ticket handler disabled due to invalid configuration", "error", err)
		} else {
			mux.Handle(httppreviewticket.SessionPath, auth(previewHandler))
			mux.Handle(httppreviewticket.OpenPath, auth(previewHandler))
		}
	}
	var memStoreHealth store.Store
	if f.stores != nil && f.stores.projectMemoryRuntime != nil {
		memStoreHealth = f.stores.projectMemoryRuntime.store
	}
	registerConsoleRoutes(mux, http.HandlerFunc(healthzHandler), runtimeReadinessHandler(memoryReadiness{primary: s.marketplace.SandboxRuntime, enabled: s.memory.runtimeEnabled, store: memStoreHealth}), workModeConfigHandler(f.opts.WorkMode), spaHandlerWithWorkMode(f.opts.WebDir, f.opts.WorkMode))
}

// newPlatformConfig 收集平台配置处理器的服务。
func newPlatformConfig(f foundation, s services, c collabLayer) httpplatformconfig.Config {
	config := httpplatformconfig.Config{
		MemoryDistillation: s.memory.distillation, AssistantRuntimeSettings: c.workspace.runtimeSettings, LLMGateways: f.stores.gatewayRegistry, GitConnectors: f.stores.gitRegistry, CustomConnectors: s.connectors.custom,
		Enterprise: s.connectors.enterprise, SandboxRuntime: s.marketplace.SandboxRuntime, SandboxCatalog: s.marketplace.SandboxCatalog,
		Toolchains: s.marketplace.Toolchain, Knowledge: s.knowledge.base, UserState: f.stores.userStateService, ModelPolicies: f.stores.modelPolicyService, ConnectorDefinitions: f.stores.connectorDefinitionService,
		Models:          taskpolicy.ModelAuthorizer{Policies: f.stores.modelPolicyService, Runs: c.tasks.application.ObservabilityRuns},
		MessageChannels: c.lark.MessageChannels,
	}
	if c.workspace.application != nil {
		config.OnGitOAuthAuthorized = func(out gitconnector.OAuthOutcome) {
			c.workspace.application.NotifyConnectorAuthorization(workspaceagent.ConnectorAuthorizationGrant{
				UserID:             out.UserID,
				ConnectorKind:      workspaceagent.ConnectorKindGit,
				ConnectorID:        out.ConnectorID,
				CredentialRevision: out.CredentialRevision,
			})
		}
	}
	if f.identity.service != nil {
		config.BrowserSession = identity.NewSessionAuthenticator(f.identity.service).AuthenticateRequest
	}
	if f.skybotPersonal != nil {
		config.SkybotPersonal = f.skybotPersonal
	}
	return config
}

// newTaskServices 收集任务运行时处理器的服务。接口字段只在具体指针非 nil 时赋值。
func newTaskServices(f foundation, x *execution, c collabLayer) httptaskruntime.Services {
	automatic := c.late.automatic
	services := httptaskruntime.Services{
		Tasks: c.tasks.application, Chat: c.workspace.application, RoleAgents: c.roles.agents.service, IDE: ideaccess.New(ideaccess.DefaultControlTTL),
		ObservabilityContent: x.remoteManager, ContentAccessAudit: f.stores.contentAccessAudit, Authorizer: f.stores.authorizer.Authorizer,
	}
	if c.sessions.SandboxAccess != nil {
		services.IDELauncher = c.sessions.SandboxAccess
	}
	if f.stores != nil && f.stores.projectMemoryRuntime != nil && f.stores.projectMemoryRuntime.backend != nil {
		services.ProjectMemoryHistory = f.stores.projectMemoryRuntime.backend
	}
	if f.identity.service != nil {
		auth := identity.NewSessionAuthenticator(f.identity.service)
		services.BrowserSession = auth.AuthenticateRequest
		if f.skybotPersonal != nil {
			services.PersonalRunnerBrowser = func(r *http.Request) (identity.Principal, bool) {
				return auth.AuthenticateRequest(r.Context(), r)
			}
		}
	}
	if automatic != nil {
		services.Overview = workOverviewService{authority: automatic.authority, store: taskqueue.Store{Pool: f.stores.postgresPool}}
		services.Queue = newTaskQueueService(automatic.authority, taskqueue.Store{Pool: f.stores.postgresPool})
		services.MergeRequests = workMergeRequestService{authority: automatic.authority, store: taskqueue.Store{Pool: f.stores.postgresPool}, git: f.stores.gitRegistry}
		services.Works = automatic
		services.CollaborationRuns = automatic
		services.OwnerQuestions = c.workspace.application
	}
	return services
}

func registerControlPlaneLarkGateway(mux *http.ServeMux, f foundation, s services, x *execution, agentBot ...*autopilotservice.Service) {
	deps := integrations.LarkGatewayRoutesDeps{Enterprise: s.connectors.enterprise, Approvals: x.managedApprovals, Local: f.localConnector, PersonalSandbox: x.developmentEnvironmentService}
	if len(agentBot) > 0 && agentBot[0] != nil {
		deps.AgentBot, deps.Sessions = integrations.NewAgentLarkBotAuthority(agentBot[0]), agentBot[0]
	}
	if f.stores != nil {
		deps.Assets = f.stores.marketplaceAssetService
		if f.stores.webhookConfig != nil {
			deps.ResolveConsoleBaseURL = f.stores.webhookConfig.ConsolePublicBaseURL
		}
	}
	if f.identity.service != nil {
		deps.ResolveUser = f.identity.service.ResolveActivePrincipal
	}
	if x.managedE2B != nil {
		deps.Orchestrator, deps.Pool, deps.Blobs = x.managedE2B.orch, x.managedE2B.pool, x.managedE2B.blobs
	}
	integrations.RegisterControlPlaneLarkGatewayRoutes(mux, deps)
}
