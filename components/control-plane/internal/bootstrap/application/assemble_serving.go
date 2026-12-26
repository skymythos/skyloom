package application

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	knowledgebridge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/modelbridge"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	sandboxaccess "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/access"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/compression"
	executionenvironmenthttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/executionenvironment"
	httpoperation "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/operation"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/projectide"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/ratelimit"
	sandboxaccessv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/sandboxaccess/v1"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"google.golang.org/grpc"
)

// registerProjectIDE 创建项目 IDE，登记关闭函数并注册 IDE 路由。
func registerProjectIDE(life *lifecycle, mux *http.ServeMux, f foundation, x *execution, c collabLayer) (*projectide.Service, error) {
	development, chat, identities := x.developmentEnvironmentService, c.workspace.application, f.identity.service
	projectIDE, ideErr := projectide.New(projectide.Config{
		ResolveConsoleOrigin: f.stores.webhookConfig.ConsolePublicBaseURL,
		RevalidateRequest:    f.identity.session.AuthenticateRequest,
		ResolveRuntime: func(ctx context.Context, p identity.Principal) (projectide.Runtime, error) {
			base, generation, e := development.ConversationWorkspaceEndpoint(ctx, p)
			return projectide.Runtime{BaseURL: base, Generation: generation, BearerToken: development.DaemonBearerToken(ctx, p, generation)}, e
		},
		Authorize: func(ctx context.Context, p identity.Principal, workspace, conversation string) error {
			detail, e := chat.GetConversation(ctx, p, workspace, conversation)
			if e != nil {
				return e
			}
			if detail.Conversation.Type != workspaceagent.ConversationTypeAgentSession {
				return workspaceagent.ErrForbidden
			}
			return identities.CanUseWorkspaceOrganization(ctx, workspace)
		},
	})
	if ideErr != nil {
		return nil, failStartup(2, "configure project IDE", ideErr)
	}
	life.OnStop(projectIDE.Close)
	registerProjectIDERoutes(mux, projectide.Prefix, projectide.EmbeddedPrefix, f.identity.authenticator.Middleware(projectIDE), f.identity.authenticator.Middleware(projectIDE.EmbeddedHandler()))
	return projectIDE, nil
}

// newServerHandler 给 mux 加上可观测性、执行环境和操作中间件。
// 历史同源 Sandbox Gateway 反代（withSandboxGatewayProxy）已退役，预览入网由标准 Gateway API HTTPRoute 直导 fusion-gateway --role=ingress。
// 有 Sandbox 访问服务时，HTTP/2 gRPC 请求转给 gRPC 服务器，其余请求转给应用处理器。
func newServerHandler(mux http.Handler, _ string, sandboxAccess *sandboxaccess.Service) (http.Handler, *grpc.Server, error) {
	var sandboxAccessGRPC *grpc.Server
	serverHandler := http.Handler(otelhttp.NewHandler(executionenvironmenthttp.Middleware(httpoperation.Middleware(ratelimit.MiddlewareFromEnv(compression.Middleware(mux)))), "fusion.http", otelhttp.WithSpanNameFormatter(httpoperation.SpanName)))
	if sandboxAccess != nil {
		sandboxAccessGRPC = grpc.NewServer()
		sandboxaccessv1.RegisterSandboxAccessServiceServer(sandboxAccessGRPC, sandboxAccess)
		applicationHandler := serverHandler
		// 同一端口上，HTTP/2 的 gRPC 请求交给 Sandbox access 服务，其他请求交给应用。
		// 不加密的 HTTP/2 由 newConsoleServer 在 http.Server.Protocols 中打开。
		serverHandler = http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			if request.ProtoMajor == 2 && strings.HasPrefix(request.Header.Get("Content-Type"), "application/grpc") {
				sandboxAccessGRPC.ServeHTTP(writer, request)
				return
			}
			applicationHandler.ServeHTTP(writer, request)
		})
	}
	return serverHandler, sandboxAccessGRPC, nil
}

