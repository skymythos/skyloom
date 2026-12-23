package application

import (
	"context"
	appenv "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/envbinding"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/integrations"
	"net/http"
	"os"
	"strings"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/managedworker"
	appcowork "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/cowork"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/notificationconnection"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/rbac"
	httpagentflows "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/agentflows"
	httpauthz "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	httpcowork "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/cowork"
	httpidempotency "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/idempotency"
	notificationhttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/notificationconnection"
	openapikeyhttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/openapikey"
)

func isOpenAPIKeyRequest(r *http.Request) bool {
	_, isMachine := openapikey.CallerFromContext(r.Context())
	return isMachine
}

// newAuthWithRBAC 返回“认证 + 细粒度 RBAC 策略”中间件。
func newAuthWithRBAC(f foundation) func(http.Handler) http.Handler {
	authenticator := f.identity.authenticator
	var authorizer rbac.Authorizer
	if f.stores != nil {
		authorizer = f.stores.authorizer.Authorizer
	}
	return func(handler http.Handler) http.Handler {
		if authenticator == nil {
			return httpauthz.RBACMiddleware(authorizer, isOpenAPIKeyRequest, handler)
		}
		return authenticator.Middleware(httpauthz.RBACMiddleware(authorizer, isOpenAPIKeyRequest, handler))
	}
}

// newProtectedHTTP 迁移 HTTP 幂等存储，并返回“认证 + RBAC + 幂等”中间件。
func newProtectedHTTP(f foundation) (func(http.Handler) http.Handler, error) {
	idempotencyStore := httpidempotency.NewPostgresStore(f.stores.postgresPool)
	if err := migrateForStartup(false, idempotencyStore.Migrate); err != nil {
		return nil, failStartup(2, "configure HTTP idempotency store", err)
	}
	authWithRBAC := newAuthWithRBAC(f)
	return func(handler http.Handler) http.Handler {
		return authWithRBAC(httpidempotency.Middleware(idempotencyStore, handler))
	}, nil
}

// coworkLayer 是 Cowork 服务和它的生命周期上下文。
type coworkLayer struct {
	ctx     context.Context
	service *agentsservice.Service
}

// configureCoworkService 创建 Cowork 服务，接上身份、Environment 和恢复命令，
// 启动 Cowork 后台任务并注册事件路由。coworkCtx 在关闭时取消。
func configureCoworkService(life *lifecycle, mux *http.ServeMux, f foundation, s services, x *execution, c collabLayer) (coworkLayer, error) {
	coworkCtx, stopCowork := context.WithCancel(life.Context())
	life.OnStop(stopCowork)
	coworkService, coworkErr := appcowork.Configure(coworkCtx, f.stores.postgresPool, f.stores.gatewayRegistry)
	if coworkErr != nil {
		return coworkLayer{}, failStartup(2, "configure Cowork", coworkErr)
	}
	coworkService.Webhooks.ResolveBaseURL = f.stores.webhookConfig.PublicBaseURL
	coworkService.Facts = f.stores.observabilityRunService.Facts
	if coworkService.Facts != nil {
		if store, ok := coworkService.Store.(agentsservice.PostgresStore); ok {
			if err := store.MigrateFacts(coworkCtx, coworkService.Facts); err != nil {
				return coworkLayer{}, failStartup(1, "migrate Automation statistics", err)
			}
		}
	}
	var managedWorker *managedworker.Worker
	if x != nil && x.managedE2B != nil {
		managedWorker = x.managedE2B.worker
	}
	if err := appcowork.ConfigureSandboxes(coworkService, managedWorker); err != nil {
		return coworkLayer{}, failStartup(2, "configure Agents Run Sandboxes", err)
	}
	connections := notificationconnection.PostgresStore{Pool: f.stores.postgresPool}
	if err := connections.Migrate(coworkCtx); err != nil {
		return coworkLayer{}, err
	}
	if err := connections.ProtectURLs(coworkCtx, f.keyProvider); err != nil {
		return coworkLayer{}, err
	}
	coworkService.Notifications = &notificationconnection.Service{Store: connections, Cipher: f.keyProvider, OAuth: s.connectors.custom}
	coworkService.Events.Connections = coworkService.Notifications
	mux.Handle("/api/v1/notification-connections/", f.identity.authenticator.Middleware(notificationhttp.Handler{Service: coworkService.Notifications}))
	gate, gateErr := appcowork.AttemptGate(os.LookupEnv)
	if gateErr != nil {
		return coworkLayer{}, gateErr
	}
	coworkService.Gate = gate
	coworkService.LarkCLI = newLarkCLIResolver(s.connectors.enterprise, c.roles.sessions.cli)
	coworkService.LarkCLILifetime = coworkCtx
	mux.Handle("/internal/task-cli", taskCLIHandler{lifetime: coworkCtx, tasks: x.remoteManager, resolver: coworkService.LarkCLI})
	mux.HandleFunc("/internal/automation/authorize", (httpcowork.Handler{Service: coworkService}).AttemptAuthorizationHandler)
	coworkService.Agents = appcowork.HubAgents{Roles: c.roles.agents.service, Models: f.stores.gatewayRegistry, Employees: s.planning.EmployeeWorkNodes.directory, RoleFromEmployee: employeeManagedRole}
	c.workspace.assistantPageQuery.Automation = coworkService.Store
	coworkService.Events.Principal = f.identity.service.ResolveActivePrincipal
	// Cowork flow Runs freeze the Environment at admission and render its values
	// again at dispatch, so the service needs the same identity resolver as the
	// event queue plus the Environment port.
	coworkService.GitCredentials = integrations.AgentGitCredentials(f.stores.gitRegistry)
	coworkService.Principals = f.identity.service.ResolveActivePrincipal
	if s.memory.runtimeEnabled {
		memory := f.stores.projectMemoryRuntime
		coworkService.Memory = &agentsservice.FlowMemory{Store: agentsservice.PostgresStore{Pool: f.stores.postgresPool}, Backend: memory.store, Distiller: s.memory.storeEngine, Lock: memory.records.WithMemoryLock}
	}
	coworkService.Environments = s.marketplace.EnvironmentConfig
	coworkService.Capabilities = appenv.EnvironmentCapabilityResolver{Assets: f.stores.marketplaceAssetService}
	coworkService.Recoveries = f.stores.recoveryCommands
	// 飞书平台 Bot 的 /fusion-agents 指令读取同一服务的 Run。
	c.lark.AgentRuns.service = coworkService
	mux.Handle("/api/v1/cowork-events/", newAuthWithRBAC(f)(httpcowork.EventsHandler{Queue: coworkService.Events}))
	return coworkLayer{ctx: coworkCtx, service: coworkService}, nil
}

