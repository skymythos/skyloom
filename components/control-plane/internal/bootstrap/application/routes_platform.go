package application

import (
	"context"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"

	appskybot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/skybot"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/platformcli"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

// internalRoutes 是集群内部调用的 handler。值为 nil 的 handler 不注册路由。
type internalRoutes struct {
	capabilities   http.Handler
	platformCLI    http.Handler
	enterpriseDocs http.Handler
	e2bPreview     http.Handler
	managedLLM     http.Handler
	managedGit     http.Handler
	managedLive    http.Handler
	managedMCP     http.Handler
}

// registerInternalRoutes 注册能力包下载、统一平台 CLI、企业文档代理、E2B 预览代理、LLM 租约与跨副本 Live 流路由。这些路由由各自的 handler 验证调用方。
func registerInternalRoutes(mux *http.ServeMux, routes internalRoutes) {
	if routes.capabilities != nil {
		mux.Handle("GET /internal/capabilities/", routes.capabilities)
	}
	if routes.platformCLI != nil {
		mux.Handle(platformcli.BasePath+"/", routes.platformCLI)
	}
	if routes.enterpriseDocs != nil {
		mux.Handle("/internal/enterprise-docs/", routes.enterpriseDocs)
	}
	if routes.e2bPreview != nil {
		mux.Handle("/internal/e2b-preview/", routes.e2bPreview)
	}
	if routes.managedLLM != nil {
		mux.Handle("/internal/managed-llm/", routes.managedLLM)
	}
	if routes.managedGit != nil {
		mux.Handle("/internal/managed-git/", routes.managedGit)
	}
	if routes.managedLive != nil {
		mux.Handle("GET /internal/managed-live", routes.managedLive)
		mux.Handle("POST /internal/managed-live", routes.managedLive)
	}
	if routes.managedMCP != nil {
		mux.Handle("/internal/managed-mcp/", routes.managedMCP)
	}
}

// developmentTerminals 为个人开发环境创建终端代理。
type developmentTerminals interface {
	TerminalProxy(ctx context.Context, principal identity.Principal, environmentID string) (http.Handler, error)
}

const developmentTerminalPath = "/api/v1/workspaces/{workspaceId}/development-environments/{environmentId}/terminal/"

var nativeTerminalNames = [...]string{"claude-code", "codex", "qwen-code", "agy"}

// registerDevelopmentTerminalRoute 注册开发环境终端路由。调用方必须能访问路径中的工作区。
func registerDevelopmentTerminalRoute(mux *http.ServeMux, terminals developmentTerminals, auth middleware) {
	mux.Handle("GET /api/v1/workspaces/{workspaceId}/development-environments/{environmentId}/terminal/{path...}", auth(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		// 已解码的专用终端别名不能进入通用终端代理或使用其认证方式。
		suffix := strings.TrimPrefix(path.Clean("/"+request.PathValue("path")), "/")
		name, _, _ := strings.Cut(suffix, "/")
		if slices.Contains(nativeTerminalNames[:], name) {
			http.NotFound(writer, request)
			return
		}
		principal, ok := identity.PrincipalFromContext(request.Context())
		if !ok || !principal.CanAccessWorkspace(request.PathValue("workspaceId")) {
			http.Error(writer, "forbidden", http.StatusForbidden)
			return
		}
		proxy, proxyErr := terminals.TerminalProxy(request.Context(), principal, request.PathValue("environmentId"))
		if proxyErr != nil {
			http.Error(writer, proxyErr.Error(), http.StatusServiceUnavailable)
			return
		}
		proxy.ServeHTTP(writer, request)
	})))
}

// registerNativeTerminalRoutes 只把同源、本人浏览器会话代理到指定个人 Sandbox 的原生终端。
func registerNativeTerminalRoutes(mux *http.ServeMux, terminals developmentTerminals, browser *identity.SessionAuthenticator) {
	handler := browser.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := identity.PrincipalFromContext(r.Context())
		if !ok || p.IsService() || !p.CanAccessWorkspace(r.PathValue("workspaceId")) ||
			r.Header.Get("Origin") == "" || !appskybot.SameOriginSubscription(r) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if !validNativeTerminalRequest(r) {
			http.Error(w, "unexpected terminal options", http.StatusBadRequest)
			return
		}
		proxy, err := terminals.TerminalProxy(r.Context(), p, r.PathValue("environmentId"))
		if err != nil {
			http.Error(w, "development environment unavailable", http.StatusServiceUnavailable)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	for _, name := range nativeTerminalNames {
		terminalName := name
		mux.Handle("GET "+developmentTerminalPath+terminalName+"/ws", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if terminalName == "agy" && !appskybot.AGYConsumerSubscriptionAllowed(os.LookupEnv) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			handler.ServeHTTP(w, r)
		}))
	}
}

func validNativeTerminalRequest(r *http.Request) bool {
	return r.Method == http.MethodGet && r.URL.RawQuery == "" && !r.URL.ForceQuery &&
		r.URL.EscapedPath() == r.URL.Path
}

// registerRuntimeAdminRoutes 注册开发环境、Serverless、Agent 运行时和 Sandbox 访问的管理路由。handler 已经挂好认证和幂等中间件。
func registerRuntimeAdminRoutes(mux *http.ServeMux, handler http.Handler) {
	handleAll(mux, []string{
		"/api/v1/development-environment/", "/api/v1/serverless/", "/api/v1/agent-runtime/", "/api/v1/sandbox-access/",
	}, handler)
}

// registerEventRoutes 注册任务和对话的事件流路由。两个 handler 都已经挂好认证中间件。
func registerEventRoutes(mux *http.ServeMux, taskEvents, chatEvents http.Handler) {
	mux.Handle("/api/v1/task/events", taskEvents)
	mux.Handle("/api/v1/chat/events", chatEvents)
}

// healthzHandler 返回进程存活状态。
func healthzHandler(writer http.ResponseWriter, request *http.Request) {
	response.OK(writer, request, map[string]string{"status": "ok"})
}

// registerConsoleRoutes 注册健康检查、就绪检查、运行时配置脚本和 Console 静态页面路由。
func registerConsoleRoutes(mux *http.ServeMux, health, readiness, runtimeConfig, console http.Handler) {
	mux.Handle("GET /healthz", health)
	mux.Handle("GET /readyz", readiness)
	mux.Handle("GET /runtime-config.js", runtimeConfig)
	mux.Handle("/", console)
}

// registerProjectIDERoutes 注册项目 IDE 的完整页面和嵌入页面路由。两个 handler 都已经挂好认证中间件。
func registerProjectIDERoutes(mux *http.ServeMux, prefix, embeddedPrefix string, ide, embedded http.Handler) {
	mux.Handle(prefix, ide)
	mux.Handle(embeddedPrefix, embedded)
}
