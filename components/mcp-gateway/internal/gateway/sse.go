package gateway

import (
	"context"
	"crypto/rand"
	"net/http"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const maxSSESessions = 1024

type sseBinding struct {
	id          string
	scopedTools leaseToolScope
	handler     *mcp.SSEHandler
}

// sseGateway 只保留活跃 GET 的消息路由；每个会话独占 SDK handler，禁止跨绑定复用。
// GET /sse/{id} 返回独立 POST endpoint；断开或一小时到期即删除路由和 SDK 会话。
// session 路径只用于路由，每个 GET/POST 都必须另带有效的绑定 lease。
type sseGateway struct {
	service    *Service
	peerClient *http.Client
	mu         sync.Mutex
	sessions   map[string]sseBinding
	lifetime   time.Duration
	origin     http.CrossOriginProtection
}

func newSSEGateway(service *Service) *sseGateway {
	return &sseGateway{
		service:    service,
		peerClient: service.config.PeerHTTPClient,
		sessions:   map[string]sseBinding{},
		lifetime:   time.Hour,
	}
}

func (g *sseGateway) authorize(w http.ResponseWriter, r *http.Request) (leaseToolScope, bool) {
	// SSE 的 GET 同样建立有权限的长连接，不能按普通只读 GET 跳过 Origin 检查。
	originRequest := r.Clone(r.Context())
	originRequest.Method = http.MethodPost
	scopedTools, leaseOK := g.service.verifyLease(r.PathValue("id"), r.Header.Get("Authorization"))
	if !leaseOK || g.origin.Check(originRequest) != nil {
		writeFault(w, ErrForbidden)
		return leaseToolScope{}, false
	}
	return scopedTools, true
}

func (g *sseGateway) open(w http.ResponseWriter, r *http.Request) {
	if !sseMethod(w, r, http.MethodGet) {
		return
	}
	scopedTools, ok := g.authorize(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	tools, err := g.service.toolsScoped(r.Context(), id, scopedTools)
	if err != nil {
		writeFault(w, err)
		return
	}
	server, err := g.service.serverWithToolsScoped(id, tools, scopedTools)
	if err != nil {
		writeFault(w, err)
		return
	}
	server.AddReceivingMiddleware(g.service.legacyCatalogScoped(server, id, tools, scopedTools))
	handler := mcp.NewSSEHandler(func(*http.Request) *mcp.Server { return server }, nil)
	key := encodeSSESessionRoute(g.service.config.SigningKey, g.service.config.PeerBaseURL, rand.Text())
	if !g.reserve(key, sseBinding{id: id, scopedTools: scopedTools, handler: handler}) {
		http.Error(w, "SSE session limit reached", http.StatusServiceUnavailable)
		return
	}
	defer g.release(key)
	ctx, cancel := context.WithTimeout(r.Context(), g.lifetime)
	defer cancel()
	request := r.Clone(ctx)
	request.URL.Path = "/sse/" + id + "/" + key
	request.URL.RawPath = ""
	handler.ServeHTTP(w, request)
}

func (g *sseGateway) message(w http.ResponseWriter, r *http.Request) {
	if !sseMethod(w, r, http.MethodPost) {
		return
	}
	scopedTools, ok := g.authorize(w, r)
	if !ok {
		return
	}
	sessionToken := r.PathValue("session")
	g.mu.Lock()
	binding, ok := g.sessions[sessionToken]
	g.mu.Unlock()
	if !ok {
		if peerURL, _, valid := decodeSSESessionRoute(g.service.config.SigningKey, sessionToken); valid && peerURL != g.service.config.PeerBaseURL {
			if g.forwardToPeer(w, r, peerURL) {
				return
			}
		}
		http.NotFound(w, r)
		return
	}
	if binding.id != r.PathValue("id") {
		http.NotFound(w, r)
		return
	}
	if !scopedTools.equal(binding.scopedTools) {
		writeFault(w, ErrForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	binding.handler.ServeHTTP(w, r)
}

func (g *sseGateway) reserve(key string, binding sseBinding) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.sessions) >= maxSSESessions {
		return false
	}
	g.sessions[key] = binding
	return true
}

func (g *sseGateway) release(key string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.sessions, key)
}

func sseMethod(w http.ResponseWriter, r *http.Request, method string) bool {
	if r.Method == method {
		return true
	}
	w.Header().Set("Allow", method)
	http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
	return false
}
