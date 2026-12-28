package managed

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	managedLLMRoutePrefix = "/internal/managed-llm/"
	defaultModelLeaseTTL  = 2 * time.Hour
	maxUsageScanBuffer    = 256 * 1024
	maxIdleSessionSlots   = 4096
)

// ModelLeaseSpec defines an ephemeral zero-trust proxy lease for an agent turn inside E2B.
type ModelLeaseSpec struct {
	RunKey   string
	Protocol string
	BaseURL  string
	APIKey   string
	TTL      time.Duration
}

// ModelProxyConfig configures the control-plane zero-trust LLM proxy mounted at /internal/managed-llm/.
type ModelProxyConfig struct {
	InternalBaseURL string
	DefaultTTL      time.Duration
	HTTPTransport   http.RoundTripper
	Now             func() time.Time
	ResolveDynamic  func(ctx context.Context, token string) (ModelLeaseSpec, error)
}

type modelLease struct {
	token            string
	runKey           string
	protocol         string
	target           *url.URL
	apiKey           string
	expiresAt        time.Time
	inputTokens      atomic.Uint64
	outputTokens     atomic.Uint64
	cacheReadTokens  atomic.Uint64
	cacheWriteTokens atomic.Uint64
}

type ModelProxy struct {
	cfg        ModelProxyConfig
	mu         sync.RWMutex
	leases     map[string]*modelLease
	slotTokens map[string]string
	grants     map[string][]*modelLease
	transport  http.RoundTripper
	now        func() time.Time
}

// NewModelProxy creates a ModelProxy that proxies /internal/managed-llm/<leaseToken>/... to upstream LLMs.
func NewModelProxy(cfg ModelProxyConfig) *ModelProxy {
	if cfg.DefaultTTL <= 0 {
		cfg.DefaultTTL = defaultModelLeaseTTL
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	rt := cfg.HTTPTransport
	if rt == nil {
		rt = http.DefaultTransport
	}
	return &ModelProxy{
		cfg:        cfg,
		leases:     make(map[string]*modelLease),
		slotTokens: make(map[string]string),
		grants:     make(map[string][]*modelLease),
		transport:  rt,
		now:        nowFn,
	}
}

func (l *modelLease) usage() ModelUsage {
	return ModelUsage{
		InputTokens: l.inputTokens.Load(), OutputTokens: l.outputTokens.Load(),
		CacheReadTokens: l.cacheReadTokens.Load(), CacheWriteTokens: l.cacheWriteTokens.Load(),
	}
}

func (p *ModelProxy) newGrant(spec ModelLeaseSpec, now time.Time) (*modelLease, error) {
	parsed, err := url.Parse(strings.TrimSpace(spec.BaseURL))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, fmt.Errorf("%w: model base URL must be HTTP(S)", ErrInvalidSpec)
	}
	ttl := spec.TTL
	if ttl <= 0 {
		ttl = p.cfg.DefaultTTL
	}
	return &modelLease{
		runKey: strings.TrimSpace(spec.RunKey), protocol: strings.TrimSpace(spec.Protocol),
		target: parsed, apiKey: spec.APIKey, expiresAt: now.Add(ttl),
	}, nil
}

func (p *ModelProxy) leaseURL(token string) string {
	return strings.TrimRight(strings.TrimSpace(p.cfg.InternalBaseURL), "/") + managedLLMRoutePrefix + token
}

// MintLease generates a random fmg_<32hex> token mapped to the real upstream URL and secret API key.
func (p *ModelProxy) MintLease(spec ModelLeaseSpec) (string, string, error) {
	now := p.now().UTC()
	lease, err := p.newGrant(spec, now)
	if err != nil {
		return "", "", err
	}
	token, err := newLeaseToken()
	if err != nil {
		return "", "", err
	}
	lease.token = token
	p.mu.Lock()
	p.sweepExpiredLocked(now)
	p.leases[token] = lease
	p.mu.Unlock()
	return token, p.leaseURL(token), nil
}

func (p *ModelProxy) sweepExpiredLocked(now time.Time) {
	for tok, lease := range p.leases {
		if now.After(lease.expiresAt) {
			delete(p.leases, tok)
		}
	}
	for tok, list := range p.grants {
		kept := list[:0]
		for _, g := range list {
			if !now.After(g.expiresAt) {
				kept = append(kept, g)
			}
		}
		if len(kept) == 0 {
			delete(p.grants, tok)
			continue
		}
		p.grants[tok] = kept
	}
}

// RevokeLease invalidates token immediately and returns accumulated ModelUsage observed through it.
func (p *ModelProxy) RevokeLease(token string) ModelUsage {
	if p == nil || token == "" {
		return ModelUsage{}
	}
	p.mu.Lock()
	lease, ok := p.leases[token]
	delete(p.leases, token)
	p.mu.Unlock()
	if !ok {
		return ModelUsage{}
	}
	return lease.usage()
}

