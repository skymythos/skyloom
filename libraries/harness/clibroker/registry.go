// Package clibroker 为原生命令提供随执行关闭的 HTTP 短租约；不持有供应商凭据。
package clibroker

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"sync"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

const EndpointPrefix = "/internal/v1/agent-cli/"
const maxConnections = 4096

var ErrInvalid = errors.New("invalid CLI broker lease")

type Handler func(context.Context, string, http.ResponseWriter, *http.Request)

type Registry struct {
	base   *url.URL
	mu     sync.RWMutex
	leases map[string]*lease
}

type lease struct {
	ctx        context.Context
	connection string
	token      [32]byte
	handler    Handler
}

func New(baseURL string) (*Registry, error) {
	u, err := url.Parse(baseURL)
	if err != nil || u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, ErrInvalid
	}
	u.Path = strings.TrimRight(u.Path, "/")
	return &Registry{base: u, leases: make(map[string]*lease)}, nil
}

// Open 为本轮每个连接签发独立不可选主体的租约，close 或 ctx 取消后全部失效。
// 同一连接下一轮取得不同 URL/Token；旧命令不会借下一轮的用户身份继续执行。
func (r *Registry) Open(ctx context.Context, connections []agentbotv1.LarkCLIConnection, handler Handler) ([]agentbotv1.LarkCLIConnection, func(), error) {
	if r == nil || ctx == nil || ctx.Err() != nil || handler == nil || len(connections) > 16 {
		return nil, nil, ErrInvalid
	}
	leaseCtx, cancel := context.WithCancel(ctx)
	bound, records, err := r.prepare(leaseCtx, connections, handler)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	r.mu.Lock()
	if len(r.leases)+len(records) > maxConnections {
		r.mu.Unlock()
		cancel()
		return nil, nil, ErrInvalid
	}
	maps.Copy(r.leases, records)
	r.mu.Unlock()
	var once sync.Once
	closeLease := func() {
		once.Do(func() {
			cancel()
			r.mu.Lock()
			defer r.mu.Unlock()
			for key := range records {
				delete(r.leases, key)
			}
		})
	}
	stop := context.AfterFunc(ctx, closeLease)
	return bound, func() { stop(); closeLease() }, nil
}

func (r *Registry) prepare(ctx context.Context, connections []agentbotv1.LarkCLIConnection, handler Handler) ([]agentbotv1.LarkCLIConnection, map[string]*lease, error) {
	bound := make([]agentbotv1.LarkCLIConnection, 0, len(connections))
	records := make(map[string]*lease)
	seen := make(map[string]bool)
	for _, c := range connections {
		if !validConnection(c) || seen[c.ID] {
			return nil, nil, ErrInvalid
		}
		seen[c.ID] = true
		locator, err := randomValue()
		if err != nil {
			return nil, nil, err
		}
		token, err := randomValue()
		if err != nil {
			return nil, nil, err
		}
		u := *r.base
		u.Path += EndpointPrefix + locator
		c.URL = u.String()
		c.Token = token
		c.GrantedScopes = append([]string{}, c.GrantedScopes...)
		bound = append(bound, c)
		records[locator] = &lease{ctx: ctx, connection: c.ID, token: sha256.Sum256([]byte(token)), handler: handler}
	}
	return bound, records, nil
}

func (r *Registry) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	locator, suffix, ok := requestPath(req.URL.Path)
	if !ok || r == nil {
		http.NotFound(w, req)
		return
	}
	scheme, token, ok := strings.Cut(req.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	digest := sha256.Sum256([]byte(token))
	r.mu.RLock()
	value := r.leases[locator]
	r.mu.RUnlock()
	if value == nil || value.ctx.Err() != nil || subtle.ConstantTimeCompare(digest[:], value.token[:]) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	ctx, closeContext := requestContext(req.Context(), value.ctx)
	defer closeContext()
	copy := req.Clone(ctx)
	u := *req.URL
	u.Path = suffix
	u.RawPath = ""
	copy.URL = &u
	value.handler(ctx, value.connection, w, copy)
}

func requestPath(value string) (string, string, bool) {
	if !strings.HasPrefix(value, EndpointPrefix) {
		return "", "", false
	}
	locator, suffix, ok := strings.Cut(strings.TrimPrefix(value, EndpointPrefix), "/")
	return locator, "/" + suffix, ok && locator != "" && suffix != ""
}

func randomValue() (string, error) {
	var value [32]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(value[:]), nil
}

func validConnection(c agentbotv1.LarkCLIConnection) bool {
	return c.ID != "" && c.AppID != "" && c.ExternalSubject != "" && c.ExternalTenantID != "" && (c.Provider == "lark" || c.Provider == "feishu") && c.URL == "" && c.Token == ""
}
func requestContext(parent, execution context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(execution, cancel)
	return ctx, func() { stop(); cancel() }
}
