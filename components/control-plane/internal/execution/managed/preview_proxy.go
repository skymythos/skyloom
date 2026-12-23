package managed

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
)

const (
	e2bPreviewRoutePrefix = "/internal/e2b-preview/"
	proxyBufferSize       = 32 * 1024
)

type previewRouteCtxKey struct{}

type previewRoute struct {
	client      *e2bclient.Client
	target      e2bclient.EnvdTarget
	upstreamURL *url.URL
	port        int
	restPath    string
}

type proxyBufferPool struct {
	pool sync.Pool
}

func newProxyBufferPool() *proxyBufferPool {
	return &proxyBufferPool{
		pool: sync.Pool{
			New: func() any {
				buf := make([]byte, proxyBufferSize)
				return &buf
			},
		},
	}
}

func (p *proxyBufferPool) Get() []byte {
	return *p.pool.Get().(*[]byte)
}

func (p *proxyBufferPool) Put(b []byte) {
	if cap(b) < proxyBufferSize {
		return
	}
	b = b[:cap(b)]
	p.pool.Put(&b)
}

var sharedProxyBufferPool = newProxyBufferPool()

// PreviewOption configures optional NewPreviewProxy authentication behavior.
type PreviewOption func(*previewConfig)

type previewConfig struct {
	scopedTokenKey []byte
}

// WithPreviewScopedTokenKey enables stateless HMAC-SHA256 verification of Sandbox Gateway
// bearer tokens derived via scope "sandbox-gateway:<sandboxID>".
func WithPreviewScopedTokenKey(key []byte) PreviewOption {
	return func(c *previewConfig) {
		if len(key) > 0 {
			c.scopedTokenKey = append([]byte(nil), key...)
		}
	}
}

// NewPreviewProxy returns an HTTP/WebSocket reverse proxy mounted at /internal/e2b-preview/{clusterID}/{sandboxID}/{port}/{rest...}
// so Sandbox Gateway can forward preview traffic into E2B sandboxes via control-plane stored tokens and data-plane routing.
func NewPreviewProxy(pool *e2bpool.Pool, bearerToken string, opts ...PreviewOption) http.Handler {
	expectedToken := strings.TrimSpace(bearerToken)
	var cfg previewConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	var proxies sync.Map
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if pool == nil {
			http.Error(w, "e2b pool unavailable", http.StatusServiceUnavailable)
			return
		}
		clusterID, fusionSandboxID, sandboxID, port, restPath, ok := parsePreviewPath(r.URL.Path)
		if !ok {
			http.Error(w, "invalid e2b preview path", http.StatusBadRequest)
			return
		}
		if !authorizePreviewRequest(r.Header.Get("Authorization"), expectedToken, cfg.scopedTokenKey, fusionSandboxID, sandboxID) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		client, target, upstreamURL, status, msg := resolvePreviewUpstream(r, pool, clusterID, sandboxID, port)
		if msg != "" {
			http.Error(w, msg, status)
			return
		}
		servePreviewProxy(&proxies, w, r, previewRoute{
			client:      client,
			target:      target,
			upstreamURL: upstreamURL,
			port:        port,
			restPath:    restPath,
		})
	})
}

func resolvePreviewUpstream(
	r *http.Request,
	pool *e2bpool.Pool,
	clusterID, sandboxID string,
	port int,
) (*e2bclient.Client, e2bclient.EnvdTarget, *url.URL, int, string) {
	client, _, err := pool.Client(clusterID)
	if err != nil {
		slog.Warn("e2b preview cluster lookup failed", "cluster_id", clusterID, "error", err)
		return nil, e2bclient.EnvdTarget{}, nil, http.StatusNotFound, "unknown e2b cluster"
	}
	if port == client.EnvdPort() {
		return nil, e2bclient.EnvdTarget{}, nil, http.StatusForbidden, "preview of sandbox control port is forbidden"
	}
	target := pool.ResolveEnvdTarget(r.Context(), clusterID, sandboxID)
	upstreamRaw, err := client.ResolvePortURL(target, port)
	if err != nil {
		slog.Warn("e2b preview upstream resolution failed", "cluster_id", clusterID, "sandbox_id", sandboxID, "port", port, "error", err)
		return nil, e2bclient.EnvdTarget{}, nil, http.StatusBadGateway, "e2b preview upstream unavailable"
	}
	upstreamURL, err := url.Parse(upstreamRaw)
	if err != nil {
		slog.Warn("e2b preview upstream URL parse failed", "cluster_id", clusterID, "error", err)
		return nil, e2bclient.EnvdTarget{}, nil, http.StatusBadGateway, "invalid preview upstream"
	}
	return client, target, upstreamURL, 0, ""
}

func servePreviewProxy(proxies *sync.Map, w http.ResponseWriter, r *http.Request, route previewRoute) {
	proxy := getOrCreatePreviewProxy(proxies, route.client)
	proxy.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), previewRouteCtxKey{}, route)))
}