// ServeHTTP handles /internal/managed-llm/{leaseToken}/{rest...} with streaming SSE pass-through.
func (p *ModelProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	leaseToken, restPath, ok := parseManagedLLMPath(r.URL.Path)
	if !ok {
		http.Error(w, "invalid managed llm path", http.StatusBadRequest)
		return
	}
	lease := p.lookupValidLease(r.Context(), leaseToken)
	if lease == nil || !clientCredentialMatches(r, leaseToken) {
		http.Error(w, "unauthorized or expired model lease", http.StatusUnauthorized)
		return
	}
	upstreamCopy := *lease.target
	proxy := &httputil.ReverseProxy{
		Transport:     p.transport,
		FlushInterval: -1,
		BufferPool:    sharedProxyBufferPool,
		Rewrite: func(pr *httputil.ProxyRequest) {
			rewriteManagedLLMRequest(pr, &upstreamCopy, restPath, lease)
		},
		ModifyResponse: func(resp *http.Response) error {
			resp.Body = newUsageCountingBody(resp.Body, lease)
			return nil
		},
		ErrorHandler: func(rw http.ResponseWriter, _ *http.Request, proxyErr error) {
			slog.Warn("managed llm upstream error", "run_key", lease.runKey, "error", proxyErr)
			http.Error(rw, "managed llm upstream unavailable", http.StatusBadGateway)
		},
	}
	proxy.ServeHTTP(w, r)
}

func (p *ModelProxy) lookupValidLease(ctx context.Context, token string) *modelLease {
	now := p.now().UTC()
	p.mu.RLock()
	lease := p.leases[token]
	if lease == nil || now.After(lease.expiresAt) {
		lease = nil
		for _, g := range p.grants[token] {
			if !now.After(g.expiresAt) {
				lease = g
				break
			}
		}
	}
	p.mu.RUnlock()
	if lease != nil {
		return lease
	}
	if strings.HasPrefix(token, "fms_") && p.cfg.ResolveDynamic != nil {
		spec, err := p.cfg.ResolveDynamic(ctx, token)
		if err != nil {
			return nil
		}
		parsed, err := url.Parse(strings.TrimSpace(spec.BaseURL))
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return nil
		}
		return &modelLease{
			token:    token,
			runKey:   strings.TrimSpace(spec.RunKey),
			protocol: strings.TrimSpace(spec.Protocol),
			target:   parsed,
			apiKey:   spec.APIKey,
		}
	}
	return nil
}

func newLeaseToken() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "fmg_" + hex.EncodeToString(raw[:]), nil
}

func parseManagedLLMPath(path string) (token string, rest string, ok bool) {
	if !strings.HasPrefix(path, managedLLMRoutePrefix) {
		return "", "", false
	}
	trimmed := strings.TrimPrefix(path, managedLLMRoutePrefix)
	token, suffix, hasSlash := strings.Cut(trimmed, "/")
	if token == "" || !validPathSegment(token) {
		return "", "", false
	}
	if !hasSlash || suffix == "" {
		return token, "/", true
	}
	return token, "/" + suffix, true
}

func clientCredentialMatches(r *http.Request, expected string) bool {
	if auth := r.Header.Get("Authorization"); auth != "" {
		if !authorizedBearer(auth, expected) {
			return false
		}
	}
	if apiKey := strings.TrimSpace(r.Header.Get("X-Api-Key")); apiKey != "" {
		return len(apiKey) == len(expected) && subtle.ConstantTimeCompare([]byte(apiKey), []byte(expected)) == 1
	}
	return true
}

func rewriteManagedLLMRequest(pr *httputil.ProxyRequest, target *url.URL, restPath string, lease *modelLease) {
	clientSentAPIKeyHeader := strings.TrimSpace(pr.In.Header.Get("X-Api-Key")) != ""
	pr.SetURL(target)
	basePath := strings.TrimRight(target.Path, "/")
	if strings.HasSuffix(basePath, "/v1") && (restPath == "/v1" || strings.HasPrefix(restPath, "/v1/")) {
		basePath = strings.TrimSuffix(basePath, "/v1")
	}
	pr.Out.URL.Path = basePath + restPath
	pr.Out.URL.RawPath = ""
	for _, h := range []string{"Authorization", "X-Api-Key", "Api-Key", "X-Goog-Api-Key"} {
		pr.Out.Header.Del(h)
	}
	if lease.apiKey == "" {
		return
	}
	if strings.Contains(strings.ToLower(lease.protocol), "anthropic") || clientSentAPIKeyHeader {
		pr.Out.Header.Set("x-api-key", lease.apiKey)
		return
	}
	pr.Out.Header.Set("Authorization", "Bearer "+lease.apiKey)
}

type usageCountingBody struct {
	inner         io.ReadCloser
	lease         *modelLease
	pending       []byte
	discardLine   bool
	maxIn         uint64
	maxOut        uint64
	maxCacheRead  uint64
	maxCacheWrite uint64
}

func newUsageCountingBody(inner io.ReadCloser, lease *modelLease) io.ReadCloser {
	return &usageCountingBody{inner: inner, lease: lease}
}

