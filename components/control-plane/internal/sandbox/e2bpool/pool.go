package e2bpool

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
)

const (
	tokenStoreTimeout      = 3 * time.Second
	maxSandboxCacheEntries = 4096
)

type staleTokenCleaner interface {
	DeleteStaleTokens(ctx context.Context, updatedBefore time.Time) error
}

type cachedSandbox struct {
	sandbox   e2bclient.Sandbox
	updatedAt time.Time
}

type registeredCluster struct {
	cfg    ClusterConfig
	client *e2bclient.Client
}

// Pool routes multi-cluster E2B operations (Task, Automation, Skybot) by runtime cluster ID.
type Pool struct {
	mu         sync.RWMutex
	clusters   map[string]registeredCluster
	sandboxes  map[string]cachedSandbox
	tokenStore TokenStore
	now        func() time.Time
}

// SetTokenStore attaches an encrypted persistent TokenStore for surviving control-plane restarts.
func (p *Pool) SetTokenStore(store TokenStore) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tokenStore = store
}

// NewPool creates an E2B cluster pool and registers any initial cluster configurations.
func NewPool(configs ...ClusterConfig) (*Pool, error) {
	p := &Pool{
		clusters:  make(map[string]registeredCluster, len(configs)),
		sandboxes: make(map[string]cachedSandbox),
		now:       time.Now,
	}
	for _, cfg := range configs {
		if err := p.RegisterCluster(cfg); err != nil {
			return nil, err
		}
	}
	return p, nil
}

// RegisterCluster validates cfg and registers or replaces the E2B client for cfg.ClusterID.
func (p *Pool) RegisterCluster(cfg ClusterConfig) error {
	id := strings.TrimSpace(cfg.ClusterID)
	if id == "" {
		return fmt.Errorf("%w: clusterID is required", ErrInvalidConfig)
	}
	cfg.ClusterID = id
	cfg.DefaultTemplate = strings.TrimSpace(cfg.DefaultTemplate)
	if cfg.Role == "" {
		cfg.Role = RoleGeneral
	}
	client, err := e2bclient.NewClient(cfg.ClientConfig)
	if err != nil {
		return fmt.Errorf("%w: cluster %s: %w", ErrInvalidConfig, id, err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.clusters[id] = registeredCluster{cfg: cfg, client: client}
	return nil
}

// UnregisterCluster removes clusterID from the active E2B pool.
func (p *Pool) UnregisterCluster(clusterID string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	delete(p.clusters, strings.TrimSpace(clusterID))
	p.mu.Unlock()
}

// HasCluster reports whether clusterID is mounted in this pool.
func (p *Pool) HasCluster(clusterID string) bool {
	if p == nil {
		return false
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	_, ok := p.clusters[strings.TrimSpace(clusterID)]
	return ok
}

// Client returns the standard E2B client and resolved config for clusterID.
func (p *Pool) Client(clusterID string) (*e2bclient.Client, ClusterConfig, error) {
	if p == nil {
		return nil, ClusterConfig{}, ErrClusterNotFound
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	entry, ok := p.clusters[strings.TrimSpace(clusterID)]
	if !ok {
		return nil, ClusterConfig{}, fmt.Errorf("%w: %s", ErrClusterNotFound, clusterID)
	}
	return entry.client, entry.cfg, nil
}

// ListClusters returns all registered cluster configurations ordered by ClusterID.
func (p *Pool) ListClusters() []ClusterConfig {
	if p == nil {
		return nil
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	ids := make([]string, 0, len(p.clusters))
	for id := range p.clusters {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]ClusterConfig, 0, len(ids))
	for _, id := range ids {
		out = append(out, p.clusters[id].cfg)
	}
	return out
}

func sandboxTokenKey(clusterID, sandboxID string) string {
	return strings.TrimSpace(clusterID) + "\x00" + strings.TrimSpace(sandboxID)
}

// RememberSandbox retains sandbox access tokens (e.g., EnvdAccessToken and TrafficAccessToken)
// in control-plane memory and the optional encrypted TokenStore across restarts without
// overwriting previously captured tokens when a reconnect/get response omits them.
func (p *Pool) RememberSandbox(ctx context.Context, clusterID string, sb e2bclient.Sandbox) {
	if p == nil || strings.TrimSpace(sb.SandboxID) == "" {
		return
	}
	ts := p.hydrateRememberedSandbox(ctx, clusterID, &sb)
	p.storeSandboxInMemory(sandboxTokenKey(clusterID, sb.SandboxID), sb)
	persistSandboxIfTokenPresent(ctx, ts, clusterID, sb)
}

func (p *Pool) hydrateRememberedSandbox(ctx context.Context, clusterID string, sb *e2bclient.Sandbox) TokenStore {
	key := sandboxTokenKey(clusterID, sb.SandboxID)
	p.mu.RLock()
	entry, ok := p.sandboxes[key]
	ts := p.tokenStore
	p.mu.RUnlock()
	existing := entry.sandbox
	if !ok && ts != nil && sandboxMissingAccess(*sb) {
		existing, ok = p.loadPersistedSandbox(ctx, ts, clusterID, sb.SandboxID)
	}
	if ok {
		mergeSandboxAccess(sb, existing)
	}
	return ts
}

func sandboxMissingAccess(sb e2bclient.Sandbox) bool {
	return sb.EnvdAccessToken == "" || sb.TrafficAccessToken == "" || sb.Domain == ""
}

func (p *Pool) nowTime() time.Time {
	if p != nil && p.now != nil {
		return p.now().UTC()
	}
	return time.Now().UTC()
}

func (p *Pool) storeSandboxInMemory(key string, sb e2bclient.Sandbox) {
	now := p.nowTime()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sandboxes == nil {
		p.sandboxes = make(map[string]cachedSandbox)
	}
	p.sandboxes[key] = cachedSandbox{sandbox: sb, updatedAt: now}
}

func persistSandboxIfTokenPresent(ctx context.Context, ts TokenStore, clusterID string, sb e2bclient.Sandbox) {
	if ts == nil || (sb.EnvdAccessToken == "" && sb.TrafficAccessToken == "") {
		return
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), tokenStoreTimeout)
	defer cancel()
	if err := ts.SaveToken(saveCtx, clusterID, sb); err != nil {
		slog.Warn("e2bpool persist sandbox token failed", "cluster_id", clusterID, "sandbox_id", sb.SandboxID, "error", err)
	}
}

func mergeSandboxAccess(dst *e2bclient.Sandbox, src e2bclient.Sandbox) {
	if dst.EnvdAccessToken == "" {
		dst.EnvdAccessToken = src.EnvdAccessToken
	}
	if dst.TrafficAccessToken == "" {
		dst.TrafficAccessToken = src.TrafficAccessToken
	}
	if dst.Domain == "" {
		dst.Domain = src.Domain
	}
}

// ForgetSandbox removes cached and persisted sandbox tokens once a sandbox is deleted.
func (p *Pool) ForgetSandbox(ctx context.Context, clusterID, sandboxID string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	delete(p.sandboxes, sandboxTokenKey(clusterID, sandboxID))
	ts := p.tokenStore
	p.mu.Unlock()
	if ts == nil || strings.TrimSpace(sandboxID) == "" {
		return
	}
	delCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), tokenStoreTimeout)
	defer cancel()
	if err := ts.DeleteToken(delCtx, clusterID, sandboxID); err != nil {
		slog.Warn("e2bpool delete sandbox token failed", "cluster_id", clusterID, "sandbox_id", sandboxID, "error", err)
	}
}

// ResolveEnvdTarget returns an EnvdTarget populated with the cluster's SandboxDomain and any
// remembered or persisted sandbox tokens.
func (p *Pool) ResolveEnvdTarget(ctx context.Context, clusterID, sandboxID string) e2bclient.EnvdTarget {
	target := e2bclient.EnvdTarget{SandboxID: strings.TrimSpace(sandboxID)}
	if p == nil {
		return target
	}
	p.mu.RLock()
	cached, ok := p.sandboxes[sandboxTokenKey(clusterID, sandboxID)]
	entry, hasCluster := p.clusters[strings.TrimSpace(clusterID)]
	ts := p.tokenStore
	p.mu.RUnlock()
	sb := cached.sandbox
	if !ok && ts != nil && target.SandboxID != "" {
		sb, ok = p.loadPersistedSandbox(ctx, ts, clusterID, target.SandboxID)
	}
	if ok {
		target = sb.EnvdTarget("")
	}
	if hasCluster && target.Domain == "" {
		target.Domain = entry.cfg.ClientConfig.SandboxDomain
	}
	return target
}

// PruneStale evicts aged or excess in-memory sandbox tokens and sweeps expired DB rows if supported.
func (p *Pool) PruneStale(ctx context.Context, now time.Time, memoryMaxAge, dbMaxAge time.Duration) {
	if p == nil {
		return
	}
	ts := p.pruneMemoryCache(now.UTC(), memoryMaxAge)
	if dbMaxAge <= 0 || ts == nil {
		return
	}
	cleaner, ok := ts.(staleTokenCleaner)
	if !ok {
		return
	}
	delCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), tokenStoreTimeout)
	defer cancel()
	if err := cleaner.DeleteStaleTokens(delCtx, now.UTC().Add(-dbMaxAge)); err != nil {
		slog.Warn("e2bpool delete stale sandbox tokens failed", "error", err)
	}
}