func getOrCreatePreviewProxy(proxies *sync.Map, client *e2bclient.Client) *httputil.ReverseProxy {
	if cached, ok := proxies.Load(client); ok {
		return cached.(*httputil.ReverseProxy)
	}
	created := newPreviewReverseProxy(client)
	actual, _ := proxies.LoadOrStore(client, created)
	return actual.(*httputil.ReverseProxy)
}

func newPreviewReverseProxy(client *e2bclient.Client) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Transport:     client.DataTransport(),
		FlushInterval: -1,
		BufferPool:    sharedProxyBufferPool,
		Rewrite: func(pr *httputil.ProxyRequest) {
			route, ok := pr.In.Context().Value(previewRouteCtxKey{}).(previewRoute)
			if !ok {
				return
			}
			pr.SetURL(route.upstreamURL)
			pr.Out.URL.Path = route.restPath
			pr.Out.URL.RawPath = ""
			pr.Out.Header.Del("Authorization")
			pr.Out.Header.Del("X-Access-Token")
			pr.Out.Header.Del("e2b-traffic-access-token")
			route.client.ApplyTrafficHeaders(pr.Out, route.target, route.port)
		},
		ErrorHandler: func(rw http.ResponseWriter, req *http.Request, proxyErr error) {
			var sandboxID string
			var port int
			if route, ok := req.Context().Value(previewRouteCtxKey{}).(previewRoute); ok {
				sandboxID = route.target.SandboxID
				port = route.port
			}
			slog.Warn("e2b preview proxy transport error", "sandbox_id", sandboxID, "port", port, "error", proxyErr)
			http.Error(rw, "e2b preview upstream unavailable", http.StatusBadGateway)
		},
	}
}

func authorizePreviewRequest(authHeader, expectedStatic string, scopedKey []byte, fusionSandboxID, e2bSandboxID string) bool {
	if expectedStatic == "" && len(scopedKey) == 0 {
		return false
	}
	if !strings.HasPrefix(authHeader, "Bearer ") {
		return false
	}
	actual := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))
	if expectedStatic != "" && constantTimeEquals(actual, expectedStatic) {
		return true
	}
	return authorizeScopedPreview(actual, scopedKey, fusionSandboxID, e2bSandboxID)
}

func authorizeScopedPreview(actual string, scopedKey []byte, fusionSandboxID, e2bSandboxID string) bool {
	if len(scopedKey) == 0 {
		return false
	}
	for _, id := range []string{fusionSandboxID, e2bSandboxID} {
		if id != "" && constantTimeEquals(actual, previewGatewayHMAC(scopedKey, id)) {
			return true
		}
	}
	return false
}

func previewGatewayHMAC(key []byte, sandboxID string) string {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte("sandbox-gateway:" + sandboxID))
	return hex.EncodeToString(mac.Sum(nil))
}

func authorizedBearer(authHeader, expected string) bool {
	if !strings.HasPrefix(authHeader, "Bearer ") {
		return false
	}
	actual := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))
	return expected != "" && constantTimeEquals(actual, expected)
}

func constantTimeEquals(actual, expected string) bool {
	return len(actual) == len(expected) && subtle.ConstantTimeCompare([]byte(actual), []byte(expected)) == 1
}

func parsePreviewPath(path string) (clusterID, fusionSandboxID, sandboxID string, port int, restPath string, ok bool) {
	if !strings.HasPrefix(path, e2bPreviewRoutePrefix) {
		return "", "", "", 0, "", false
	}
	parts := strings.SplitN(strings.TrimPrefix(path, e2bPreviewRoutePrefix), "/", 4)
	if len(parts) < 3 {
		return "", "", "", 0, "", false
	}
	clusterID = strings.TrimSpace(parts[0])
	rawSandbox := strings.TrimSpace(parts[1])
	fusionSandboxID, sandboxID = rawSandbox, rawSandbox
	if left, right, cut := strings.Cut(rawSandbox, "~"); cut {
		fusionSandboxID, sandboxID = strings.TrimSpace(left), strings.TrimSpace(right)
	}
	parsedPort, validPort := parsePreviewPort(parts[2])
	if !validPathSegment(clusterID) || !validPathSegment(fusionSandboxID) || !validPathSegment(sandboxID) || !validPort {
		return "", "", "", 0, "", false
	}
	restPath = "/"
	if len(parts) == 4 && parts[3] != "" {
		restPath = "/" + parts[3]
	}
	return clusterID, fusionSandboxID, sandboxID, parsedPort, restPath, true
}

func parsePreviewPort(raw string) (int, bool) {
	port, err := strconv.Atoi(strings.TrimSpace(raw))
	return port, err == nil && port >= 1 && port <= 65535
}

func validPathSegment(segment string) bool {
	return segment != "" && segment != "." && segment != ".." && !strings.ContainsAny(segment, "\\ \t\r\n")
}
