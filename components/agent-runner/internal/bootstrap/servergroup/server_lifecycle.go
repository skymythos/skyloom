package servergroup

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

// Run 在全部端口绑定成功后启动服务，任一服务失败会关闭其余服务并返回原因。
// ctx 取消是正常关闭；绑定、Serve 和 Shutdown 错误必须传播到命令退出码。
func Run(ctx context.Context, beforeShutdown func(), servers ...*http.Server) error {
	if ctx.Err() != nil {
		return nil
	}
	listeners := make([]net.Listener, 0, len(servers))
	defer func() {
		for _, listener := range listeners {
			_ = listener.Close()
		}
	}()
	for _, server := range servers {
		listener, err := net.Listen("tcp", server.Addr)
		if err != nil {
			return fmt.Errorf("listen %s: %w", server.Addr, err)
		}
		listeners = append(listeners, listener)
	}
	results := make(chan error, len(servers))
	for i, server := range servers {
		go safego.Run("servergroup.serve", func() {
			var err error
			if server.TLSConfig != nil {
				err = server.ServeTLS(listeners[i], "", "")
			} else {
				err = server.Serve(listeners[i])
			}
			if errors.Is(err, http.ErrServerClosed) {
				err = nil
			}
			results <- err
		})
	}
	remaining := len(servers)
	var result error
	select {
	case <-ctx.Done():
	case result = <-results:
		remaining--
	}
	if beforeShutdown != nil {
		beforeShutdown()
	}
	shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	for _, server := range servers {
		if err := server.Shutdown(shutdown); err != nil {
			result = errors.Join(result, err, server.Close())
		}
	}
	for ; remaining > 0; remaining-- {
		result = errors.Join(result, <-results)
	}
	return result
}
