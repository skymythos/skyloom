package skillworkspacetest

import (
	"context"
	"sort"
	"sync"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
)

type MemoryRepository struct {
	mu     sync.RWMutex
	drafts map[string]skillworkspace.Draft
}

func NewMemoryRepository() *MemoryRepository {
	return &MemoryRepository{drafts: map[string]skillworkspace.Draft{}}
}

func (r *MemoryRepository) List(_ context.Context, workspaceID string) ([]skillworkspace.Draft, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := make([]skillworkspace.Draft, 0, len(r.drafts))
	for _, value := range r.drafts {
		if value.Scope == "workspace_private" && value.WorkspaceID != workspaceID {
			continue
		}
		values = append(values, cloneDraft(value))
	}
	sort.Slice(values, func(i, j int) bool { return values[i].ID < values[j].ID })
	return values, nil
}

func (r *MemoryRepository) Load(_ context.Context, id string) (skillworkspace.Draft, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	value, ok := r.drafts[id]
	if !ok {
		return skillworkspace.Draft{}, skillworkspace.ErrNotFound
	}
	return cloneDraft(value), nil
}

func (r *MemoryRepository) Store(_ context.Context, value skillworkspace.Draft, expected uint64) (skillworkspace.Draft, error) {
	if !activeDraftIdentity(value) {
		return skillworkspace.Draft{}, skillworkspace.ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	current, exists := r.drafts[value.ID]
	if !exists && expected != 0 || exists && current.Revision != expected {
		return skillworkspace.Draft{}, skillworkspace.ErrRevisionConflict
	}
	value.Revision = expected + 1
	r.drafts[value.ID] = cloneDraft(value)
	return cloneDraft(value), nil
}

func (r *MemoryRepository) StoreWith(_ context.Context, value skillworkspace.Draft, expected uint64, syncFn func(skillworkspace.Draft) error) (skillworkspace.Draft, error) {
	if !activeDraftIdentity(value) {
		return skillworkspace.Draft{}, skillworkspace.ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	current, exists := r.drafts[value.ID]
	if !exists && expected != 0 || exists && current.Revision != expected {
		return skillworkspace.Draft{}, skillworkspace.ErrRevisionConflict
	}
	value.Revision = expected + 1
	if err := syncFn(cloneDraft(value)); err != nil {
		return skillworkspace.Draft{}, err
	}
	r.drafts[value.ID] = cloneDraft(value)
	return cloneDraft(value), nil
}

func (r *MemoryRepository) Delete(_ context.Context, id string, expected uint64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	current, exists := r.drafts[id]
	if !exists {
		return skillworkspace.ErrNotFound
	}
	if current.Revision != expected {
		return skillworkspace.ErrRevisionConflict
	}
	delete(r.drafts, id)
	return nil
}

func (r *MemoryRepository) DeleteWith(_ context.Context, id string, expected uint64, remove func(skillworkspace.Draft) error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	value, exists := r.drafts[id]
	if !exists {
		return skillworkspace.ErrNotFound
	}
	if value.Revision != expected {
		return skillworkspace.ErrRevisionConflict
	}
	if err := remove(cloneDraft(value)); err != nil {
		return err
	}
	delete(r.drafts, id)
	return nil
}

func (r *MemoryRepository) PutRaw(value skillworkspace.Draft) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.drafts[value.ID] = cloneDraft(value)
}

func CloneDraft(value skillworkspace.Draft) skillworkspace.Draft { return cloneDraft(value) }

func activeDraftIdentity(value skillworkspace.Draft) bool {
	return (value.Scope == capabilityregistry.ScopePublic || value.Scope == capabilityregistry.ScopeWorkspace) && capabilityregistry.ValidCapabilityID(value.ID)
}

func cloneDraft(value skillworkspace.Draft) skillworkspace.Draft {
	sourceFiles := value.Files
	value.Files = make([]skillworkspace.File, len(sourceFiles))
	for index, file := range sourceFiles {
		value.Files[index] = file
		value.Files[index].Data = append([]byte(nil), file.Data...)
	}
	if value.UploadEvidence != nil {
		copy := *value.UploadEvidence
		value.UploadEvidence = &copy
	}
	if value.Validation != nil {
		copy := *value.Validation
		copy.Errors = append([]string(nil), value.Validation.Errors...)
		copy.Warnings = append([]string(nil), value.Validation.Warnings...)
		value.Validation = &copy
	}
	return value
}

var _ skillworkspace.Repository = (*MemoryRepository)(nil)
