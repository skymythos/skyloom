package e2bpool

import (
	"context"
	"sync"
)

// MemoryTemplateRepository is an in-memory TemplateRepository for tests and local runs without Postgres.
type MemoryTemplateRepository struct {
	mu       sync.RWMutex
	releases map[string]TemplateRelease
}

// NewMemoryTemplateRepository constructs an initialized in-memory template release repository.
func NewMemoryTemplateRepository() *MemoryTemplateRepository {
	return &MemoryTemplateRepository{releases: make(map[string]TemplateRelease)}
}

func releaseMapKey(clusterID, logicalKey, imageDigest string) string {
	return clusterID + "\x00" + logicalKey + "\x00" + imageDigest
}

// UpsertRelease writes or updates a template release entry.
func (r *MemoryTemplateRepository) UpsertRelease(ctx context.Context, release TemplateRelease) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.releases[releaseMapKey(release.ClusterID, release.LogicalTemplateKey, release.ImageDigest)] = release
	return nil
}

// GetRelease fetches an exact (clusterID, logicalKey, imageDigest) release record.
func (r *MemoryTemplateRepository) GetRelease(ctx context.Context, clusterID, logicalKey, imageDigest string) (TemplateRelease, bool, error) {
	if err := ctx.Err(); err != nil {
		return TemplateRelease{}, false, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	rel, ok := r.releases[releaseMapKey(clusterID, logicalKey, imageDigest)]
	return rel, ok, nil
}

// FindReadyByKey returns the latest ready release matching (clusterID, logicalKey).
func (r *MemoryTemplateRepository) FindReadyByKey(ctx context.Context, clusterID, logicalKey string) (TemplateRelease, bool, error) {
	if err := ctx.Err(); err != nil {
		return TemplateRelease{}, false, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	var latest TemplateRelease
	found := false
	for _, rel := range r.releases {
		if rel.ClusterID != clusterID || rel.LogicalTemplateKey != logicalKey || rel.State != TemplateReady {
			continue
		}
		if !found || rel.UpdatedAt.After(latest.UpdatedAt) {
			latest = rel
			found = true
		}
	}
	return latest, found, nil
}
