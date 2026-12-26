package application

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/clibroker"

	"google.golang.org/grpc"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/sessionmcp"
)

// serveUntilClosed 运行 serve。serve 返回 http.ErrServerClosed 以外的错误时记 Error 日志并调用 stop。
func serveUntilClosed(message string, stop func(), serve func() error) {
	if err := serve(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error(message, "error", err)
		stop()
	}
}

// startInternalGitProxy 监听集群内部的 Git 代理和会话能力端口，并在后台提供服务。
// sessionMCP 为 nil 时不注册会话能力路由。
func startInternalGitProxy(life *lifecycle, stop func(), address string, sessionMCP *sessionmcp.Registry, gitProxy http.HandlerFunc, cli *clibroker.Registry, extra ...http.Handler) (*http.Server, error) {
	internalMux := http.NewServeMux()
	if sessionMCP != nil {
		internalMux.Handle("/internal/v1/agent-session-mcp/", sessionMCP)
	}
	if cli != nil {
		internalMux.Handle(clibroker.EndpointPrefix, cli)
	}
	if len(extra) > 0 && extra[0] != nil {
		internalMux.Handle("/internal/managed-llm/", extra[0])
	}
	if len(extra) > 1 && extra[1] != nil {
		internalMux.Handle("/internal/managed-git/", extra[1])
	}
	internalMux.HandleFunc("/", gitProxy)
	server := &http.Server{Addr: address, Handler: internalMux, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
	listener, listenErr := net.Listen("tcp", address)
	if listenErr != nil {
		return nil, failStartup(2, "listen for internal session capabilities", listenErr)
	}
	life.Go("internal-git-proxy-server", func() {
		serveUntilClosed("serve internal Git proxy", stop, func() error { return server.Serve(listener) })
	})
	return server, nil
}

// startProjectMemoryServer 监听项目记忆服务的地址，并在后台提供服务。
func startProjectMemoryServer(life *lifecycle, stop func(), server *http.Server) error {
	listener, listenErr := net.Listen("tcp", server.Addr)
	if listenErr != nil {
		return failStartup(2, "listen for project memory", listenErr)
	}
	life.Go("project-memory-server", func() {
		serveUntilClosed("serve project memory", stop, func() error { return server.Serve(listener) })
	})
	return nil
}

// startLightRAGModelBridge 在后台运行 LightRAG 模型桥。bridge 为 nil 时不启动。
func startLightRAGModelBridge(life *lifecycle, stop func(), bridge *http.Server) {
	if bridge == nil {
		return
	}
	life.Go("lightrag-model-bridge", func() {
		serveUntilClosed("serve LightRAG model bridge", stop, bridge.ListenAndServe)
	})
}

// shutdownTargets 是收到停止信号后要关闭的服务。除 console 和 projectMemory 外都可以为 nil。
type shutdownTargets struct {
	console, webhook, projectMemory *http.Server
	sandboxAccess                   *grpc.Server
	gitProxy, lightRAG              *http.Server
}

func shutdownHTTPServer(ctx context.Context, name string, srv *http.Server) {
	if srv == nil {
		return
	}
	if err := srv.Shutdown(ctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Warn("关闭后台 HTTP 服务失败", "target", name, "error", err)
	}
}

// startShutdownOnSignal 在后台等待 done 关闭后，在 20 秒期限内依次关闭各个服务。
func startShutdownOnSignal(life *lifecycle, done <-chan struct{}, targets shutdownTargets) {
	life.Go("http-shutdown-on-signal", func() {
		<-done
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(life.Context()), 20*time.Second)
		defer cancel()
		shutdownHTTPServer(shutdownCtx, "console", targets.console)
		shutdownHTTPServer(shutdownCtx, "webhook", targets.webhook)
		shutdownHTTPServer(shutdownCtx, "project-memory", targets.projectMemory)
		if targets.sandboxAccess != nil {
			targets.sandboxAccess.GracefulStop()
		}
		shutdownHTTPServer(shutdownCtx, "git-proxy", targets.gitProxy)
		shutdownHTTPServer(shutdownCtx, "lightrag", targets.lightRAG)
	})
}