// newLightRAGModelBridge 在配置了 FUSION_LIGHTRAG_MODEL_BRIDGE_TOKEN 时创建 LightRAG 模型桥服务器，否则返回 nil。
func newLightRAGModelBridge(models *llmgateway.Registry, embeddings knowledgebridge.EmbeddingModelResolver) (*http.Server, error) {
	token := strings.TrimSpace(os.Getenv("FUSION_LIGHTRAG_MODEL_BRIDGE_TOKEN"))
	if token == "" {
		return nil, nil
	}
	bridge, bridgeErr := knowledgebridge.New(knowledgebridge.Config{Token: token, Models: models, Embeddings: embeddings})
	if bridgeErr != nil {
		return nil, failStartup(2, "configure LightRAG model bridge", bridgeErr)
	}
	return &http.Server{
		Addr:              ":8083",
		Handler:           bridge,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		// A LightRAG extraction may consume the bridge's 180-second model budget.
		WriteTimeout: 190 * time.Second,
		IdleTimeout:  60 * time.Second,
	}, nil
}

type servers struct {
	console, webhook, lightRAG, gitProxy, internalGateway, previewResolve *http.Server
	sandboxAccess                                                         *grpc.Server
}

type serving struct {
	ctx  context.Context
	stop func()
}

// startServing 创建信号 context，启动交互运行时、内部 Git 代理和项目记忆服务器。
func startServing(life *lifecycle, f foundation, x *execution, c collabLayer, srv *servers) (serving, error) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	life.OnStop(stop)
	stopPprof, pprofErr := observability.StartPprofFromEnv(ctx)
	if pprofErr != nil {
		return serving{}, failStartup(2, "start diagnostic pprof server", pprofErr)
	}
	life.OnStop(stopPprof)
	life.OnStop(c.tasks.interactions.runtime.Start(ctx))
	if x.remoteManager != nil {
		gitProxyServer, err := startInternalGitProxy(life, stop, f.opts.GitProxyAddress, c.roles.sessions.cloud, x.remoteManager.ServeGitProxy, c.roles.sessions.cli, x.managedLLM, x.managedGit)
		if err != nil {
			return serving{}, err
		}
		srv.gitProxy = gitProxyServer
	}
	if err := startProjectMemoryServer(life, stop, f.stores.projectMemoryRuntime.server); err != nil {
		return serving{}, err
	}
	if srv.webhook != nil {
		if err := startWebhookServer(life, stop, srv.webhook); err != nil {
			return serving{}, err
		}
	}
	startInternalGatewayServer(life, stop, srv.internalGateway)
	startInternalGatewayServer(life, stop, srv.previewResolve)
	return serving{ctx: ctx, stop: stop}, nil
}

func startInternalGatewayServer(life *lifecycle, stop func(), server *http.Server) {
	if server == nil {
		return
	}
	life.Go("internal-gateway-server", func() {
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("serve internal gateway control port", "addr", server.Addr, "error", err)
			stop()
		}
	})
	life.OnStop(func() {
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(life.Context()), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	})
}

func excludePublicInternalRoutes(lookup func(string) (string, bool)) bool {
	if raw, ok := lookup("FUSION_EXCLUDE_PUBLIC_INTERNAL_ROUTES"); ok && strings.TrimSpace(raw) != "" {
		return strings.EqualFold(strings.TrimSpace(raw), "true")
	}
	listen, ok := lookup("FUSION_INTERNAL_GATEWAY_LISTEN")
	return ok && strings.TrimSpace(listen) != ""
}

func registerPublicInternalRoutes(mux *http.ServeMux, lookup func(string) (string, bool), x *execution) {
	if excludePublicInternalRoutes(lookup) {
		mux.Handle("/internal/", http.NotFoundHandler())
		return
	}
	registerInternalRoutes(mux, newInternalRoutes(x))
}
