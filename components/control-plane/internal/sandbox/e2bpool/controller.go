package e2bpool

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
)

const (
	defaultControllerInterval = 30 * time.Second
	defaultOrphanMinAge       = 5 * time.Minute
	defaultPoolCacheMaxAge    = 6 * time.Hour
	defaultTokenDBMaxAge      = 24 * time.Hour
	metaInstallationIDKey     = "fusion.installation_id"
	metaWorkspaceIDKey        = "fusion.workspace_id"
	metaRunIDKey              = "fusion.run_id"
)

// ActiveRunChecker reports whether the Fusion run/task owning an E2B sandbox is still active.
type ActiveRunChecker func(ctx context.Context, workspaceID, runID string) (bool, error)

// CatalogImageSpec describes one published runtime image to pre-sync across E2B clusters.
type CatalogImageSpec struct {
	ClusterID          string
	LogicalTemplateKey string
	ImageRef           string
	ImageDigest        string
}

// ImageSource yields runtime images from control-plane settings for pre-syncing across clusters.
type ImageSource func(ctx context.Context) ([]CatalogImageSpec, error)

// ClusterSource yields dynamic E2B clusters registered in the sandbox catalog.
type ClusterSource func(ctx context.Context) ([]ClusterConfig, error)

// ControllerConfig configures background template reconciliation and orphan E2B sandbox GC.
type ControllerConfig struct {
	Pool              *Pool
	Syncer            *TemplateSyncer
	IsRunActive       ActiveRunChecker
	Images            ImageSource
	Clusters          ClusterSource
	OnClustersChanged func(ctx context.Context, mountedClusterIDs []string)
	InstallationID    string
	Interval          time.Duration
	OrphanMinAge      time.Duration
	Now               func() time.Time
}

// Controller periodically advances async template builds and deletes orphaned E2B sandboxes.
type Controller struct {
	cfg             ControllerConfig
	now             func() time.Time
	mu              sync.Mutex
	reconcileGate   chan struct{}
	dynamicClusters map[string]string
	firstSeen       map[string]time.Time
	stopCh          chan struct{}
	stopOnce        sync.Once
	wg              sync.WaitGroup
}

// NewController validates cfg and builds a background E2B pool reconciler.
func NewController(cfg ControllerConfig) (*Controller, error) {
	if cfg.Pool == nil {
		return nil, fmt.Errorf("%w: pool is required", ErrInvalidConfig)
	}
	if cfg.Interval <= 0 {
		cfg.Interval = defaultControllerInterval
	}
	if cfg.OrphanMinAge <= 0 {
		cfg.OrphanMinAge = defaultOrphanMinAge
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Controller{
		cfg:             cfg,
		now:             nowFn,
		reconcileGate:   make(chan struct{}, 1),
		dynamicClusters: make(map[string]string),
		firstSeen:       make(map[string]time.Time),
		stopCh:          make(chan struct{}),
	}, nil
}

// Start launches the background reconciliation loop until ctx is canceled or Stop is called.
func (c *Controller) Start(ctx context.Context) {
	c.mu.Lock()
	stopCh := c.stopCh
	c.mu.Unlock()
	c.wg.Go(func() {
		c.runReconcilePass(ctx)
		ticker := time.NewTicker(c.cfg.Interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-stopCh:
				return
			case <-ticker.C:
				c.runReconcilePass(ctx)
			}
		}
	})
}

func (c *Controller) runReconcilePass(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	if err := c.ReconcileOnce(ctx); err != nil {
		slog.Warn("e2bpool controller reconcile failed", "error", err)
	}
}

// Stop terminates the background loop and waits for exit.
func (c *Controller) Stop() {
	c.stopOnce.Do(func() { close(c.stopCh) })
	c.wg.Wait()
}

// ReconcileOnce runs a single pass of dynamic cluster sync, catalog image sync, pending template
// reconciliation, and orphan sandbox cleanup.
func (c *Controller) ReconcileOnce(ctx context.Context) error {
	// Keep the cluster snapshot stable through registration, image sync and GC.
	select {
	case <-ctx.Done():
		return ctx.Err()
	case c.reconcileGate <- struct{}{}:
	}
	defer func() { <-c.reconcileGate }()
	if err := ctx.Err(); err != nil {
		return err
	}
	return c.reconcile(ctx)
}

