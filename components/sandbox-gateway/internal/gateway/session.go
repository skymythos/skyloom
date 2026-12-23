package gateway

import (
	"encoding/json"
	"net/http"
	"time"

	sandboxaccessv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/sandboxaccess/v1"
	sandboxaccesssemantic "github.com/SkyMythos-ai/fusion-harness/contracts/sandboxaccess/v1"
)

const renewalSuffix = "__fusion/session"

func (h *Handler) decodeSession(writer http.ResponseWriter, request *http.Request) (*sandboxaccessv1.SandboxAccessGrant, sandboxaccessv1.SandboxApp, bool) {
	request.Body = http.MaxBytesReader(writer, request.Body, maxTokenBytes)
	var input struct {
		Token  string `json:"token"`
		App    string `json:"app"`
		Target string `json:"target,omitempty"`
	}
	decoder := json.NewDecoder(request.Body)
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil || input.Token == "" {
		http.Error(writer, "invalid session", http.StatusBadRequest)
		return nil, 0, false
	}
	grant, err := h.sealer.Open(input.Token)
	app, ok := parseApp(input.App)
	if err != nil || !ok || !sandboxaccesssemantic.Allows(grant, app) || input.Target != grant.GetTarget() || !sandboxaccesssemantic.ValidAppTarget(app, input.Target) {
		http.Error(writer, "invalid session", http.StatusUnauthorized)
		return nil, 0, false
	}
	return grant, app, true
}

func (h *Handler) writeSession(writer http.ResponseWriter, id string, grant *sandboxaccessv1.SandboxAccessGrant, app sandboxaccessv1.SandboxApp) {
	path := sandboxaccesssemantic.GrantedPath(grant, app)
	expires := time.UnixMilli(grant.GetExpiresAtUnixMillis())
	cookie := &http.Cookie{Name: sessionCookie, Value: id, Path: path, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode, Expires: expires}
	// Local HTTP development uses the explicitly configured transport policy.
	cookie.Secure = h.secureCookie
	http.SetCookie(writer, cookie)
	writer.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(writer).Encode(map[string]string{"path": path, "expiresAt": expires.UTC().Format(time.RFC3339Nano)})
}

// Renew requires a fresh signed capability and preserves the opaque browser
// session so established IDE sockets can use its new deadline.
func (h *Handler) renew(writer http.ResponseWriter, request *http.Request) {
	h.securityHeaders(writer.Header())
	if !h.allowConsoleOrigin(writer, request) {
		http.Error(writer, "origin not allowed", http.StatusForbidden)
		return
	}
	grant, app, ok := h.decodeSession(writer, request)
	if !ok {
		return
	}
	if app != sandboxaccessv1.SandboxApp_SANDBOX_APP_AGENT || request.URL.RawPath != "" || request.URL.Path != sandboxaccesssemantic.GrantedPath(grant, app)+renewalSuffix {
		http.Error(writer, "session scope changed", http.StatusForbidden)
		return
	}
	id, status := h.authorizeRenewal(request, grant, app)
	if status != http.StatusOK {
		http.Error(writer, "Sandbox access unavailable", status)
		return
	}
	if !h.renewSession(id, grant, app) {
		http.Error(writer, "session expired or grant consumed", http.StatusUnauthorized)
		return
	}
	h.writeSession(writer, id, grant, app)
}

func (h *Handler) authorizeRenewal(request *http.Request, grant *sandboxaccessv1.SandboxAccessGrant, app sandboxaccessv1.SandboxApp) (string, int) {
	cookie, err := request.Cookie(sessionCookie)
	if err != nil {
		return "", http.StatusUnauthorized
	}
	current, ok := h.currentSession(cookie.Value)
	if !ok {
		return "", http.StatusUnauthorized
	}
	if !sameSessionScope(current.Grant, grant) || current.App != app {
		return "", http.StatusForbidden
	}
	route, err := h.resolver.Resolve(request.Context(), grant, app)
	if err != nil || !renewalRouteAvailable(route, grant) {
		return "", http.StatusForbidden
	}
	return cookie.Value, http.StatusOK
}

func renewalRouteAvailable(route Route, grant *sandboxaccessv1.SandboxAccessGrant) bool {
	return route.RuntimeGeneration == grant.GetRuntimeGeneration() && validUpstream(route.Upstream) && route.UpstreamBearer != ""
}

func sameSessionScope(left, right *sandboxaccessv1.SandboxAccessGrant) bool {
	return left != nil && right != nil && left.GetSubjectId() == right.GetSubjectId() && left.GetWorkspaceId() == right.GetWorkspaceId() && left.GetTaskId() == right.GetTaskId() && left.GetRuntimeGeneration() == right.GetRuntimeGeneration() && left.GetTarget() == right.GetTarget()
}

func (h *Handler) currentSession(id string) (browserSession, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	session, ok := h.sessions[id]
	if ok && !h.now().Before(session.Expires) {
		delete(h.sessions, id)
		ok = false
	}
	return session, ok
}

func (h *Handler) renewSession(id string, grant *sandboxaccessv1.SandboxAccessGrant, app sandboxaccessv1.SandboxApp) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	current, ok := h.sessions[id]
	if !ok || !h.now().Before(current.Expires) || !h.now().Before(time.UnixMilli(grant.GetExpiresAtUnixMillis())) || !sameSessionScope(current.Grant, grant) || current.App != app || !h.markExchangedLocked(grant) {
		return false
	}
	h.sessions[id] = browserSession{Grant: grant, App: app, Expires: time.UnixMilli(grant.GetExpiresAtUnixMillis())}
	return true
}
