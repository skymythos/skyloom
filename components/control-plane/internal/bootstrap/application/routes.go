package application

import (
	"net/http"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	httconnectorevents "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/connectorevents"
)

// middleware 包装一个 handler，例如认证中间件或认证加幂等的组合。
type middleware func(http.Handler) http.Handler

// handleAll 把同一个 handler 注册到每个模式上。
func handleAll(mux *http.ServeMux, patterns []string, handler http.Handler) {
	for _, pattern := range patterns {
		mux.Handle(pattern, handler)
	}
}

// handleEachWrapped 为每个模式单独调用一次 wrap，与原来在循环中逐个包装的写法相同。
func handleEachWrapped(mux *http.ServeMux, patterns []string, wrap middleware, handler http.Handler) {
	for _, pattern := range patterns {
		mux.Handle(pattern, wrap(handler))
	}
}

// registerCoworkRoutes 注册 Cowork 事件入口和 Cowork API。
// Cowork 自己负责运行幂等和草稿 CAS，所以 api 只挂认证中间件，不挂通用响应缓存。
func registerCoworkRoutes(mux *http.ServeMux, eventIngress, api http.Handler) {
	mux.Handle("/hooks/cowork/", eventIngress)
	mux.Handle("/api/v1/cowork/", api)
}

// registerRoleIMRoutes 注册角色协作的参与、档案和运行控制路由。两个 handler 都只挂认证中间件。
func registerRoleIMRoutes(mux *http.ServeMux, ledCommands, runs http.Handler, auth middleware) {
	mux.Handle("POST /api/v1/role-im/participations", auth(ledCommands))
	mux.Handle("POST /api/v1/role-im/profiles", auth(ledCommands))
	mux.Handle("GET /api/v1/role-im/profiles", auth(ledCommands))
	mux.Handle("GET /api/v1/role-im/runs", auth(runs))
	mux.Handle("POST /api/v1/role-im/runs/control", auth(runs))
}

// registerConnectorEventRoutes 注册 provider 原生 Webhook 入口和 Connector 事件只读 API。
func registerConnectorEventRoutes(mux *http.ServeMux, ingress, api http.Handler) {
	mux.Handle(agentsservice.ConnectorEventIngressPathPrefix, ingress)
	mux.Handle(httconnectorevents.PathPrefix, api)
}
