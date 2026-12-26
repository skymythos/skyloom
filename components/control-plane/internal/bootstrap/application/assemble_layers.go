package application

import (
	"errors"
	"log/slog"
	"net/http"
	"os"

	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	httpidempotency "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/idempotency"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/internalgateway"
)

// runtimeLayer 是运行时层的结果：基础层、平台服务和执行域。升级命令和 Serve 共用这一层。
type runtimeLayer struct {
	foundation foundation
	services   services
	execution  *execution
}

// assembleRuntime 依次装配基础层、平台服务和执行域。skipMigrations 为 true 时这三部分都不执行迁移。
// newAgentSandbox 创建 Agent Sandbox 适配器；生产环境传入 newInClusterAgentSandbox，测试传入假实现。
func assembleRuntime(life *lifecycle, opts *Options, providers sandboxProviderModes, skipMigrations bool, newAgentSandbox agentSandboxFactory) (runtimeLayer, error) {
	var rt runtimeLayer
	var err error
	if rt.foundation, err = assembleFoundation(life, opts, providers, skipMigrations); err != nil {
		return rt, err
	}
	if rt.services, err = assembleServices(life, rt.foundation, skipMigrations); err != nil {
		return rt, err
	}
	rt.execution, err = buildExecution(life, newExecutionInputs(rt.foundation, rt.services, skipMigrations), newAgentSandbox)
	return rt, err
}

// workforce 是工作力层的结果：员工和群聊执行。
type workforce struct {
	employees employees
	groups    groupExecutions
}

// assembleWorkforce 依次接上云端环境、角色运行时、员工、群聊执行和角色自动协作。
// assemble_smoke_test.go 用假 Agent Sandbox 工厂装配的各层运行这个函数。
func assembleWorkforce(mux *http.ServeMux, rt runtimeLayer, c collabLayer) (workforce, error) {
	f, s, x := rt.foundation, rt.services, rt.execution
	if c.lark.Operations != nil {
		f.identity.authenticator = c.lark.Operations.Authenticator(f.identity.authenticator)
	}
	var w workforce
	var err error
	if err = configureCloudSandbox(mux, c); err != nil {
		return w, err
	}
	if err = configureRoleRuntimes(f, s, x, c); err != nil {
		return w, err
	}
	if w.employees, err = buildEmployees(f, s, x, c); err != nil {
		return w, err
	}
	if w.groups, err = wireGroupExecution(mux, f, s, x, c, w.employees); err != nil {
		return w, err
	}
	return w, attachRoleAutomatic(mux, f, s, c)
}

// httpLayer 是 HTTP 层的结果：Cowork 服务和要启动的服务器。
type httpLayer struct {
	cowork  coworkLayer
	servers *servers
}