func (p *Pool) pruneMemoryCache(now time.Time, memoryMaxAge time.Duration) TokenStore {
	p.mu.Lock()
	defer p.mu.Unlock()
	if memoryMaxAge > 0 {
		cutoff := now.Add(-memoryMaxAge)
		for k, entry := range p.sandboxes {
			if entry.updatedAt.Before(cutoff) {
				delete(p.sandboxes, k)
			}
		}
	}
	if len(p.sandboxes) > maxSandboxCacheEntries {
		evictOldestCachedSandboxes(p.sandboxes, len(p.sandboxes)-maxSandboxCacheEntries)
	}
	return p.tokenStore
}

func evictOldestCachedSandboxes(cache map[string]cachedSandbox, excess int) {
	type timedKey struct {
		key       string
		updatedAt time.Time
	}
	items := make([]timedKey, 0, len(cache))
	for k, v := range cache {
		items = append(items, timedKey{key: k, updatedAt: v.updatedAt})
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].updatedAt.Before(items[j].updatedAt)
	})
	for i := range min(excess, len(items)) {
		delete(cache, items[i].key)
	}
}

func (p *Pool) loadPersistedSandbox(ctx context.Context, ts TokenStore, clusterID, sandboxID string) (e2bclient.Sandbox, bool) {
	loadCtx, cancel := context.WithTimeout(ctx, tokenStoreTimeout)
	defer cancel()
	loaded, found, err := ts.LoadToken(loadCtx, clusterID, sandboxID)
	if err != nil {
		slog.Warn("e2bpool load sandbox token failed", "cluster_id", clusterID, "sandbox_id", sandboxID, "error", err)
		return e2bclient.Sandbox{}, false
	}
	if !found {
		return e2bclient.Sandbox{}, false
	}
	p.storeSandboxInMemory(sandboxTokenKey(clusterID, sandboxID), loaded)
	return loaded, true
}
