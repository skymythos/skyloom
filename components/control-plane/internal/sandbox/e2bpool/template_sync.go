package e2bpool

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
)

type pendingBuildEntry struct {
	clusterID  string
	logicalKey string
	digest     string
	ticket     e2bclient.TemplateBuildTicket
}

// TemplateSyncer resolves and materializes per-cluster E2B template IDs backed by cluster_template_releases.
type TemplateSyncer struct {
	pool    *Pool
	repo    TemplateRepository
	now     func() time.Time
	mu      sync.Mutex
	pending map[string]pendingBuildEntry
}

// NewTemplateSyncer creates a TemplateSyncer bound to pool and repo.
func NewTemplateSyncer(pool *Pool, repo TemplateRepository) (*TemplateSyncer, error) {
	if pool == nil || repo == nil {
		return nil, fmt.Errorf("%w: pool and template repository are required", ErrInvalidConfig)
	}
	return &TemplateSyncer{
		pool:    pool,
		repo:    repo,
		now:     time.Now,
		pending: make(map[string]pendingBuildEntry),
	}, nil
}

// RegisterPendingBuild records an asynchronous E2B v2 template build so Controller advances its status.
func (s *TemplateSyncer) RegisterPendingBuild(clusterID, logicalKey, digest string, ticket e2bclient.TemplateBuildTicket) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending == nil {
		s.pending = make(map[string]pendingBuildEntry)
	}
	k := releaseMapKey(clusterID, logicalKey, digest)
	s.pending[k] = pendingBuildEntry{clusterID: clusterID, logicalKey: logicalKey, digest: digest, ticket: ticket}
}