// assembleHTTP 装配 Cowork、注册全部路由，并创建 Console、Sandbox 访问和 LightRAG 模型桥服务器。
// assemble_smoke_test.go 用假 Agent Sandbox 工厂装配的各层运行这个函数。
func assembleHTTP(life *lifecycle, mux *http.ServeMux, rt runtimeLayer, c collabLayer) (httpLayer, error) {
	f, s, x := rt.foundation, rt.services, rt.execution
	if c.lark.Operations != nil {
		// 只复制本次装配的认证器；外部请求仍使用原浏览器认证，内部派发逐次恢复本人。
		store := httpidempotency.NewPostgresStore(f.stores.postgresPool)
		if err := c.lark.Operations.Bind(mux, f.identity.service, store); err != nil {
			return httpLayer{}, failStartup(2, "configure platform operation bridge", err)
		}
		f.identity.authenticator = c.lark.Operations.Authenticator(f.identity.authenticator)
	}
	protectedHTTP, err := newProtectedHTTP(f)
	if err != nil {
		return httpLayer{}, err
	}
	cowork, err := configureCoworkService(life, mux, f, s, x, c)
	if err != nil {
		return httpLayer{}, err
	}
	if _, err = configureOpenApiKeys(f, s, cowork); err != nil {
		return httpLayer{}, err
	}
	if c.workspace.sandboxDiagnostics != nil {
		c.workspace.sandboxDiagnostics.Automation = cowork.service
	}
	if err = wireCoworkIngress(mux, f, s, c, cowork); err != nil {
		return httpLayer{}, err
	}
	autopilotSvc, err := wireEditionAutopilot(life, mux, f, s, x, c, &cowork)
	if err != nil {
		return httpLayer{}, err
	}
	if x.managedE2B.publishedSteps != nil {
		x.managedE2B.publishedSteps.Bind(cowork.service)
	}
	startCoworkBackground(life, cowork.ctx, cowork.service.Events, cowork.service)
	if err = personalmemory.SetSourceAuthorizer(s.memory.personal, learningScopeAuthorizer{chat: learningConversationHistory{c.workspace.application}, tasks: c.tasks.application.Tasks}); err != nil {
		return httpLayer{}, err
	}
	if f.localConnector != nil && x.developmentEnvironmentService != nil {
		if err = f.localConnector.SetTierResolver(x.developmentEnvironmentService.PersonalEnvironmentTier); err != nil {
			return httpLayer{}, err
		}
		x.developmentEnvironmentService.WithConnectorDisabler(f.localConnector)
	}
	if err = configurePlatformCLIHandler(f, s, x, c); err != nil {
		return httpLayer{}, err
	}
	registerAccessRoutes(mux, f, s, x, c, protectedHTTP, autopilotSvc)
	registerCatalogRoutes(mux, f, s, c, protectedHTTP)
	registerOperationsRoutes(mux, f, s, x, c, protectedHTTP)
	if err = registerConsoleState(life, mux, f, x, c); err != nil {
		return httpLayer{}, err
	}
	_, err = registerProjectIDE(life, mux, f, x, c)
	if err != nil {
		return httpLayer{}, err
	}
	if err = registerBrowserPreview(life, mux, f, x, c); err != nil {
		return httpLayer{}, err
	}
	handler, sandboxAccessGRPC, err := newServerHandler(mux, f.opts.SandboxGatewayProxyUpstream, c.sessions.SandboxAccess)
	if err != nil {
		return httpLayer{}, err
	}
	consoleHandler := internalgateway.ExcludePublicInternalMiddleware(excludePublicInternalRoutes(os.LookupEnv), excludeWebhookPaths(handler))
	srv := &servers{console: newConsoleServer(f.opts.Address, consoleHandler, sandboxAccessGRPC != nil), webhook: newConsoleServer(f.opts.WebhookListenAddress(), newWebhookHandler(mux), false), sandboxAccess: sandboxAccessGRPC}
	if srv.lightRAG, err = newLightRAGModelBridge(f.stores.gatewayRegistry, s.knowledge.base); err != nil {
		return httpLayer{}, err
	}
	if srv.internalGateway, err = newEditionInternalGatewayServer(f.stores.secretVault, f.keyProvider, x); err != nil {
		return httpLayer{}, err
	}
	if srv.internalGateway != nil {
		if igMux, ok := srv.internalGateway.Handler.(*http.ServeMux); ok {
			mountLateInternalRoutes(igMux, f, s, x, cowork, autopilotSvc)
		}
	}
	srv.previewResolve, err = newEditionPreviewResolveServer(x)
	if err != nil {
		return httpLayer{}, err
	}
	return httpLayer{cowork: cowork, servers: srv}, nil
}

// serveConsole 记录启动日志并运行 Console 服务器，直到它关闭。正常关闭返回 nil。
func serveConsole(server *http.Server, f foundation) error {
	slog.Info("Fusion local console started", "url", "http://"+f.opts.Address, "runtime_dir", f.runtimeDir, "auth_mode", f.identity.authMode, "coding_driver", f.opts.DriverMode)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return failStartup(1, "serve Fusion", err)
	}
	return nil
}
