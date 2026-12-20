package assetlibrarytest

import (
	"context"
	"encoding/json"
	"slices"
	"sort"
	"sync"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
)

type MemoryRepository struct {
	namespaceMu sync.Mutex
	mu          sync.RWMutex
	assets      map[string]assetlibrary.Asset
}

func NewMemoryRepository() *MemoryRepository {
	return &MemoryRepository{assets: map[string]assetlibrary.Asset{}}
}

func (r *MemoryRepository) Create(ctx context.Context, value assetlibrary.Asset) (assetlibrary.Asset, error) {
	if !value.Scope.Valid() || slices.ContainsFunc(value.Releases, func(release assetlibrary.Release) bool { return !release.Scope.Valid() }) {
		return assetlibrary.Asset{}, assetlibrary.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return assetlibrary.Asset{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.assets[value.ID]; exists {
		return assetlibrary.Asset{}, assetlibrary.ErrRevisionConflict
	}
	for _, current := range r.assets {
		if marketplaceNameConflicts(current, value) {
			return assetlibrary.Asset{}, assetlibrary.ErrNameExists
		}
	}
	r.assets[value.ID] = cloneAsset(value)
	return cloneAsset(value), nil
}

func (r *MemoryRepository) Get(ctx context.Context, assetID string) (assetlibrary.Asset, error) {
	if err := ctx.Err(); err != nil {
		return assetlibrary.Asset{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	value, exists := r.assets[assetID]
	if !exists || !value.Scope.Valid() {
		return assetlibrary.Asset{}, assetlibrary.ErrNotFound
	}
	return cloneAsset(value), nil
}

func matchesAssetFilter(value assetlibrary.Asset, filter assetlibrary.ListFilter) bool {
	if value.Status != assetlibrary.StatusActive || value.Scope != filter.Scope {
		return false
	}
	if filter.Kind != "" && value.Kind != filter.Kind {
		return false
	}
	return filter.Scope != assetlibrary.ScopeWorkspace || value.MaintenanceWorkspaceID == filter.WorkspaceID
}

func (r *MemoryRepository) List(ctx context.Context, filter assetlibrary.ListFilter) ([]assetlibrary.Asset, error) {
	if !filter.Scope.Valid() {
		return nil, assetlibrary.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := []assetlibrary.Asset{}
	for _, value := range r.assets {
		if matchesAssetFilter(value, filter) {
			values = append(values, cloneAsset(value))
		}
	}
	sort.Slice(values, func(i, j int) bool {
		if !values[i].UpdatedAt.Equal(values[j].UpdatedAt) {
			return values[i].UpdatedAt.After(values[j].UpdatedAt)
		}
		return values[i].ID < values[j].ID
	})
	return values, nil
}

func (r *MemoryRepository) validateSaveLocked(value assetlibrary.Asset, expectedRevision uint64) error {
	current, exists := r.assets[value.ID]
	if !exists || !current.Scope.Valid() {
		return assetlibrary.ErrNotFound
	}
	if current.Revision != expectedRevision || value.Revision != expectedRevision+1 {
		return assetlibrary.ErrRevisionConflict
	}
	for id, candidate := range r.assets {
		if id != value.ID && marketplaceNameConflicts(candidate, value) {
			return assetlibrary.ErrNameExists
		}
	}
	return nil
}

func (r *MemoryRepository) Save(ctx context.Context, value assetlibrary.Asset, expectedRevision uint64, _ string) (assetlibrary.Asset, error) {
	if !value.Scope.Valid() || slices.ContainsFunc(value.Releases, func(release assetlibrary.Release) bool { return !release.Scope.Valid() }) {
		return assetlibrary.Asset{}, assetlibrary.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return assetlibrary.Asset{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.validateSaveLocked(value, expectedRevision); err != nil {
		return assetlibrary.Asset{}, err
	}
	r.assets[value.ID] = cloneAsset(value)
	return cloneAsset(value), nil
}

func (r *MemoryRepository) WithMCPNamespace(ctx context.Context, apply func(assetlibrary.Repository) (assetlibrary.Asset, error)) (assetlibrary.Asset, error) {
	if err := ctx.Err(); err != nil {
		return assetlibrary.Asset{}, err
	}
	r.namespaceMu.Lock()
	defer r.namespaceMu.Unlock()
	return apply(r)
}

func marketplaceNameConflicts(current, next assetlibrary.Asset) bool {
	if current.Status == assetlibrary.StatusDeleted || current.Kind != next.Kind || current.Name != next.Name {
		return false
	}
	return true
}

func cloneAsset(a assetlibrary.Asset) assetlibrary.Asset {
	a.MaintainerUserIDs = append([]string(nil), a.MaintainerUserIDs...)
	a.Releases = append([]assetlibrary.Release(nil), a.Releases...)
	for index := range a.Releases {
		a.Releases[index].Content = append(json.RawMessage(nil), a.Releases[index].Content...)
	}
	if a.Draft != nil {
		draft := *a.Draft
		draft.Content = append(json.RawMessage(nil), draft.Content...)
		a.Draft = &draft
		a.UpdatedBy = draft.UpdatedBy
	}
	return a
}
