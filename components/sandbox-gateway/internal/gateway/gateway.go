// Package gateway owns browser Sandbox access exchange, runtime fencing and
// transparent HTTP/WebSocket proxying. Callers only provide a token sealer and
// a server-to-server route resolver; Sandbox addresses never cross its public
// interface.
package gateway

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	sandboxaccessv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/sandboxaccess/v1"
	sandboxaccesssemantic "github.com/SkyMythos-ai/fusion-harness/contracts/sandboxaccess/v1"
)

const (
	sessionCookie = "fusion_sandbox_access"
	maxTokenBytes = 8 << 10
)

var ErrRouteUnavailable = errors.New("Sandbox application route is unavailable")

type Route struct {
	Upstream          *url.URL
	UpstreamBearer    string
	RuntimeGeneration uint64
}

type Resolver interface {
	Resolve(context.Context, *sandboxaccessv1.SandboxAccessGrant, sandboxaccessv1.SandboxApp) (Route, error)
}

type Config struct {
	Sealer        *sandboxaccesssemantic.Sealer
	Resolver      Resolver
	SecureCookie  bool
	Now           func() time.Time
	FenceInterval time.Duration
	FrameAncestor string
}

type Handler struct {
	sealer         *sandboxaccesssemantic.Sealer
	resolver       Resolver
	secureCookie   bool
	now            func() time.Time
	fenceInterval  time.Duration
	frameAncestor  string
	trustedOrigins []string
	mu             sync.Mutex
	exchanged      map[string]time.Time
	sessions       map[string]browserSession
}

type browserSession struct {
	Grant   *sandboxaccessv1.SandboxAccessGrant
	App     sandboxaccessv1.SandboxApp
	Expires time.Time
}

func New(config Config) (*Handler, error) {
	if config.Sealer == nil || config.Resolver == nil {
		return nil, errors.New("Sandbox Gateway requires a sealer and resolver")
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	if config.FenceInterval <= 0 {
		config.FenceInterval = 2 * time.Second
	}
	frameAncestor, err := normalizeFrameAncestors(config.FrameAncestor)
	if err != nil {
		return nil, err
	}
	return &Handler{sealer: config.Sealer, resolver: config.Resolver, secureCookie: config.SecureCookie, now: config.Now, fenceInterval: config.FenceInterval, frameAncestor: frameAncestor, trustedOrigins: trustedOrigins(frameAncestor), exchanged: make(map[string]time.Time), sessions: make(map[string]browserSession)}, nil
}

func trustedOrigins(frameAncestor string) []string {
	values := make([]string, 0, len(strings.Fields(frameAncestor)))
	for _, value := range strings.Fields(frameAncestor) {
		if value != "'self'" {
			values = append(values, value)
		}
	}
	return values
}

func normalizeFrameAncestors(value string) (string, error) {
	values := strings.Fields(value)
	// code-server hosts its Extension Host and official Agent Webviews in
	// same-origin nested frames. Keep the Gateway origin allowed even when an
	// explicit Console origin allowlist is configured for the outer iframe.
	seen := map[string]struct{}{`'self'`: {}}
	normalized := make([]string, 0, len(values)+1)
	normalized = append(normalized, "'self'")
	for _, value := range values {
		if value != "'self'" {
			parsed, err := url.Parse(value)
			if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
				return "", errors.New("Sandbox Gateway frame ancestors must be 'self' or absolute HTTP(S) origins")
			}
			value = parsed.Scheme + "://" + parsed.Host
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		normalized = append(normalized, value)
	}
	return strings.Join(normalized, " "), nil
}

func (h *Handler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	switch {
	case request.Method == http.MethodGet && request.URL.Path == "/healthz":
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, "{\"status\":\"ok\"}\n")
	case request.Method == http.MethodGet && request.URL.Path == "/_auth":
		h.serveBootstrap(writer)
	case request.Method == http.MethodOptions && (request.URL.Path == "/_session" || strings.HasSuffix(request.URL.Path, renewalSuffix)):
		if !h.allowConsoleOrigin(writer, request) {
			http.Error(writer, "origin not allowed", http.StatusForbidden)
			return
		}
		writer.WriteHeader(http.StatusNoContent)
	case request.Method == http.MethodPost && request.URL.Path == "/_session":
		h.exchange(writer, request)
	case request.Method == http.MethodPost && strings.HasSuffix(request.URL.Path, renewalSuffix):
		h.renew(writer, request)
	default:
		h.proxy(writer, request)
	}
}