func (c *Controller) reconcile(ctx context.Context) error {
	var firstErr error
	recordErr := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if c.cfg.Clusters != nil {
		recordErr(c.reconcileDynamicClusters(ctx))
	}
	if c.cfg.Images != nil && c.cfg.Syncer != nil {
		recordErr(c.reconcileCatalogImages(ctx))
	}
	if c.cfg.Syncer != nil {
		recordErr(c.cfg.Syncer.ReconcileBuilding(ctx))
	}
	if c.cfg.IsRunActive == nil {
		return firstErr
	}
	for _, cluster := range c.cfg.Pool.ListClusters() {
		recordErr(c.gcClusterOrphans(ctx, cluster.ClusterID))
	}
	c.cfg.Pool.PruneStale(ctx, c.now().UTC(), defaultPoolCacheMaxAge, defaultTokenDBMaxAge)
	return firstErr
}

func (c *Controller) reconcileDynamicClusters(ctx context.Context) error {
	desired, err := c.cfg.Clusters(ctx)
	if err != nil {
		return err
	}
	seen := make(map[string]string, len(desired))
	var firstErr error
	changed := false
	for _, cfg := range desired {
		id := strings.TrimSpace(cfg.ClusterID)
		if id == "" {
			continue
		}
		sig := clusterSyncSignature(cfg)
		if c.dynamicUnchanged(id, sig) {
			seen[id] = sig
			continue
		}
		if rErr := c.cfg.Pool.RegisterCluster(cfg); rErr != nil {
			if firstErr == nil {
				firstErr = rErr
			}
			continue
		}
		seen[id] = sig
		changed = true
	}
	changed = c.pruneStaleDynamicClusters(seen) || changed
	if changed && c.cfg.OnClustersChanged != nil {
		c.notifyMountedClusters(ctx)
	}
	return firstErr
}

func (c *Controller) pruneStaleDynamicClusters(seen map[string]string) bool {
	changed := false
	c.mu.Lock()
	for oldID := range c.dynamicClusters {
		if _, ok := seen[oldID]; !ok {
			c.cfg.Pool.UnregisterCluster(oldID)
			changed = true
		}
	}
	c.dynamicClusters = seen
	c.mu.Unlock()
	return changed
}

func (c *Controller) notifyMountedClusters(ctx context.Context) {
	clusters := c.cfg.Pool.ListClusters()
	mountedIDs := make([]string, 0, len(clusters))
	for _, cl := range clusters {
		mountedIDs = append(mountedIDs, cl.ClusterID)
	}
	c.cfg.OnClustersChanged(ctx, mountedIDs)
}

func (c *Controller) dynamicUnchanged(id, sig string) bool {
	c.mu.Lock()
	prev, ok := c.dynamicClusters[id]
	c.mu.Unlock()
	return ok && prev == sig && c.cfg.Pool.HasCluster(id)
}

func clusterSyncSignature(cfg ClusterConfig) string {
	caps := cfg.ClientConfig.Capabilities
	return strings.Join([]string{
		strings.TrimSpace(cfg.ClientConfig.APIURL),
		strings.TrimSpace(cfg.ClientConfig.APIKey),
		strings.TrimSpace(cfg.ClientConfig.SandboxDomain),
		strings.TrimSpace(cfg.ClientConfig.DataProxyAddr),
		strings.TrimSpace(cfg.ClientConfig.DataScheme),
		strings.TrimSpace(cfg.DefaultTemplate),
		string(cfg.Role),
		fmt.Sprintf("%t:%t:%t:%s",
			caps.SupportsPauseResume,
			caps.SupportsTemplateBuildV2,
			caps.SupportsEgressHeaderInjection,
			strings.TrimSpace(caps.IsolationRuntime),
		),
	}, "|")
}

