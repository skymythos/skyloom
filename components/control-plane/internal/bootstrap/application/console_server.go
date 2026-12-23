package application

import (
	"net/http"
	"time"
)

// newConsoleServer 创建 Console HTTP 服务器。unencryptedHTTP2 为 true 时，服务器同时接受不加密的 HTTP/2，
// Sandbox 网关的 gRPC 客户端用它连接（直接以 HTTP/2 开始，不经过 HTTP/1.1 Upgrade）。
func newConsoleServer(address string, handler http.Handler, unencryptedHTTP2 bool) *http.Server {
	server := &http.Server{
		Addr:              address,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		// 普通同步响应保留默认期限；同步 Git clone handler 单独延长写期限。
		WriteTimeout: 130 * time.Second,
		IdleTimeout:  60 * time.Second,
	}
	if unencryptedHTTP2 {
		protocols := new(http.Protocols)
		protocols.SetHTTP1(true)
		protocols.SetUnencryptedHTTP2(true)
		server.Protocols = protocols
	}
	return server
}
