package executionenvironmenthttp

import (
	"net/http"
)

// Middleware 拒绝本机定位，避免旧客户端把操作路由到已停用的 Connector。
func Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		machine := r.Header.Get("X-Fusion-Machine-ID")
		if machine != "" || r.URL.Path == "/api/v1/chat/events" && r.URL.Query().Get("machineId") != "" {
			http.Error(w, "native_machine_disabled", http.StatusGone)
			return
		}
		next.ServeHTTP(w, r)
	})
}
