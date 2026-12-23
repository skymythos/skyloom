package observability

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/pprof"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

const defaultPprofAddr = "127.0.0.1:6060"

// ErrUnsafePprofAddr 在未显式授权时拒绝将 pprof 绑定到非回环地址。
var ErrUnsafePprofAddr = errors.New("telemetry: refusing non-loopback pprof bind address")

// StartPprofFromEnv 根据环境变量 FUSION_PPROF_ENABLED 按需启动受保护的 pprof 诊断端口。
// 默认关闭且仅允许回环地址；设置 FUSION_PPROF_ALLOW_NON_LOOPBACK=1 可显式放行非回环绑定。
func StartPprofFromEnv(ctx context.Context) (func(), error) {
	raw := strings.ToLower(strings.TrimSpace(os.Getenv("FUSION_PPROF_ENABLED")))
	if raw != "1" && raw != "true" && raw != "yes" {
		return func() {}, nil
	}
	addr := strings.TrimSpace(os.Getenv("FUSION_PPROF_ADDR"))
	if addr == "" {
		addr = defaultPprofAddr
	}
	allowRaw := strings.ToLower(strings.TrimSpace(os.Getenv("FUSION_PPROF_ALLOW_NON_LOOPBACK")))
	allowNonLoopback := allowRaw == "1" || allowRaw == "true" || allowRaw == "yes"
	boundAddr, stop, err := StartPprofServer(ctx, addr, allowNonLoopback)
	if err != nil {
		return func() {}, err
	}
	slog.Info("pprof diagnostic server listening", "addr", boundAddr)
	return stop, nil
}

// StartPprofServer 启动仅挂载在私有 ServeMux 上的 /debug/pprof/ 服务，并在 ctx 取消或调用 stop 后优雅关闭。
func StartPprofServer(ctx context.Context, addr string, allowNonLoopback bool) (string, func(), error) {
	if ctx == nil {
		return "", func() {}, errors.New("telemetry: nil context for pprof server")
	}
	if !allowNonLoopback && !isLoopbackListenAddr(addr) {
		return "", func() {}, fmt.Errorf("%w: %s", ErrUnsafePprofAddr, addr)
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", addr)
	if err != nil {
		return "", func() {}, err
	}

	server := &http.Server{
		Handler:           newPprofMux(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       30 * time.Second,
	}

	var once sync.Once
	var wg sync.WaitGroup
	stop := func() {
		once.Do(func() { closePprofServer(ctx, server, listener) })
		wg.Wait()
	}

	safego.Go(&wg, "telemetry.pprof.serve", func() {
		if serveErr := server.Serve(listener); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			slog.Warn("pprof server exited unexpectedly", "error", serveErr)
		}
	})
	safego.Go(&wg, "telemetry.pprof.watch", func() {
		<-ctx.Done()
		once.Do(func() { closePprofServer(ctx, server, listener) })
	})

	return listener.Addr().String(), stop, nil
}

func newPprofMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	return mux
}

func closePprofServer(ctx context.Context, server *http.Server, listener net.Listener) {
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if sErr := server.Shutdown(shutdownCtx); sErr != nil && !errors.Is(sErr, http.ErrServerClosed) {
		slog.Warn("pprof server shutdown failed", "error", sErr)
	}
	if lErr := listener.Close(); lErr != nil && !errors.Is(lErr, net.ErrClosed) {
		slog.Debug("pprof listener close", "error", lErr)
	}
}

func isLoopbackListenAddr(addr string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
