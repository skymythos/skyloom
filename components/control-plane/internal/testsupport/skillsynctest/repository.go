package skillsynctest

import (
	"context"
	"sort"
	"sync"

	skillsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/sync"
)

type MemoryRepository struct {
	mu       sync.RWMutex
	sources  map[string]skillsync.Source
	bindings map[string][]skillsync.Binding
	runs     map[string][]skillsync.SyncRun
}

func NewMemoryRepository() *MemoryRepository {
	return &MemoryRepository{
		sources:  map[string]skillsync.Source{},
		bindings: map[string][]skillsync.Binding{},
		runs:     map[string][]skillsync.SyncRun{},
	}
}

func (r *MemoryRepository) GetSource(_ context.Context, id string) (skillsync.Source, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	value, exists := r.sources[id]
	if !exists {
		return skillsync.Source{}, skillsync.ErrNotFound
	}
	return cloneSource(value), nil
}

func (r *MemoryRepository) ListSources(context.Context) ([]skillsync.Source, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := make([]skillsync.Source, 0, len(r.sources))
	for _, value := range r.sources {
		values = append(values, cloneSource(value))
	}
	sort.Slice(values, func(i, j int) bool { return values[i].ID < values[j].ID })
	return values, nil
}

func (r *MemoryRepository) SaveSource(_ context.Context, value skillsync.Source, expected uint64) (skillsync.Source, error) {
	if err := value.Validate(); err != nil {
		return skillsync.Source{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	current, exists := r.sources[value.ID]
	if !exists && expected != 0 || exists && current.Revision != expected {
		return skillsync.Source{}, skillsync.ErrRevision
	}
	value.Revision = expected + 1
	r.sources[value.ID] = cloneSource(value)
	return cloneSource(value), nil
}

func (r *MemoryRepository) ListBindings(_ context.Context, sourceID string) ([]skillsync.Binding, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]skillsync.Binding(nil), r.bindings[sourceID]...), nil
}

func (r *MemoryRepository) CommitSync(_ context.Context, source skillsync.Source, bindings []skillsync.Binding, run skillsync.SyncRun, expected uint64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	current, exists := r.sources[source.ID]
	if !exists {
		return skillsync.ErrNotFound
	}
	if current.Revision != expected {
		return skillsync.ErrRevision
	}
	source.Revision = expected + 1
	r.sources[source.ID] = cloneSource(source)
	r.bindings[source.ID] = append([]skillsync.Binding(nil), bindings...)
	r.runs[source.ID] = append(r.runs[source.ID], cloneRun(run))
	return nil
}

func (r *MemoryRepository) ListRuns(_ context.Context, sourceID string) ([]skillsync.SyncRun, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := make([]skillsync.SyncRun, len(r.runs[sourceID]))
	for index, run := range r.runs[sourceID] {
		values[index] = cloneRun(run)
	}
	return values, nil
}

func cloneSource(value skillsync.Source) skillsync.Source {
	value.IncludePaths = append([]string(nil), value.IncludePaths...)
	value.ExcludePatterns = append([]string(nil), value.ExcludePatterns...)
	return value
}

func cloneRun(value skillsync.SyncRun) skillsync.SyncRun {
	value.Items = append([]skillsync.SyncItem(nil), value.Items...)
	return value
}

var _ skillsync.Repository = (*MemoryRepository)(nil)