func (h *Handler) serveBootstrap(writer http.ResponseWriter) {
	h.securityHeaders(writer.Header())
	writer.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; connect-src 'self'; frame-ancestors "+h.frameAncestor)
	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(writer, `<!doctype html><meta name="referrer" content="no-referrer"><script>
const p=new URLSearchParams(location.hash.slice(1));const token=p.get("token"),app=p.get("app"),target=p.get("target")||"";
history.replaceState(null,"",location.pathname);fetch("/_session",{method:"POST",headers:{"content-type":"application/json"},body:JSON.stringify({token,app,target})}).then(async r=>{if(!r.ok)throw new Error("Sandbox access rejected");return r.json()}).then(v=>location.replace(v.path)).catch(()=>document.body.textContent="Sandbox application unavailable");
</script>`)
}

func (h *Handler) exchange(writer http.ResponseWriter, request *http.Request) {
	h.securityHeaders(writer.Header())
	if !h.allowConsoleOrigin(writer, request) {
		http.Error(writer, "origin not allowed", http.StatusForbidden)
		return
	}
	grant, app, ok := h.decodeSession(writer, request)
	if !ok {
		return
	}
	if !h.markExchanged(grant) {
		http.Error(writer, "invalid session", http.StatusUnauthorized)
		return
	}
	sessionID, err := newBrowserSessionID()
	if err != nil {
		http.Error(writer, "Sandbox access unavailable", http.StatusInternalServerError)
		return
	}
	expires := time.UnixMilli(grant.GetExpiresAtUnixMillis())
	h.mu.Lock()
	h.sessions[sessionID] = browserSession{Grant: grant, App: app, Expires: expires}
	h.mu.Unlock()
	h.writeSession(writer, sessionID, grant, app)
}

func (h *Handler) allowConsoleOrigin(writer http.ResponseWriter, request *http.Request) bool {
	origin := strings.TrimSpace(request.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return false
	}
	requestScheme := "http"
	if request.TLS != nil || strings.EqualFold(request.Header.Get("X-Forwarded-Proto"), "https") {
		requestScheme = "https"
	}
	trusted := origin == requestScheme+"://"+request.Host
	for _, allowed := range h.trustedOrigins {
		trusted = trusted || origin == allowed
	}
	if !trusted {
		return false
	}
	writer.Header().Set("Access-Control-Allow-Origin", origin)
	writer.Header().Set("Access-Control-Allow-Credentials", "true")
	writer.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
	writer.Header().Set("Access-Control-Allow-Headers", "Content-Type")
	writer.Header().Add("Vary", "Origin")
	return true
}

func (h *Handler) markExchanged(grant *sandboxaccessv1.SandboxAccessGrant) bool {
	if grant == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.markExchangedLocked(grant)
}

func (h *Handler) markExchangedLocked(grant *sandboxaccessv1.SandboxAccessGrant) bool {
	now := h.now()
	for id, expiry := range h.exchanged {
		if !now.Before(expiry) {
			delete(h.exchanged, id)
		}
	}
	if _, exists := h.exchanged[grant.GetGrantId()]; exists {
		return false
	}
	h.exchanged[grant.GetGrantId()] = time.UnixMilli(grant.GetExpiresAtUnixMillis())
	return true
}