// ReconcileBuilding polls any in-flight E2B v2 template builds once and advances ready/failed states in repo.
func (s *TemplateSyncer) ReconcileBuilding(ctx context.Context) error {
	s.mu.Lock()
	snapshot := maps.Clone(s.pending)
	s.mu.Unlock()
	if len(snapshot) == 0 {
		return nil
	}
	var firstErr error
	for k, entry := range snapshot {
		if err := s.reconcileOneBuild(ctx, k, entry); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (s *TemplateSyncer) reconcileOneBuild(ctx context.Context, key string, entry pendingBuildEntry) error {
	client, _, err := s.pool.Client(entry.clusterID)
	if err != nil {
		return err
	}
	info, err := client.GetTemplateBuildStatus(ctx, entry.ticket)
	if err != nil {
		return err
	}
	switch info.Status {
	case e2bclient.BuildStatusReady:
		rel := TemplateRelease{
			ClusterID:          entry.clusterID,
			LogicalTemplateKey: entry.logicalKey,
			E2BTemplateID:      entry.ticket.TemplateID,
			ImageDigest:        entry.digest,
			State:              TemplateReady,
			UpdatedAt:          s.now().UTC(),
		}
		if err := s.repo.UpsertRelease(ctx, rel); err != nil {
			return err
		}
		s.removePendingBuild(key)
	case e2bclient.BuildStatusError:
		_, _ = s.failRelease(ctx, TemplateRelease{
			ClusterID:          entry.clusterID,
			LogicalTemplateKey: entry.logicalKey,
			E2BTemplateID:      entry.ticket.TemplateID,
			ImageDigest:        entry.digest,
		}, errors.New("template build failed: "+info.Reason))
		s.removePendingBuild(key)
	}
	return nil
}

func (s *TemplateSyncer) removePendingBuild(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.pending, key)
}

// ResolveReadyTemplate finds a ready E2B template ID for (clusterID, logicalKey, imageDigest),
// falling back to the cluster's static pre-created DefaultTemplate (e.g., OpenKruise SandboxSet).
func (s *TemplateSyncer) ResolveReadyTemplate(ctx context.Context, clusterID, logicalKey, imageDigest string) (string, error) {
	_, cfg, err := s.pool.Client(clusterID)
	if err != nil {
		return "", err
	}
	key := strings.TrimSpace(logicalKey)
	digest := strings.TrimSpace(imageDigest)
	if templateID, ok, err := s.lookupReadyTemplate(ctx, cfg.ClusterID, key, digest); err != nil || ok {
		return templateID, err
	}
	if cfg.DefaultTemplate != "" {
		return cfg.DefaultTemplate, nil
	}
	return "", fmt.Errorf("%w: cluster=%s key=%s", ErrTemplateNotReady, cfg.ClusterID, key)
}

// ResolveExplicitTemplate 解析显式指定的逻辑模板与镜像摘要对应的就绪 E2B 模板，未就绪时直接返回错误而不静默回退默认模板。
func (s *TemplateSyncer) ResolveExplicitTemplate(ctx context.Context, clusterID, logicalKey, imageDigest string) (string, error) {
	_, cfg, err := s.pool.Client(clusterID)
	if err != nil {
		return "", err
	}
	key := strings.TrimSpace(logicalKey)
	digest := strings.TrimSpace(imageDigest)
	if key == "" {
		return "", fmt.Errorf("%w: cluster=%s empty template key", ErrTemplateNotReady, cfg.ClusterID)
	}
	rel, ok, err := s.lookupExplicitRelease(ctx, cfg.ClusterID, key, digest)
	if err != nil {
		return "", err
	}
	if ok && rel.State == TemplateReady && strings.TrimSpace(rel.E2BTemplateID) != "" {
		return rel.E2BTemplateID, nil
	}
	return "", fmt.Errorf("%w: cluster=%s key=%s digest=%s", ErrTemplateNotReady, cfg.ClusterID, key, digest)
}

func (s *TemplateSyncer) lookupExplicitRelease(ctx context.Context, clusterID, key, digest string) (TemplateRelease, bool, error) {
	if digest != "" {
		return s.repo.GetRelease(ctx, clusterID, key, digest)
	}
	return s.repo.FindReadyByKey(ctx, clusterID, key)
}

func (s *TemplateSyncer) lookupReadyTemplate(ctx context.Context, clusterID, key, digest string) (string, bool, error) {
	if key == "" {
		return "", false, nil
	}
	if digest != "" {
		rel, ok, err := s.repo.GetRelease(ctx, clusterID, key, digest)
		if err != nil {
			return "", false, err
		}
		if ok && rel.State == TemplateReady && strings.TrimSpace(rel.E2BTemplateID) != "" {
			return rel.E2BTemplateID, true, nil
		}
	}
	rel, ok, err := s.repo.FindReadyByKey(ctx, clusterID, key)
	if err != nil {
		return "", false, err
	}
	if ok && strings.TrimSpace(rel.E2BTemplateID) != "" {
		return rel.E2BTemplateID, true, nil
	}
	return "", false, nil
}

// SyncTemplate builds/publishes an E2B v2 template when supported by the target cluster, or records
// the static SandboxSet/pre-baked template mapping when SupportsTemplateBuildV2 is false.
func (s *TemplateSyncer) SyncTemplate(ctx context.Context, clusterID, logicalKey, imageDigest string, req e2bclient.TemplateBuildRequest) (TemplateRelease, error) {
	client, cfg, err := s.pool.Client(clusterID)
	if err != nil {
		return TemplateRelease{}, err
	}
	key := strings.TrimSpace(logicalKey)
	digest := strings.TrimSpace(imageDigest)
	if key == "" || digest == "" {
		return TemplateRelease{}, fmt.Errorf("%w: logicalKey and imageDigest are required", ErrInvalidConfig)
	}
	if existing, ok, err := s.repo.GetRelease(ctx, cfg.ClusterID, key, digest); err == nil && ok && existing.State == TemplateReady {
		return existing, nil
	}
	if !client.Capabilities().SupportsTemplateBuildV2 {
		return s.recordStaticTemplate(ctx, cfg, key, digest)
	}
	return s.buildRemoteTemplate(ctx, client, cfg.ClusterID, key, digest, req)
}

func (s *TemplateSyncer) recordStaticTemplate(ctx context.Context, cfg ClusterConfig, key, digest string) (TemplateRelease, error) {
	if cfg.DefaultTemplate == "" {
		return TemplateRelease{}, fmt.Errorf("%w: static DefaultTemplate required on cluster %s", ErrTemplateNotReady, cfg.ClusterID)
	}
	rel := TemplateRelease{
		ClusterID:          cfg.ClusterID,
		LogicalTemplateKey: key,
		E2BTemplateID:      cfg.DefaultTemplate,
		ImageDigest:        digest,
		State:              TemplateReady,
		UpdatedAt:          s.now().UTC(),
	}
	if err := s.repo.UpsertRelease(ctx, rel); err != nil {
		return TemplateRelease{}, err
	}
	return rel, nil
}

func (s *TemplateSyncer) buildRemoteTemplate(ctx context.Context, client *e2bclient.Client, clusterID, key, digest string, req e2bclient.TemplateBuildRequest) (TemplateRelease, error) {
	pending := TemplateRelease{
		ClusterID:          clusterID,
		LogicalTemplateKey: key,
		ImageDigest:        digest,
		State:              TemplateBuilding,
		UpdatedAt:          s.now().UTC(),
	}
	if err := s.repo.UpsertRelease(ctx, pending); err != nil {
		return TemplateRelease{}, err
	}
	ticket, err := client.RequestTemplateBuild(ctx, req)
	if err != nil {
		return s.failRelease(ctx, pending, err)
	}
	pending.E2BTemplateID = ticket.TemplateID
	startReq := e2bclient.StartTemplateBuildRequest{
		FromImage: req.FromImage,
		StartCmd:  req.StartCmd,
		ReadyCmd:  req.ReadyCmd,
		Force:     req.Force,
	}
	if err := client.StartTemplateBuild(ctx, ticket, startReq); err != nil {
		return s.failRelease(ctx, pending, err)
	}
	if err := waitTemplateReady(ctx, client, ticket); err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return s.handoffPendingBuild(ctx, pending, ticket, err)
		}
		return s.failRelease(ctx, pending, err)
	}
	ready := TemplateRelease{
		ClusterID:          clusterID,
		LogicalTemplateKey: key,
		E2BTemplateID:      ticket.TemplateID,
		ImageDigest:        digest,
		State:              TemplateReady,
		UpdatedAt:          s.now().UTC(),
	}
	if err := s.repo.UpsertRelease(ctx, ready); err != nil {
		return TemplateRelease{}, err
	}
	return ready, nil
}