// wireCoworkIngress 配置 Cowork 事件来源和定时编排，并注册 Cowork 入口路由。
func wireCoworkIngress(mux *http.ServeMux, f foundation, s services, c collabLayer, cowork coworkLayer) error {
	sources, sourceErr := appcowork.EventSources()
	if sourceErr != nil {
		return failStartup(2, "configure Cowork event sources", sourceErr)
	}
	// 定时编排：Kubernetes 持有时钟（每个定时编排一个 CronJob），每个编排的 HMAC 入口把一次
	// 触发变成持久事件。
	rootSecret, secretErr := integrations.FlowIngressRootSecret()
	if secretErr != nil {
		return failStartup(2, "configure flow schedule ingress", secretErr)
	}
	// 编排的结果去向检查只需要群绑定。
	cowork.service.GroupChats = integrations.FlowGroupChats(c.lark.ChatBindingReader)
	if c.lark.PlatformNotifications != nil {
		cowork.service.PlatformDelivery = c.lark.PlatformNotifications.Check
	}
	cowork.service.Deliveries = c.lark.FlowDeliveries
	reconciler, reconcilerErr := integrations.ConfigureFlowScheduler(f.stores.postgresPool, rootSecret,
		integrations.FlowIngressBaseURL(strings.TrimSpace(os.Getenv("FUSION_POD_NAMESPACE"))))
	if reconcilerErr != nil {
		return failStartup(2, "configure Flow scheduler", reconcilerErr)
	}
	integrations.StartFlowScheduler(cowork.ctx, reconciler)
	// Cowork owns actor/workspace-scoped run idempotency and draft CAS. Avoid
	// replaying generic cached responses before current workspace authorization.
	keySvc := openApiKeyServiceFromFoundation(f)
	authWithRBAC := newAuthWithRBAC(f)
	coworkHandler := openapikeyhttp.DualAuthMiddleware(keySvc, authWithRBAC, httpcowork.Handler{Service: cowork.service})
	registerCoworkRoutes(mux, appcowork.EventIngress(cowork.service.Events, sources, rootSecret), coworkHandler)
	// Connector 事件入口与只读 API：provider 原生签名验签、归一化后写入同一事件队列；
	// 根密钥与 flow webhook/schedule 共用，未配置时入口不可用（请求时 401）。
	connectorIngress, connectorAPI := connectorEventHandlers(cowork.service.Events, cowork.service.Events, f.stores.gitRegistry, f.stores.trackerRegistry, s.connectors.enterprise, rootSecret, f.opts.WebhookListenAddress(), f.stores.webhookConfig)
	registerConnectorEventRoutes(mux, connectorIngress, authWithRBAC(connectorAPI))
	// event 触发器复用同一个只读 Connector 端口：发布时校验 Connector 的 provider 与启用状态，
	// 读取触发器视图时用同一 provider 派生入口密钥。这里必须在启动完成后、请求处理前注入。
	cowork.service.Connectors = newConnectorEventLookup(f.stores.gitRegistry, f.stores.trackerRegistry, s.connectors.enterprise)
	agentFlows := httpagentflows.Handler{Queue: cowork.service.Events}
	mux.Handle("/api/v1/agent-flows/", openapikeyhttp.DualAuthMiddleware(keySvc, authWithRBAC, agentFlows))
	return nil
}
