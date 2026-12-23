package openapikeyhttp

import (
	"context"
	"errors"
	"net/http"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type rawTokenContextKey struct{}

// WithRawBearer 将当次请求携带的原始 Bearer 明文保存在请求级上下文中，仅供写入屏障二次核验。
func WithRawBearer(ctx context.Context, token string) context.Context {
	return context.WithValue(ctx, rawTokenContextKey{}, token)
}

// RawBearerFromContext 从请求上下文读取原始 Bearer 凭据明文。
func RawBearerFromContext(ctx context.Context) (string, bool) {
	token, ok := ctx.Value(rawTokenContextKey{}).(string)
	return token, ok && token != ""
}

// ExposedRoutes 返回允许使用 OpenAPI Key 调用的全部开放接口及对应的最小 Scope 要求。
var ExposedRoutes = map[string]openapikey.Scope{
	"POST /api/v1/agent-flows/run-create":       openapikey.ScopeAutomationRunsCreate,
	"GET /api/v1/agent-flows/run-receipt":       openapikey.ScopeAutomationRunsCreate,
	"GET /api/v1/cowork/run-get":                openapikey.ScopeAutomationRunsRead,
	"GET /api/v1/cowork/run-list":               openapikey.ScopeAutomationRunsRead,
	"POST /api/v1/knowledge-sync/import":        openapikey.ScopeKnowledgeSyncImport,
	"POST /api/v1/knowledge-base/search":        openapikey.ScopeKnowledgeBasesSearch,
	"GET /api/v1/knowledge-base/list-workspace": openapikey.ScopeKnowledgeBasesSearch,
	"GET /api/v1/knowledge-document/list":       openapikey.ScopeKnowledgeDocumentsRead,
	"GET /api/v1/knowledge-document/get":        openapikey.ScopeKnowledgeDocumentsRead,
	"GET /api/v1/knowledge-document/content":    openapikey.ScopeKnowledgeDocumentsRead,
}

type routePattern struct {
	method        string
	segments      []string
	scope         openapikey.Scope
	fallbackScope openapikey.Scope
}

var exposedRoutePatterns = []routePattern{
	{method: http.MethodPost, segments: []string{"api", "v1", "autopilot", "agents", "{slug}", "sessions"}, scope: openapikey.ScopeAutopilotSessionsInvoke, fallbackScope: openapikey.ScopeAutomationRunsCreate},
	{method: http.MethodPost, segments: []string{"api", "v1", "autopilot", "sessions", "{sessionId}", "events"}, scope: openapikey.ScopeAutopilotSessionsInvoke, fallbackScope: openapikey.ScopeAutomationRunsCreate},
	{method: http.MethodGet, segments: []string{"api", "v1", "autopilot", "sessions", "{sessionId}", "stream"}, scope: openapikey.ScopeAutopilotSessionsRead, fallbackScope: openapikey.ScopeAutomationRunsRead},
	{method: http.MethodGet, segments: []string{"api", "v1", "autopilot", "sessions", "{sessionId}"}, scope: openapikey.ScopeAutopilotSessionsRead, fallbackScope: openapikey.ScopeAutomationRunsRead},
	{method: http.MethodGet, segments: []string{"api", "v1", "autopilot", "sessions"}, scope: openapikey.ScopeAutopilotSessionsRead, fallbackScope: openapikey.ScopeAutomationRunsRead},
	{method: http.MethodPost, segments: []string{"api", "autopilot", "compat", "openai", "v1", "agents", "sessions"}, scope: openapikey.ScopeAutopilotSessionsInvoke},
	{method: http.MethodPost, segments: []string{"api", "autopilot", "compat", "openai", "v1", "agents", "sessions", "{sessionId}"}, scope: openapikey.ScopeAutopilotSessionsInvoke},
	{method: http.MethodGet, segments: []string{"api", "autopilot", "compat", "openai", "v1", "agents", "sessions", "{sessionId}"}, scope: openapikey.ScopeAutopilotSessionsRead},
	{method: http.MethodPost, segments: []string{"api", "autopilot", "compat", "anthropic", "v1", "sessions"}, scope: openapikey.ScopeAutopilotSessionsInvoke},
	{method: http.MethodPost, segments: []string{"api", "autopilot", "compat", "anthropic", "v1", "sessions", "{sessionId}", "events"}, scope: openapikey.ScopeAutopilotSessionsInvoke},
	{method: http.MethodGet, segments: []string{"api", "autopilot", "compat", "anthropic", "v1", "sessions", "{sessionId}", "events", "stream"}, scope: openapikey.ScopeAutopilotSessionsRead},
	{method: http.MethodGet, segments: []string{"api", "autopilot", "compat", "anthropic", "v1", "sessions", "{sessionId}"}, scope: openapikey.ScopeAutopilotSessionsRead},
}

func matchExposedRoute(method, path string) (openapikey.Scope, bool) {
	primary, _, ok := matchExposedRouteScopes(method, path)
	return primary, ok
}

func matchExposedRouteScopes(method, path string) (openapikey.Scope, openapikey.Scope, bool) {
	if scope, ok := ExposedRoutes[method+" "+path]; ok {
		return scope, "", true
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	for _, pat := range exposedRoutePatterns {
		if pat.method == method && matchRouteSegments(pat.segments, parts) {
			return pat.scope, pat.fallbackScope, true
		}
	}
	return "", "", false
}

func matchRouteSegments(pattern, actual []string) bool {
	if len(pattern) != len(actual) {
		return false
	}
	for i, seg := range pattern {
		if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") {
			if strings.TrimSpace(actual[i]) == "" {
				return false
			}
			continue
		}
		if seg != actual[i] {
			return false
		}
	}
	return true
}

// DualAuthMiddleware 对外开放路由的双模鉴权网关：无 Authorization 走浏览器会话，携带 Authorization 则严禁回退会话并强制白名单与 Scope 校验。
func DualAuthMiddleware(svc *openapikey.Service, session func(http.Handler) http.Handler, next http.Handler) http.Handler {
	sessionHandler := session(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		values, hasAuth := r.Header[http.CanonicalHeaderKey("Authorization")]
		if !hasAuth && strings.HasPrefix(r.URL.Path, "/api/autopilot/compat/anthropic/") {
			if rawKey := strings.TrimSpace(r.Header.Get("X-Api-Key")); rawKey != "" {
				values = []string{"Bearer " + rawKey}
				hasAuth = true
			}
		}
		if !hasAuth {
			sessionHandler.ServeHTTP(w, r)
			return
		}
		raw, caller, fault := authenticateBearerRequest(svc, r, values)
		if fault != nil {
			writeAuthFault(w, r, *fault)
			return
		}
		ctx := openapikey.WithCaller(r.Context(), caller)
		ctx = WithRawBearer(ctx, raw)
		ctx = iam.WithPrincipal(ctx, iam.Principal{SubjectID: idempotencyActorID(r.URL.Path, caller)})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func authenticateBearerRequest(svc *openapikey.Service, r *http.Request, values []string) (string, openapikey.Caller, *response.Fault) {
	requiredScope, fallbackScope, exposed := matchExposedRouteScopes(r.Method, r.URL.Path)
	if !exposed {
		return "", openapikey.Caller{}, &response.Fault{Status: http.StatusForbidden, Code: "openapikey.endpoint_not_exposed", Info: "This endpoint does not accept OpenAPI keys."}
	}
	raw, ok := parseBearerHeader(svc, values)
	if !ok {
		return "", openapikey.Caller{}, unauthenticatedFault()
	}
	caller, err := svc.Authenticate(r.Context(), raw)
	if err != nil {
		if errors.Is(err, openapikey.ErrOwnerInactive) {
			return "", openapikey.Caller{}, &response.Fault{Status: http.StatusForbidden, Code: "openapikey.owner_inactive", Info: "OpenAPI key owner is no longer a workspace administrator."}
		}
		return "", openapikey.Caller{}, unauthenticatedFault()
	}
	if !caller.HasScope(requiredScope) && (fallbackScope == "" || !caller.HasScope(fallbackScope)) {
		return "", openapikey.Caller{}, &response.Fault{Status: http.StatusForbidden, Code: "openapikey.insufficient_scope", Info: "OpenAPI key lacks required scope."}
	}
	return raw, caller, nil
}

func parseBearerHeader(svc *openapikey.Service, values []string) (string, bool) {
	if len(values) != 1 || svc == nil {
		return "", false
	}
	scheme, raw, ok := strings.Cut(values[0], " ")
	if !ok || scheme != "Bearer" || strings.TrimSpace(raw) == "" {
		return "", false
	}
	return strings.TrimSpace(raw), true
}

func unauthenticatedFault() *response.Fault {
	return &response.Fault{Status: http.StatusUnauthorized, Code: "auth.unauthenticated", Info: "Authentication is required."}
}

func writeAuthFault(w http.ResponseWriter, r *http.Request, fault response.Fault) {
	if fault.Status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Bearer realm="fusion-openapi"`)
	}
	response.Failure(w, r, fault)
}

func idempotencyActorID(path string, caller openapikey.Caller) string {
	if path == "/api/v1/knowledge-sync/import" && caller.HashScheme == openapikey.HashSchemeLegacyKsk {
		return "knowledge-sync-token:" + caller.KeyID
	}
	return "openapi-key:" + caller.KeyID
}
