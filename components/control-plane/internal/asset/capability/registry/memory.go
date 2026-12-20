package capabilityregistry

import (
	"context"
	"maps"
	"sort"
	"sync"
)

type Memory struct {
	mu             sync.RWMutex
	capabilities   map[string]*Capability
	systemSettings map[string]SystemSetting
}

func NewMemory() *Memory {
	return &Memory{capabilities: map[string]*Capability{}, systemSettings: map[string]SystemSetting{}}
}

// Load, ListVisible and Store make Memory a deterministic MetadataRepository
// test double. Production composition must use PostgresRepository instead.
func (m *Memory) Load(_ context.Context, id string) (Capability, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	capability := m.capabilities[id]
	if capability == nil {
		return Capability{}, ErrNotFound
	}
	return cloneCapability(capability), nil
}

func (m *Memory) ListVisible(_ context.Context, workspaceID string, kind Kind) ([]Capability, error) {
	if !validCapabilityList(workspaceID, kind) {
		return nil, ErrInvalid
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	result := make([]Capability, 0)
	for _, capability := range m.capabilities {
		if capability.Scope == ScopeWorkspace && capability.WorkspaceID != workspaceID {
			continue
		}
		if !activeCapabilityIdentity(*capability) {
			continue
		}
		if kind != "" && capability.Kind != kind {
			continue
		}
		result = append(result, cloneCapability(capability))
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result, nil
}

func (m *Memory) Store(_ context.Context, capability Capability, expected ExpectedRevisions) error {
	if validateIdentity(capability.Scope, capability.WorkspaceID, capability.Kind, capability.Name) != nil || !activeCapabilityIdentity(capability) {
		return ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	current := m.capabilities[capability.ID]
	for id, existing := range m.capabilities {
		if isConflictingCapabilityName(id, capability, *existing) {
			return ErrNameExists
		}
	}
	if !revisionsMatch(current, expected) {
		return ErrRevisionConflict
	}
	copied := cloneCapability(&capability)
	m.capabilities[capability.ID] = &copied
	return nil
}

func isConflictingCapabilityName(existingID string, candidate, existing Capability) bool {
	return existingID != candidate.ID && !candidate.Deleted && activeCapabilityIdentity(existing) && !existing.Deleted && existing.Kind == candidate.Kind && existing.Name == candidate.Name
}

func revisionsMatch(current *Capability, expected ExpectedRevisions) bool {
	if current == nil {
		return (expected.Draft == nil || *expected.Draft == 0) && (expected.Tag == nil || *expected.Tag == 0)
	}
	currentDraft := draftRevision(current.Draft)
	return (expected.Draft == nil || currentDraft == *expected.Draft) && (expected.Tag == nil || current.TagRevision == *expected.Tag)
}

func (m *Memory) Delete(_ context.Context, id string, expected ExpectedRevisions) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	current := m.capabilities[id]
	if current == nil {
		return ErrNotFound
	}
	currentDraft := draftRevision(current.Draft)
	if (expected.Draft != nil && currentDraft != *expected.Draft) || (expected.Tag != nil && current.TagRevision != *expected.Tag) {
		return ErrRevisionConflict
	}
	if len(current.Releases) != 0 || len(current.Tags) != 0 {
		return ErrRevisionConflict
	}
	delete(m.capabilities, id)
	return nil
}

func cloneCapability(original *Capability) Capability {
	copied := *original
	copied.Tags = make(map[string]string, len(original.Tags))
	maps.Copy(copied.Tags, original.Tags)
	copied.Releases = append([]Release(nil), original.Releases...)
	if original.Draft != nil {
		draft := *original.Draft
		if original.Draft.Blob != nil {
			blob := *original.Draft.Blob
			draft.Blob = &blob
		}
		copied.Draft = &draft
	}
	return copied
}