func (c *Controller) reconcileCatalogImages(ctx context.Context) error {
	specs, err := c.cfg.Images(ctx)
	if err != nil {
		return err
	}
	var firstErr error
	for _, spec := range specs {
		if sErr := c.syncOneCatalogImage(ctx, spec); sErr != nil && firstErr == nil {
			firstErr = sErr
		}
	}
	return firstErr
}

func (c *Controller) syncOneCatalogImage(ctx context.Context, spec CatalogImageSpec) error {
	key := strings.TrimSpace(spec.LogicalTemplateKey)
	digest := strings.TrimSpace(spec.ImageDigest)
	if spec.ClusterID == "" || key == "" || digest == "" {
		return nil
	}
	if rel, ok, err := c.cfg.Syncer.repo.GetRelease(ctx, spec.ClusterID, key, digest); err == nil && ok {
		if rel.State == TemplateReady || rel.State == TemplateBuilding {
			return nil
		}
	}
	syncCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	_, err := c.cfg.Syncer.SyncTemplate(syncCtx, spec.ClusterID, key, digest, e2bclient.TemplateBuildRequest{
		Alias:     key,
		FromImage: spec.ImageRef,
	})
	return err
}

func (c *Controller) gcClusterOrphans(ctx context.Context, clusterID string) error {
	client, _, err := c.cfg.Pool.Client(clusterID)
	if err != nil {
		return err
	}
	sandboxes, err := client.List(ctx, nil)
	if err != nil {
		return err
	}
	now := c.now().UTC()
	seen := make(map[string]struct{}, len(sandboxes))
	var firstErr error
	for _, sb := range sandboxes {
		seen[sandboxTokenKey(clusterID, sb.SandboxID)] = struct{}{}
		if err := c.gcOneSandbox(ctx, client, clusterID, sb, now); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	c.pruneVanishedFirstSeen(clusterID, seen)
	return firstErr
}

func (c *Controller) gcOneSandbox(ctx context.Context, client *e2bclient.Client, clusterID string, sb e2bclient.SandboxInfo, now time.Time) error {
	if !c.matchesManagedSandbox(clusterID, sb, now) {
		return nil
	}
	active, err := c.cfg.IsRunActive(ctx, strings.TrimSpace(sb.Metadata[metaWorkspaceIDKey]), strings.TrimSpace(sb.Metadata[metaRunIDKey]))
	if err != nil || active {
		return err
	}
	if err := client.DeleteIgnoreNotFound(ctx, sb.SandboxID); err != nil {
		return err
	}
	c.cfg.Pool.ForgetSandbox(ctx, clusterID, sb.SandboxID)
	return nil
}

func (c *Controller) matchesManagedSandbox(clusterID string, sb e2bclient.SandboxInfo, now time.Time) bool {
	if sb.State == e2bclient.StateKilling || strings.TrimSpace(sb.Metadata[metaRunIDKey]) == "" {
		return false
	}
	if installID := strings.TrimSpace(c.cfg.InstallationID); installID != "" {
		if strings.TrimSpace(sb.Metadata[metaInstallationIDKey]) != installID {
			return false
		}
	}
	if !sb.StartedAt.IsZero() {
		return now.Sub(sb.StartedAt) >= c.cfg.OrphanMinAge
	}
	return c.observeZeroStartedAtElapsed(clusterID, sb.SandboxID, now)
}

func (c *Controller) observeZeroStartedAtElapsed(clusterID, sandboxID string, now time.Time) bool {
	key := sandboxTokenKey(clusterID, sandboxID)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.firstSeen == nil {
		c.firstSeen = make(map[string]time.Time)
	}
	first, ok := c.firstSeen[key]
	if !ok {
		c.firstSeen[key] = now
		return false
	}
	return now.Sub(first) >= c.cfg.OrphanMinAge
}

func (c *Controller) pruneVanishedFirstSeen(clusterID string, activeKeys map[string]struct{}) {
	prefix := strings.TrimSpace(clusterID) + "\x00"
	c.mu.Lock()
	defer c.mu.Unlock()
	for k := range c.firstSeen {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		if _, ok := activeKeys[k]; !ok {
			delete(c.firstSeen, k)
		}
	}
}
