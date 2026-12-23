package knowledgesync

import (
	"net/http"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	httpidempotency "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/idempotency"
	openapikeyhttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/openapikey"
)

// importMiddleware 先通过统一 OpenAPI Key 双模中间件校验 Authorization，再按 Key ID 执行请求幂等；
// 无 Authorization 时走已有会话中间件链，避免重复嵌套幂等中间件触发误判冲突。
func (h SyncHTTP) ImportMiddleware(session func(http.Handler) http.Handler, store httpidempotency.Store) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		var keySvc *openapikey.Service
		if h.Service != nil {
			keySvc = h.Service.openApiKeys
		}
		return openapikeyhttp.DualAuthMiddleware(
			keySvc,
			func(http.Handler) http.Handler { return session(next) },
			httpidempotency.Middleware(store, next),
		)
	}
}