func (h *Handler) proxy(writer http.ResponseWriter, request *http.Request) {
	h.securityHeaders(writer.Header())
	grant, app, route, ok := h.authorize(request)
	if !ok {
		http.Error(writer, "Sandbox access unavailable", http.StatusUnauthorized)
		return
	}
	if websocketRequested(request) {
		h.proxyWebSocket(writer, request, grant, app, route)
		return
	}
	originalPath := request.URL.Path
	publicHost := request.Host
	proxy := httputil.NewSingleHostReverseProxy(route.Upstream)
	originalDirector := proxy.Director
	proxy.Director = func(upstream *http.Request) {
		originalDirector(upstream)
		upstream.URL.Path = joinPath(route.Upstream.Path, originalPath)
		upstream.Host = route.Upstream.Host
		upstream.Header.Del("Cookie")
		upstream.Header.Del("X-Forwarded-User")
		upstream.Header.Del("X-Fusion-Public-Host")
		if route.UpstreamBearer != "" {
			upstream.Header.Set("Authorization", "Bearer "+route.UpstreamBearer)
		}
		upstream.Header.Set("X-Forwarded-User", grant.GetSubjectId())
		upstream.Header.Set("X-Fusion-Public-Host", publicHost)
	}
	proxy.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, _ error) {
		http.Error(w, "Sandbox application unavailable", http.StatusBadGateway)
	}
	proxy.ServeHTTP(writer, request)
}

func (h *Handler) authorize(request *http.Request) (*sandboxaccessv1.SandboxAccessGrant, sandboxaccessv1.SandboxApp, Route, bool) {
	if request.URL.RawPath != "" {
		return nil, sandboxaccessv1.SandboxApp_SANDBOX_APP_UNSPECIFIED, Route{}, false
	}
	cookie, err := request.Cookie(sessionCookie)
	if err != nil || cookie.Value == "" || len(cookie.Value) != 64 {
		return nil, sandboxaccessv1.SandboxApp_SANDBOX_APP_UNSPECIFIED, Route{}, false
	}
	session, ok := h.currentSession(cookie.Value)
	if !ok || session.Grant == nil {
		return nil, sandboxaccessv1.SandboxApp_SANDBOX_APP_UNSPECIFIED, Route{}, false
	}
	grant := session.Grant
	app, ok := sandboxaccesssemantic.AppFromPath(grant, request.URL.Path)
	if !ok {
		return nil, sandboxaccessv1.SandboxApp_SANDBOX_APP_UNSPECIFIED, Route{}, false
	}
	route, err := h.resolver.Resolve(request.Context(), grant, app)
	if err != nil || route.RuntimeGeneration != grant.GetRuntimeGeneration() || strings.TrimSpace(route.UpstreamBearer) == "" || !validUpstream(route.Upstream) {
		return nil, sandboxaccessv1.SandboxApp_SANDBOX_APP_UNSPECIFIED, Route{}, false
	}
	return grant, app, route, true
}

func newBrowserSessionID() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

func parseApp(value string) (sandboxaccessv1.SandboxApp, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "agent":
		return sandboxaccessv1.SandboxApp_SANDBOX_APP_AGENT, true
	case "terminal":
		return sandboxaccessv1.SandboxApp_SANDBOX_APP_TERMINAL, true
	case "session-terminal":
		return sandboxaccessv1.SandboxApp_SANDBOX_APP_SESSION_TERMINAL, true
	default:
		return sandboxaccessv1.SandboxApp_SANDBOX_APP_UNSPECIFIED, false
	}
}

func validUpstream(upstream *url.URL) bool {
	return upstream != nil && (upstream.Scheme == "http" || upstream.Scheme == "https") && upstream.Host != "" && upstream.User == nil && upstream.RawQuery == "" && upstream.Fragment == ""
}

func joinPath(base, suffix string) string {
	return strings.TrimRight(base, "/") + "/" + strings.TrimLeft(suffix, "/")
}

func websocketRequested(request *http.Request) bool {
	return strings.EqualFold(request.Header.Get("Upgrade"), "websocket") && strings.Contains(strings.ToLower(request.Header.Get("Connection")), "upgrade")
}

func (h *Handler) securityHeaders(header http.Header) {
	header.Set("Cache-Control", "no-store")
	header.Set("Referrer-Policy", "no-referrer")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Content-Security-Policy", "frame-ancestors "+h.frameAncestor)
}
