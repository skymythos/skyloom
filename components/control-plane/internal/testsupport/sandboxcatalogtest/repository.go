package sandboxcatalogtest

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"sync"

	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
)

var idPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

type MemoryRepository struct {
	mu           sync.RWMutex
	definitions  map[string]sandboxcatalog.ProviderDefinition
	instances    map[string]sandboxcatalog.ProviderInstance
	templates    map[sandboxcatalog.TemplateRef]sandboxcatalog.TemplateRelease
	policies     map[string]sandboxcatalog.WorkspacePolicy
	reservations map[string]sandboxcatalog.ResourceReservation
}

func NewMemoryRepository() *MemoryRepository {
	return &MemoryRepository{
		definitions:  map[string]sandboxcatalog.ProviderDefinition{},
		instances:    map[string]sandboxcatalog.ProviderInstance{},
		templates:    map[sandboxcatalog.TemplateRef]sandboxcatalog.TemplateRelease{},
		policies:     map[string]sandboxcatalog.WorkspacePolicy{},
		reservations: map[string]sandboxcatalog.ResourceReservation{},
	}
}

func (r *MemoryRepository) GetDefinition(_ context.Context, id string) (sandboxcatalog.ProviderDefinition, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	value, ok := r.definitions[id]
	if !ok {
		return sandboxcatalog.ProviderDefinition{}, sandboxcatalog.ErrNotFound
	}
	return cloneDefinition(value), nil
}

func (r *MemoryRepository) ListDefinitions(context.Context) ([]sandboxcatalog.ProviderDefinition, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := make([]sandboxcatalog.ProviderDefinition, 0, len(r.definitions))
	for _, value := range r.definitions {
		values = append(values, cloneDefinition(value))
	}
	sort.Slice(values, func(i, j int) bool { return values[i].ID < values[j].ID })
	return values, nil
}

