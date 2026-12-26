package runtimeext

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	mcpgatewayv1 "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	cliapi "github.com/SkyMythos-ai/fusion-harness/libraries/im/larkcli"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins/lark/cliproxy"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
)

const (
	managedUATSentinel = "fusion-managed-user-token"
	managedTATSentinel = "fusion-managed-bot-token"
	proxyNonceHeader   = "X-Fusion-Cliproxy-Nonce"
	fileBridgeMaxBytes = 16 << 20
)

type CallContext struct {
	Mode                  string
	IdentityMode          string
	Provider              string
	AppID                 string
	AppUserScopes         []string
	AppTenantScopes       []string
	AppScopesIntrospected bool
	WorkspaceID           string
	OwnerUserID           string
	Shared                bool
	GroupChatID           string
	BoundExternalChatID   string
	ExternalTenantID      string
	SelectedConnectionID  string
	UserAccessToken       string
	TenantAccessToken     string
	GrantedScopes         []string
	Connections           []mcpgatewayv1.BuiltinLarkConnectionSummary
	AllowedTools          []string
	DeniedTools           []string
	HasAllowedToolsFilter bool
	AuthorizationGuidance string
	FileBridgeURL         string
	FileBridgeToken       string
	RequestNonce          string
	MissingScopes         []string
	AuthRequiredReason    string
	Caller                *mcpgatewayv1.LarkCallerIdentity
}

func (c CallContext) IsBotIdentity() bool {
	return c.IdentityMode == mcpgatewayv1.LarkIdentityBot
}

type callContextKey struct{}

func WithCallContext(ctx context.Context, callCtx CallContext) context.Context {
	return context.WithValue(ctx, callContextKey{}, callCtx)
}

func CallContextFromContext(ctx context.Context) (CallContext, bool) {
	if ctx == nil {
		return CallContext{}, false
	}
	v, ok := ctx.Value(callContextKey{}).(CallContext)
	return v, ok
}

type LoopbackProxy struct {
	server   *http.Server
	listener net.Listener
	addr     string
	client   *cliproxy.Client
	grants   sync.Map
}

func StartLoopbackProxy(ctx context.Context, httpTransport http.RoundTripper) (*LoopbackProxy, error) {
	if ctx == nil {
		return nil, context.Canceled
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	p := &LoopbackProxy{
		listener: ln,
		addr:     ln.Addr().String(),
		client:   cliproxy.NewClient(httpTransport),
	}
	p.server = &http.Server{
		Handler:           http.HandlerFunc(p.handle),
		ReadHeaderTimeout: 5 * time.Second,
	}
	group := safego.NewGroup(ctx, 1)
	group.Go("lark-mcp-loopback-proxy", func(context.Context) error {
		return p.server.Serve(ln)
	})
	return p, nil
}

func (p *LoopbackProxy) Close(ctx context.Context) error {
	if p == nil || p.server == nil {
		return nil
	}
	shutdownCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return p.server.Shutdown(shutdownCtx)
}

func (p *LoopbackProxy) RegisterRequest(access cliapi.Access) (string, func(), error) {
	var raw [24]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", nil, err
	}
	nonce := hex.EncodeToString(raw[:])
	p.grants.Store(nonce, access)
	return nonce, func() {
		p.grants.Delete(nonce)
	}, nil
}

func (p *LoopbackProxy) Addr() string {
	if p == nil {
		return ""
	}
	return p.addr
}

func (p *LoopbackProxy) handle(w http.ResponseWriter, r *http.Request) {
	access, ok := p.authorizeRequest(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if r.URL == nil || !strings.HasPrefix(r.URL.Path, "/open-apis/") {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	body, err := safeio.ReadAllLimit(r.Body, cliproxy.MaxBody)
	if err != nil {
		http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		return
	}
	resp, status, msg := forwardAuthorizedOpenAPI(r.Context(), p.client, access, r, body)
	if status != 0 {
		http.Error(w, msg, status)
		return
	}
	writeCliproxyResponse(w, resp)
}

func (p *LoopbackProxy) authorizeRequest(r *http.Request) (cliapi.Access, bool) {
	nonce := strings.TrimSpace(r.Header.Get(proxyNonceHeader))
	if nonce == "" {
		return cliapi.Access{}, false
	}
	rawAccess, ok := p.grants.Load(nonce)
	if !ok {
		return cliapi.Access{}, false
	}
	access, ok := rawAccess.(cliapi.Access)
	return access, ok
}

func forwardAuthorizedOpenAPI(ctx context.Context, client *cliproxy.Client, access cliapi.Access, r *http.Request, body []byte) (cliproxy.Response, int, string) {
	// #nosec G704 -- 仅向固定官方域名 https://open.feishu.cn 的 /open-apis/ 路径转发经单次 nonce 鉴权的请求。
	forwarded, err := http.NewRequestWithContext(ctx, r.Method, "https://open.feishu.cn"+r.URL.RequestURI(), strings.NewReader(string(body)))
	if err != nil {
		return cliproxy.Response{}, http.StatusBadRequest, "bad request"
	}
	for _, key := range []string{"Content-Type", "Accept", "Content-Disposition"} {
		if value := r.Header.Get(key); value != "" {
			forwarded.Header.Set(key, value)
		}
	}
	resp, err := client.Do(ctx, access, forwarded)
	if err != nil {
		if errors.Is(err, cliproxy.ErrForbidden) {
			return cliproxy.Response{}, http.StatusForbidden, "forbidden"
		}
		return cliproxy.Response{}, http.StatusBadGateway, "upstream unavailable"
	}
	return resp, 0, ""
}

func writeCliproxyResponse(w http.ResponseWriter, resp cliproxy.Response) {
	for key, values := range resp.Header {
		for _, v := range values {
			w.Header().Add(key, v)
		}
	}
	w.WriteHeader(resp.Status)
	_, _ = io.Copy(w, strings.NewReader(string(resp.Body)))
}