func (u *usageCountingBody) Read(p []byte) (int, error) {
	n, err := u.inner.Read(p)
	if n > 0 {
		u.consumeChunk(p[:n])
	}
	if err == io.EOF {
		u.flushTotals()
	}
	return n, err
}

func (u *usageCountingBody) consumeChunk(chunk []byte) {
	for len(chunk) > 0 {
		if u.discardLine {
			nl := bytes.IndexByte(chunk, '\n')
			if nl < 0 {
				return
			}
			chunk = chunk[nl+1:]
			u.discardLine = false
			continue
		}
		avail := maxUsageScanBuffer - len(u.pending)
		if len(chunk) <= avail {
			u.pending = append(u.pending, chunk...)
			u.consumeCompleteLines()
			return
		}
		nl := bytes.IndexByte(chunk, '\n')
		if nl >= 0 && len(u.pending)+nl < maxUsageScanBuffer {
			u.pending = append(u.pending, chunk[:nl]...)
			line := bytes.TrimSpace(u.pending)
			u.pending = u.pending[:0]
			u.scanJSONLine(line)
			chunk = chunk[nl+1:]
			continue
		}
		u.pending = u.pending[:0]
		if nl >= 0 {
			chunk = chunk[nl+1:]
			continue
		}
		u.discardLine = true
		return
	}
}

func (u *usageCountingBody) flushTotals() {
	if !u.discardLine && len(u.pending) > 0 {
		u.scanJSONLine(u.pending)
	}
	u.pending = nil
	u.discardLine = false
	if u.maxIn > 0 {
		u.lease.inputTokens.Add(u.maxIn)
		u.maxIn = 0
	}
	if u.maxOut > 0 {
		u.lease.outputTokens.Add(u.maxOut)
		u.maxOut = 0
	}
	if u.maxCacheRead > 0 {
		u.lease.cacheReadTokens.Add(u.maxCacheRead)
		u.maxCacheRead = 0
	}
	if u.maxCacheWrite > 0 {
		u.lease.cacheWriteTokens.Add(u.maxCacheWrite)
		u.maxCacheWrite = 0
	}
}

func (u *usageCountingBody) Close() error {
	u.flushTotals()
	return u.inner.Close()
}

func (u *usageCountingBody) consumeCompleteLines() {
	offset := 0
	for {
		idx := bytes.IndexByte(u.pending[offset:], '\n')
		if idx < 0 {
			break
		}
		line := bytes.TrimSpace(u.pending[offset : offset+idx])
		offset += idx + 1
		u.scanJSONLine(line)
	}
	if offset > 0 {
		n := copy(u.pending, u.pending[offset:])
		u.pending = u.pending[:n]
	}
}

type tokenDetails struct {
	CachedTokens uint64 `json:"cached_tokens"`
}

type usageFields struct {
	InputTokens              uint64        `json:"input_tokens"`
	PromptTokens             uint64        `json:"prompt_tokens"`
	OutputTokens             uint64        `json:"output_tokens"`
	CompletionTokens         uint64        `json:"completion_tokens"`
	CacheReadInputTokens     uint64        `json:"cache_read_input_tokens"`
	CacheCreationInputTokens uint64        `json:"cache_creation_input_tokens"`
	PromptTokensDetails      *tokenDetails `json:"prompt_tokens_details"`
	InputTokensDetails       *tokenDetails `json:"input_tokens_details"`
}

func (u *usageCountingBody) scanJSONLine(line []byte) {
	trimmed := bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
	if len(trimmed) < 2 || trimmed[0] != '{' || !bytes.Contains(trimmed, []byte(`"usage"`)) {
		return
	}
	var payload struct {
		Usage   *usageFields `json:"usage"`
		Message *struct {
			Usage *usageFields `json:"usage"`
		} `json:"message"`
		Response *struct {
			Usage *usageFields `json:"usage"`
		} `json:"response"`
	}
	if err := json.Unmarshal(trimmed, &payload); err != nil {
		return
	}
	u.recordUsageFields(payload.Usage)
	if payload.Message != nil {
		u.recordUsageFields(payload.Message.Usage)
	}
	if payload.Response != nil {
		u.recordUsageFields(payload.Response.Usage)
	}
}

func (u *usageCountingBody) recordUsageFields(fields *usageFields) {
	if fields == nil {
		return
	}
	u.maxIn = max(u.maxIn, max(fields.InputTokens, fields.PromptTokens))
	u.maxOut = max(u.maxOut, max(fields.OutputTokens, fields.CompletionTokens))
	cached := fields.CacheReadInputTokens
	if fields.PromptTokensDetails != nil {
		cached = max(cached, fields.PromptTokensDetails.CachedTokens)
	}
	if fields.InputTokensDetails != nil {
		cached = max(cached, fields.InputTokensDetails.CachedTokens)
	}
	u.maxCacheRead = max(u.maxCacheRead, cached)
	u.maxCacheWrite = max(u.maxCacheWrite, fields.CacheCreationInputTokens)
}
