package oidcprovider

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/cors"
	"github.com/zitadel/oidc/v3/pkg/op"
)

type browserContext struct {
	binding       string
	principal     identity.Principal
	authenticated bool
	authTime      time.Time
	sessionHash   string
}
type browserContextKey struct{}

func bindingFrom(ctx context.Context) string {
	value, _ := ctx.Value(browserContextKey{}).(browserContext)
	return value.binding
}
func principalFrom(ctx context.Context) (identity.Principal, bool) {
	value, _ := ctx.Value(browserContextKey{}).(browserContext)
	return value.principal, value.authenticated
}

// Provider 持有协议库和持久存储；不创建独立账号或共享客户端会话。
type Provider struct {
	storage  *storage
	protocol *op.Provider
	handler  http.Handler
	sessions *identity.SessionAuthenticator
}

// New 创建已注册客户端的 OP；platformKey 必须稳定，重启后旧授权码和签名仍可校验。
func New(ctx context.Context, config Config, pool *pgxpool.Pool, identities *identity.Service, platformKey []byte) (*Provider, error) {
	if err := config.validate(); err != nil {
		return nil, err
	}
	if pool == nil || identities == nil || len(platformKey) != 32 {
		return nil, errors.New("OIDC requires persistent storage, identity and 32-byte platform key")
	}
	key, err := signingKey(ctx, pool, config.Issuer, platformKey)
	if err != nil {
		return nil, err
	}
	store := &storage{pool: pool, identities: identities, config: config, key: key}
	cryptoKey := sha256.Sum256(append([]byte("fusion-oidc-access-v1\x00"), platformKey...))
	settings := &op.Config{CryptoKey: cryptoKey, CodeMethodS256: true, SupportedScopes: []string{"openid", "profile", "email"}, SupportedClaims: []string{"sub", "name", "email", "platform_role", "nonce", "auth_time"}}
	options := []op.Option{op.WithCORSOptions(&cors.Options{AllowedOrigins: []string{}, AllowedMethods: []string{http.MethodGet, http.MethodPost}})}
	if config.AllowHTTP {
		options = append(options, op.WithAllowInsecure())
	}
	protocol, err := op.NewProvider(settings, store, op.StaticIssuer(config.Issuer), options...)
	if err != nil {
		return nil, err
	}
	return &Provider{storage: store, protocol: protocol, handler: http.StripPrefix("/oidc", protocol), sessions: identity.NewSessionAuthenticator(identities)}, nil
}

func (p *Provider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if len(r.URL.RawQuery) > 16<<10 {
		http.Error(w, "request too large", http.StatusRequestURITooLong)
		return
	}
	binding, err := p.browserBinding(w, r)
	if err != nil {
		http.Error(w, "OIDC unavailable", http.StatusServiceUnavailable)
		return
	}
	principal, ok := p.sessions.AuthenticateRequest(r.Context(), r)
	sessionToken := identity.BrowserSessionCredential(r)
	authTime, timeErr := p.storage.identities.SessionAuthenticationTime(r.Context(), sessionToken)
	browser := browserContext{binding: binding, principal: principal, authenticated: ok && timeErr == nil, authTime: authTime, sessionHash: digest(sessionToken)}
	ctx := context.WithValue(r.Context(), browserContextKey{}, browser)
	r = r.WithContext(ctx)
	if r.URL.Path == "/oidc/resume" {
		p.resume(w, r)
		return
	}
	p.handler.ServeHTTP(w, r)
}

func (p *Provider) browserBinding(w http.ResponseWriter, r *http.Request) (string, error) {
	cookie, err := r.Cookie("fusion_oidc_browser")
	if err == nil && len(cookie.Value) == 43 {
		return digest(cookie.Value), nil
	}
	if r.URL.Path != "/oidc/authorize" {
		return "", nil
	}
	value, err := randomID()
	if err != nil {
		return "", err
	}
	cookie = &http.Cookie{Name: "fusion_oidc_browser", Value: value, Path: "/oidc", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode, MaxAge: 600}
	http.SetCookie(w, cookie)
	return digest(value), nil
}

func (p *Provider) resume(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	id := r.URL.Query().Get("id")
	if len(id) != 43 || strings.ContainsAny(id, "+/=") {
		http.Error(w, "invalid authorization transaction", http.StatusBadRequest)
		return
	}
	request, err := p.storage.requestByID(r.Context(), id)
	if err != nil {
		http.Error(w, "authorization transaction expired or unavailable", http.StatusBadRequest)
		return
	}
	browser, _ := r.Context().Value(browserContextKey{}).(browserContext)
	principal, ok := principalFrom(r.Context())
	if !ok || request.RequireLogin && request.SessionHash == browser.sessionHash {
		http.Redirect(w, r, "/login?next="+url.QueryEscape("/oidc/resume?id="+id), http.StatusFound)
		return
	}
	if err := p.storage.authorize(r.Context(), id, principal.SubjectID); err != nil {
		http.Error(w, "authorization transaction unavailable", http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, "/oidc/authorize/callback?id="+url.QueryEscape(id), http.StatusFound)
}
