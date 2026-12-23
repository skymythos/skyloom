package trackerconnectorhttp

import (
	"errors"
	"net/http"
	"sort"

	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

const (
	availablePath = "/api/v1/tracker-connectors/available"
	statusPath    = "/api/v1/tracker-connectors/credential-status"
	setPath       = "/api/v1/tracker-connectors/credential-set"
	deletePath    = "/api/v1/tracker-connectors/credential-delete"
	issuePath     = "/api/v1/tracker-connectors/issue"
	adminListPath = "/api/v1/platform/tracker-connectors"
	adminSavePath = "/api/v1/platform/tracker-connectors/save"

	oauthBeginPath           = "/api/v1/tracker-connectors/oauth/begin"
	oauthStatusPath          = "/api/v1/tracker-connectors/oauth/status"
	oauthRefreshPath         = "/api/v1/tracker-connectors/oauth/refresh"
	oauthRevokePath          = "/api/v1/tracker-connectors/oauth/revoke"
	adminOAuthConfigPath     = "/api/v1/platform/tracker-connectors/oauth-config"
	adminOAuthConfigSavePath = "/api/v1/platform/tracker-connectors/oauth-config-save"

	// OAuthCallbackPath 是 Atlassian OAuth 回调的公开路径。它不挂认证中间件：
	// 授权凭据是 state 一次性事务（绑定发起用户与工作区），而不是浏览器会话。
	// 该路径不在 operationMethods/Paths() 中，由 bootstrap 用 GET 模式单独注册。
	OAuthCallbackPath = "/api/v1/tracker-connectors/oauth/callback"
)

// operationMethods 固定每个精确路径允许的方法；与 OpenAPI 的 operationId
// 一一对应（见 api/openapi/paths/tracker-connectors.yaml）。路径表在
// ServeHTTP 中先做 404/405 判定，再进入具体操作。公开 callback 不在表中。
var operationMethods = map[string]string{
	availablePath:            http.MethodGet,
	statusPath:               http.MethodGet,
	setPath:                  http.MethodPost,
	deletePath:               http.MethodPost,
	issuePath:                http.MethodGet,
	adminListPath:            http.MethodGet,
	adminSavePath:            http.MethodPost,
	oauthBeginPath:           http.MethodPost,
	oauthStatusPath:          http.MethodGet,
	oauthRefreshPath:         http.MethodPost,
	oauthRevokePath:          http.MethodPost,
	adminOAuthConfigPath:     http.MethodGet,
	adminOAuthConfigSavePath: http.MethodPost,
}

// operationHandlers 把每个已校验的精确路径映射到具体操作。用表驱动分发，
// dispatch 的分支复杂度不随操作数量增长；表与 operationMethods 一一对应。
var operationHandlers = map[string]func(*Handler, http.ResponseWriter, *http.Request){
	availablePath:            (*Handler).listAvailable,
	statusPath:               (*Handler).credentialStatus,
	setPath:                  (*Handler).credentialSet,
	deletePath:               (*Handler).credentialDelete,
	issuePath:                (*Handler).getIssue,
	adminListPath:            (*Handler).adminList,
	adminSavePath:            (*Handler).adminSave,
	oauthBeginPath:           (*Handler).oauthBegin,
	oauthStatusPath:          (*Handler).oauthStatus,
	oauthRefreshPath:         (*Handler).oauthRefresh,
	oauthRevokePath:          (*Handler).oauthRevoke,
	adminOAuthConfigPath:     (*Handler).adminOAuthConfig,
	adminOAuthConfigSavePath: (*Handler).adminOAuthConfigSave,
}

// Config 是 tracker Connector HTTP 域的依赖；Connectors 可以为 nil，此时所有
// 操作返回 503，便于未装配存储的装配测试与降级启动。
type Config struct {
	Connectors        TrackerConnector
	OnOAuthAuthorized func(trackerconnector.OAuthCallbackResult)
}

// Handler 实现 tracker Connector 的成员/管理员 Query/Command 操作。它必须注册
// 在认证中间件之后；操作内部再次断言 principal，避免被裸 Handler 绕过。公开
// OAuth callback 走单独的 OAuthCallback 方法，不经过认证中间件。
type Handler struct{ config Config }

// New 返回一个 tracker Connector Handler。
func New(config Config) *Handler { return &Handler{config: config} }

// Paths 返回本 handler 的完整路由清单，供 bootstrap 顶层 mux 注册。
func (h *Handler) Paths() []string {
	paths := make([]string, 0, len(operationMethods))
	for path := range operationMethods {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths
}

// ServeHTTP 按“方法 + 完整路径”分发。未知路径返回统一信封 404，已知路径的
// 错误方法返回 405 并带 Allow；参数/鉴权/域错误由具体操作分类后写出。
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	method, exists := operationMethods[r.URL.Path]
	if !exists {
		response.Failure(w, r, response.Fault{Status: http.StatusNotFound, Code: "request.not_found", Info: "The requested operation was not found."})
		return
	}
	if r.Method != method {
		w.Header().Set("Allow", method)
		response.Failure(w, r, response.Fault{Status: http.StatusMethodNotAllowed, Code: "request.method_not_allowed", Info: "This operation does not support that HTTP method."})
		return
	}
	h.dispatch(w, r)
}

// dispatch 只处理已通过路径/方法校验的请求；具体操作查 operationHandlers。
func (h *Handler) dispatch(w http.ResponseWriter, r *http.Request) {
	if handler, exists := operationHandlers[r.URL.Path]; exists {
		handler(h, w, r)
	}
}

// principal 读取可信 Principal；platform=true 时要求平台操作员能力。
// 未认证返回 401，成员但无平台能力返回 403。
func (h *Handler) principal(w http.ResponseWriter, r *http.Request, platform bool) (iam.Principal, bool) {
	var principal iam.Principal
	var err error
	if platform {
		principal, err = authz.RequirePlatformOperator(r.Context())
	} else {
		principal, err = authz.Principal(r.Context())
	}
	if err != nil {
		h.authFailure(w, r, err)
		return iam.Principal{}, false
	}
	return principal, true
}

// json 解码唯一 JSON body 并拒绝未知字段；失败统一 400。
func (h *Handler) json(w http.ResponseWriter, r *http.Request, target any) bool {
	if err := decode.JSONBody(r, target, decode.DefaultBodyLimit); err != nil {
		h.invalid(w, r)
		return false
	}
	return true
}

// write 写出成功结果；created 表示新建（201），否则 200。
func (h *Handler) write(w http.ResponseWriter, r *http.Request, value any, err error, created bool) {
	if err != nil {
		h.failure(w, r, err)
		return
	}
	if created {
		response.Created(w, r, value)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) invalid(w http.ResponseWriter, r *http.Request) {
	response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "http.invalid_request", Info: "The request does not match the operation contract."})
}

func (h *Handler) unavailable(w http.ResponseWriter, r *http.Request) {
	response.Failure(w, r, response.Fault{Status: http.StatusServiceUnavailable, Code: "tracker_connector.unavailable", Info: "Tracker connector service is unavailable."})
}

func (h *Handler) authFailure(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, authz.ErrUnauthenticated) {
		response.Failure(w, r, response.Fault{Status: http.StatusUnauthorized, Code: "auth.unauthenticated", Info: "Authentication is required."})
		return
	}
	response.Failure(w, r, response.Fault{Status: http.StatusForbidden, Code: "auth.forbidden", Info: "Access is forbidden."})
}