func (r *MemoryRepository) SaveDefinition(_ context.Context, value sandboxcatalog.ProviderDefinition, expected uint64) (sandboxcatalog.ProviderDefinition, error) {
	if value.Validate() != nil {
		return sandboxcatalog.ProviderDefinition{}, sandboxcatalog.ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	current, ok := r.definitions[value.ID]
	if !revisionMatches(ok, current.Revision, expected) {
		return sandboxcatalog.ProviderDefinition{}, sandboxcatalog.ErrRevisionConflict
	}
	value.Revision = expected + 1
	r.definitions[value.ID] = cloneDefinition(value)
	return cloneDefinition(value), nil
}

func (r *MemoryRepository) GetInstance(_ context.Context, id string) (sandboxcatalog.ProviderInstance, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	value, ok := r.instances[id]
	if !ok {
		return sandboxcatalog.ProviderInstance{}, sandboxcatalog.ErrNotFound
	}
	return cloneInstance(value), nil
}

func (r *MemoryRepository) ListInstances(context.Context) ([]sandboxcatalog.ProviderInstance, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := make([]sandboxcatalog.ProviderInstance, 0, len(r.instances))
	for _, value := range r.instances {
		values = append(values, cloneInstance(value))
	}
	sort.Slice(values, func(i, j int) bool { return values[i].ID < values[j].ID })
	return values, nil
}

func (r *MemoryRepository) SaveInstance(_ context.Context, value sandboxcatalog.ProviderInstance, expected uint64) (sandboxcatalog.ProviderInstance, error) {
	if !validConnectionStatus(value.ConnectionStatus) {
		value.ConnectionStatus = sandboxcatalog.ConnectionUnknown
	}
	if value.Validate() != nil {
		return sandboxcatalog.ProviderInstance{}, sandboxcatalog.ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.definitions[value.ProviderID]; !ok {
		return sandboxcatalog.ProviderInstance{}, sandboxcatalog.ErrInvalid
	}
	current, ok := r.instances[value.ID]
	if !revisionMatches(ok, current.Revision, expected) {
		return sandboxcatalog.ProviderInstance{}, sandboxcatalog.ErrRevisionConflict
	}
	value.Revision = expected + 1
	r.instances[value.ID] = cloneInstance(value)
	return cloneInstance(value), nil
}

func (r *MemoryRepository) GetTemplate(_ context.Context, ref sandboxcatalog.TemplateRef) (sandboxcatalog.TemplateRelease, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	value, ok := r.templates[ref]
	if !ok {
		return sandboxcatalog.TemplateRelease{}, sandboxcatalog.ErrNotFound
	}
	return cloneTemplate(value), nil
}

func (r *MemoryRepository) PublishTemplate(_ context.Context, value sandboxcatalog.TemplateRelease) (sandboxcatalog.TemplateRelease, error) {
	if value.Validate() != nil {
		return sandboxcatalog.TemplateRelease{}, sandboxcatalog.ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.definitions[value.ProviderID]; !ok {
		return sandboxcatalog.TemplateRelease{}, sandboxcatalog.ErrInvalid
	}
	ref := sandboxcatalog.TemplateRef{ID: value.ID, Version: value.Version}
	if _, ok := r.templates[ref]; ok {
		return sandboxcatalog.TemplateRelease{}, sandboxcatalog.ErrReleaseExists
	}
	r.templates[ref] = cloneTemplate(value)
	return cloneTemplate(value), nil
}

func (r *MemoryRepository) GetPolicy(_ context.Context, workspaceID string) (sandboxcatalog.WorkspacePolicy, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	value, ok := r.policies[workspaceID]
	if !ok {
		return sandboxcatalog.WorkspacePolicy{}, sandboxcatalog.ErrNotFound
	}
	return clonePolicy(value), nil
}

func (r *MemoryRepository) SavePolicy(_ context.Context, value sandboxcatalog.WorkspacePolicy, expected uint64) (sandboxcatalog.WorkspacePolicy, error) {
	if value.Validate() != nil {
		return sandboxcatalog.WorkspacePolicy{}, sandboxcatalog.ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range value.AllowedInstances {
		if _, ok := r.instances[id]; !ok {
			return sandboxcatalog.WorkspacePolicy{}, sandboxcatalog.ErrInvalid
		}
	}
	for _, ref := range value.AllowedTemplates {
		if _, ok := r.templates[ref]; !ok {
			return sandboxcatalog.WorkspacePolicy{}, sandboxcatalog.ErrInvalid
		}
	}
	current, ok := r.policies[value.WorkspaceID]
	if !revisionMatches(ok, current.Revision, expected) {
		return sandboxcatalog.WorkspacePolicy{}, sandboxcatalog.ErrRevisionConflict
	}
	value.Revision = expected + 1
	r.policies[value.WorkspaceID] = clonePolicy(value)
	return clonePolicy(value), nil
}

func reservationKey(instanceID, identity string) string {
	return instanceID + "\x00" + identity
}

func (r *MemoryRepository) UpsertReservation(_ context.Context, value sandboxcatalog.ResourceReservation) error {
	if !idPattern.MatchString(value.ProviderInstanceID) || strings.TrimSpace(value.Identity) == "" || value.CPUMillis < 0 || value.MemoryMiB < 0 {
		return sandboxcatalog.ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	key := reservationKey(value.ProviderInstanceID, value.Identity)
	value.Revision = r.reservations[key].Revision + 1
	r.reservations[key] = value
	return nil
}

func (r *MemoryRepository) CompareAndSwapReservation(_ context.Context, value sandboxcatalog.ResourceReservation, expected uint64) (bool, error) {
	if !idPattern.MatchString(value.ProviderInstanceID) || value.Identity == "" || value.CPUMillis < 0 || value.MemoryMiB < 0 {
		return false, sandboxcatalog.ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	key := reservationKey(value.ProviderInstanceID, value.Identity)
	if r.reservations[key].Revision != expected {
		return false, nil
	}
	value.Revision = expected + 1
	r.reservations[key] = value
	return true, nil
}

func (r *MemoryRepository) ListReservations(context.Context) ([]sandboxcatalog.ResourceReservation, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := make([]sandboxcatalog.ResourceReservation, 0, len(r.reservations))
	for _, value := range r.reservations {
		values = append(values, value)
	}
	sort.Slice(values, func(i, j int) bool {
		if values[i].ProviderInstanceID == values[j].ProviderInstanceID {
			return values[i].Identity < values[j].Identity
		}
		return values[i].ProviderInstanceID < values[j].ProviderInstanceID
	})
	return values, nil
}

func (r *MemoryRepository) SetConnectionStatuses(_ context.Context, mountedIDs []string) error {
	mounted := map[string]struct{}{}
	for _, id := range mountedIDs {
		mounted[id] = struct{}{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, value := range r.instances {
		value.ConnectionStatus = sandboxcatalog.ConnectionRegistered
		if _, ok := mounted[id]; ok {
			value.ConnectionStatus = sandboxcatalog.ConnectionMounted
		}
		r.instances[id] = value
	}
	return nil
}

func validConnectionStatus(value string) bool {
	return value == sandboxcatalog.ConnectionMounted || value == sandboxcatalog.ConnectionRegistered || value == sandboxcatalog.ConnectionUnknown
}

func revisionMatches(exists bool, current, expected uint64) bool {
	return !exists && expected == 0 || exists && current == expected
}

func cloneDefinition(v sandboxcatalog.ProviderDefinition) sandboxcatalog.ProviderDefinition {
	v.ProtocolVersions = append([]string(nil), v.ProtocolVersions...)
	v.Features = append([]sandboxcatalog.Feature(nil), v.Features...)
	v.ArtifactKinds = append([]sandboxcatalog.ArtifactKind(nil), v.ArtifactKinds...)
	v.Platforms = append([]string(nil), v.Platforms...)
	return v
}

func cloneInstance(v sandboxcatalog.ProviderInstance) sandboxcatalog.ProviderInstance {
	v.ProtocolVersions = append([]string(nil), v.ProtocolVersions...)
	v.Features = append([]sandboxcatalog.Feature(nil), v.Features...)
	v.ArtifactKinds = append([]sandboxcatalog.ArtifactKind(nil), v.ArtifactKinds...)
	v.Platforms = append([]string(nil), v.Platforms...)
	v.RunnerAccessModes = append([]sandboxcatalog.RunnerAccessMode(nil), v.RunnerAccessModes...)
	if v.E2BConfig != nil {
		copied := *v.E2BConfig
		v.E2BConfig = &copied
	}
	return v
}

func cloneTemplate(v sandboxcatalog.TemplateRelease) sandboxcatalog.TemplateRelease {
	v.Platforms = append([]string(nil), v.Platforms...)
	v.RequiredFeatures = append([]sandboxcatalog.Feature(nil), v.RequiredFeatures...)
	return v
}

func clonePolicy(v sandboxcatalog.WorkspacePolicy) sandboxcatalog.WorkspacePolicy {
	v.AllowedInstances = append([]string(nil), v.AllowedInstances...)
	v.AllowedTemplates = append([]sandboxcatalog.TemplateRef(nil), v.AllowedTemplates...)
	v.RequiredFeatures = append([]sandboxcatalog.Feature(nil), v.RequiredFeatures...)
	return v
}

var _ sandboxcatalog.Repository = (*MemoryRepository)(nil)
