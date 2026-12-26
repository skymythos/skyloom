package gitproxy

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
)

const RoutePrefix = "/internal/managed-git/"

var ErrInvalidSpec = errors.New("gitproxy: invalid lease specification")

type LeaseSpec struct {
	UpstreamRepoURL string
	AuthHeader      string
	AllowPush       bool
	TTL             time.Duration
}

type Config struct {
	InternalBaseURL string
	DefaultTTL      time.Duration
	Policy          mcpendpoint.Policy
	HTTPTransport   http.RoundTripper
	Now             func() time.Time
}

type lease struct {
	target     *url.URL
	authHeader string
	allowPush  bool
	expiresAt  time.Time
}

type Proxy struct {
	cfg       Config
	transport http.RoundTripper
	now       func() time.Time

	mu     sync.RWMutex
	leases map[string]lease
}

func New(cfg Config) *Proxy {
	if cfg.DefaultTTL <= 0 {
		cfg.DefaultTTL = 5 * time.Minute
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	rt := cfg.HTTPTransport
	if rt == nil {
		rt = mcpendpoint.NewSafeHTTPClient(cfg.Policy, 10*time.Minute).Transport
	}
	return &Proxy{
		cfg:       cfg,
		transport: rt,
		now:       nowFn,
		leases:    make(map[string]lease),
	}
}

func (p *Proxy) MintLease(spec LeaseSpec) (string, string, error) {
	parsed, err := url.Parse(strings.TrimSpace(spec.UpstreamRepoURL))
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" || parsed.User != nil {
		return "", "", ErrInvalidSpec
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", "", err
	}
	token := "fgp_" + hex.EncodeToString(raw[:])
	ttl := spec.TTL
	if ttl <= 0 {
		ttl = p.cfg.DefaultTTL
	}
	now := p.now().UTC()
	p.mu.Lock()
	for k, v := range p.leases {
		if now.After(v.expiresAt) {
			delete(p.leases, k)
		}
	}
	p.leases[token] = lease{
		target:     parsed,
		authHeader: strings.TrimSpace(spec.AuthHeader),
		allowPush:  spec.AllowPush,
		expiresAt:  now.Add(ttl),
	}
	p.mu.Unlock()
	repoURL := strings.TrimRight(strings.TrimSpace(p.cfg.InternalBaseURL), "/") + RoutePrefix + token + "/repo.git"
	return token, repoURL, nil
}

func (p *Proxy) Revoke(token string) {
	if p == nil || token == "" {
		return
	}
	p.mu.Lock()
	delete(p.leases, token)
	p.mu.Unlock()
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	token, suffix, ok := parseGitProxyPath(r.URL.Path)
	if !ok {
		http.Error(w, "invalid managed git path", http.StatusBadRequest)
		return
	}
	entry, valid := p.lookup(token)
	if !valid {
		http.Error(w, "unauthorized or expired git lease", http.StatusUnauthorized)
		return
	}
	if !isAllowedGitOperation(r.Method, suffix, r.URL.Query().Get("service"), entry.allowPush) {
		http.Error(w, "git operation forbidden by lease", http.StatusForbidden)
		return
	}
	target := *entry.target
	basePath := strings.TrimRight(target.Path, "/")
	proxy := &httputil.ReverseProxy{
		Transport:     p.transport,
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(&target)
			pr.Out.URL.Path = basePath + suffix
			pr.Out.URL.RawPath = ""
			pr.Out.URL.RawQuery = r.URL.RawQuery
			pr.Out.Header.Del("Authorization")
			if entry.authHeader != "" {
				pr.Out.Header.Set("Authorization", entry.authHeader)
			}
		},
		ErrorHandler: func(rw http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(rw, "managed git upstream unavailable", http.StatusBadGateway)
		},
	}
	proxy.ServeHTTP(w, r)
}

func (p *Proxy) lookup(token string) (lease, bool) {
	p.mu.RLock()
	entry, ok := p.leases[token]
	p.mu.RUnlock()
	if !ok || p.now().UTC().After(entry.expiresAt) {
		return lease{}, false
	}
	return entry, true
}

func parseGitProxyPath(raw string) (string, string, bool) {
	if !strings.HasPrefix(raw, RoutePrefix) {
		return "", "", false
	}
	rest := strings.TrimPrefix(raw, RoutePrefix)
	token, after, ok := strings.Cut(rest, "/")
	if !ok || token == "" || strings.ContainsAny(token, "\\?# ") {
		return "", "", false
	}
	if !strings.HasPrefix(after, "repo.git/") {
		return "", "", false
	}
	return token, "/" + strings.TrimPrefix(after, "repo.git/"), true
}

func isAllowedGitOperation(method, suffix, service string, allowPush bool) bool {
	if suffix == "/info/refs" && method == http.MethodGet {
		if service == "git-upload-pack" {
			return true
		}
		return service == "git-receive-pack" && allowPush
	}
	if suffix == "/git-upload-pack" && method == http.MethodPost {
		return true
	}
	if suffix == "/git-receive-pack" && method == http.MethodPost {
		return allowPush
	}
	return false
}