func (s *TemplateSyncer) handoffPendingBuild(ctx context.Context, pending TemplateRelease, ticket e2bclient.TemplateBuildTicket, cause error) (TemplateRelease, error) {
	pending.State = TemplateBuilding
	pending.E2BTemplateID = ticket.TemplateID
	pending.UpdatedAt = s.now().UTC()
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = s.repo.UpsertRelease(saveCtx, pending)
	s.RegisterPendingBuild(pending.ClusterID, pending.LogicalTemplateKey, pending.ImageDigest, ticket)
	return pending, fmt.Errorf("%w: %w", ErrTemplateNotReady, cause)
}

func waitTemplateReady(ctx context.Context, client *e2bclient.Client, ticket e2bclient.TemplateBuildTicket) error {
	backoff := 50 * time.Millisecond
	const maxBackoff = 2 * time.Second
	for {
		info, err := client.GetTemplateBuildStatus(ctx, ticket)
		if err != nil {
			return err
		}
		switch info.Status {
		case e2bclient.BuildStatusReady:
			return nil
		case e2bclient.BuildStatusError:
			return errors.New("template build failed: " + info.Reason)
		}
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		backoff = min(backoff*2, maxBackoff)
	}
}

func (s *TemplateSyncer) failRelease(ctx context.Context, rel TemplateRelease, cause error) (TemplateRelease, error) {
	rel.State = TemplateFailed
	rel.LastError = cause.Error()
	rel.UpdatedAt = s.now().UTC()
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = s.repo.UpsertRelease(saveCtx, rel)
	return rel, cause
}
