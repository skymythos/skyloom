package toolchaintest

import (
	"context"
	"maps"
	"sort"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
)

type MemoryRepository struct {
	mu       sync.RWMutex
	releases map[string]toolchain.Release
	profiles map[string]toolchain.SourceProfile
	policies map[string]toolchain.WorkspacePolicy
}

func NewMemoryRepository() *MemoryRepository {
	return &MemoryRepository{
		releases: map[string]toolchain.Release{},
		profiles: map[string]toolchain.SourceProfile{},
		policies: map[string]toolchain.WorkspacePolicy{},
	}
}

func (r *MemoryRepository) GetRelease(_ context.Context, id string) (toolchain.Release, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	v, ok := r.releases[id]
	if !ok {
		return toolchain.Release{}, toolchain.ErrNotFound
	}
	return cloneRelease(v), nil
}

func (r *MemoryRepository) ListReleases(context.Context) ([]toolchain.Release, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]toolchain.Release, 0, len(r.releases))
	for _, v := range r.releases {
		out = append(out, cloneRelease(v))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (r *MemoryRepository) PublishRelease(_ context.Context, v toolchain.Release) (toolchain.Release, error) {
	if v.Validate() != nil {
		return toolchain.Release{}, toolchain.ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.releases[v.ID]; ok {
		return toolchain.Release{}, toolchain.ErrReleaseExists
	}
	r.releases[v.ID] = cloneRelease(v)
	return cloneRelease(v), nil
}

func (r *MemoryRepository) GetSourceProfile(_ context.Context, id string) (toolchain.SourceProfile, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	v, ok := r.profiles[id]
	if !ok {
		return toolchain.SourceProfile{}, toolchain.ErrNotFound
	}
	return cloneProfile(v), nil
}

func (r *MemoryRepository) ListSourceProfiles(context.Context) ([]toolchain.SourceProfile, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]toolchain.SourceProfile, 0, len(r.profiles))
	for _, v := range r.profiles {
		out = append(out, cloneProfile(v))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (r *MemoryRepository) SaveSourceProfile(_ context.Context, v toolchain.SourceProfile, expected uint64) (toolchain.SourceProfile, error) {
	if v.Validate() != nil {
		return toolchain.SourceProfile{}, toolchain.ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	current, ok := r.profiles[v.ID]
	if !revisionMatches(ok, current.Revision, expected) {
		return toolchain.SourceProfile{}, toolchain.ErrRevisionConflict
	}
	v.Revision = expected + 1
	r.profiles[v.ID] = cloneProfile(v)
	return cloneProfile(v), nil
}

func (r *MemoryRepository) GetPolicy(_ context.Context, id string) (toolchain.WorkspacePolicy, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	v, ok := r.policies[id]
	if !ok {
		return toolchain.WorkspacePolicy{}, toolchain.ErrNotFound
	}
	return clonePolicy(v), nil
}

func (r *MemoryRepository) SavePolicy(_ context.Context, v toolchain.WorkspacePolicy, expected uint64) (toolchain.WorkspacePolicy, error) {
	if v.Validate() != nil {
		return toolchain.WorkspacePolicy{}, toolchain.ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.profiles[v.SourceProfileID]; !ok {
		return toolchain.WorkspacePolicy{}, toolchain.ErrInvalid
	}
	for _, id := range v.AllowedReleaseIDs {
		if _, ok := r.releases[id]; !ok {
			return toolchain.WorkspacePolicy{}, toolchain.ErrInvalid
		}
	}
	current, ok := r.policies[v.WorkspaceID]
	if !revisionMatches(ok, current.Revision, expected) {
		return toolchain.WorkspacePolicy{}, toolchain.ErrRevisionConflict
	}
	v.Revision = expected + 1
	r.policies[v.WorkspaceID] = clonePolicy(v)
	return clonePolicy(v), nil
}

func revisionMatches(exists bool, current, expected uint64) bool {
	return !exists && expected == 0 || exists && current == expected
}

func cloneRelease(v toolchain.Release) toolchain.Release {
	v.Activation = maps.Clone(v.Activation)
	return v
}

func cloneProfile(v toolchain.SourceProfile) toolchain.SourceProfile {
	v.Endpoints = maps.Clone(v.Endpoints)
	return v
}

func clonePolicy(v toolchain.WorkspacePolicy) toolchain.WorkspacePolicy {
	v.AllowedReleaseIDs = append([]string(nil), v.AllowedReleaseIDs...)
	v.Defaults = maps.Clone(v.Defaults)
	return v
}

var _ toolchain.Repository = (*MemoryRepository)(nil)
