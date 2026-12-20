package sandboxsettingstest

import (
	"context"
	"sync"
	"time"

	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
)

type MemoryRepository struct {
	mu        sync.RWMutex
	catalog   *sandboxsettings.Catalog
	overrides map[string]sandboxsettings.WorkspaceOverride
}

func NewMemoryRepository() *MemoryRepository { return &MemoryRepository{} }

func (repository *MemoryRepository) Get(context.Context) (sandboxsettings.Catalog, error) {
	repository.mu.RLock()
	defer repository.mu.RUnlock()
	if repository.catalog == nil {
		return sandboxsettings.Catalog{}, sandboxsettings.ErrNotFound
	}
	return cloneCatalog(*repository.catalog), nil
}

func (repository *MemoryRepository) Save(_ context.Context, value sandboxsettings.Catalog, expected uint64) (sandboxsettings.Catalog, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	current := uint64(0)
	if repository.catalog != nil {
		current = repository.catalog.Revision
	}
	if current != expected {
		return sandboxsettings.Catalog{}, sandboxsettings.ErrRevisionConflict
	}
	value.Revision = current + 1
	stored := cloneCatalog(value)
	repository.catalog = &stored
	return value, nil
}

func (repository *MemoryRepository) GetWorkspaceOverride(_ context.Context, workspaceID string) (sandboxsettings.WorkspaceOverride, error) {
	repository.mu.RLock()
	defer repository.mu.RUnlock()
	value, ok := repository.overrides[workspaceID]
	if !ok {
		return sandboxsettings.WorkspaceOverride{}, sandboxsettings.ErrNotFound
	}
	return value, nil
}

func (repository *MemoryRepository) SaveWorkspaceOverride(_ context.Context, workspaceID string, value sandboxsettings.Catalog, expected uint64) (sandboxsettings.WorkspaceOverride, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	if repository.overrides == nil {
		repository.overrides = map[string]sandboxsettings.WorkspaceOverride{}
	}
	current, ok := repository.overrides[workspaceID]
	currentRevision := uint64(0)
	if ok {
		currentRevision = current.Revision
	}
	if currentRevision != expected {
		return sandboxsettings.WorkspaceOverride{}, sandboxsettings.ErrRevisionConflict
	}
	value.Revision = currentRevision + 1
	result := sandboxsettings.WorkspaceOverride{
		WorkspaceID: workspaceID,
		Revision:    currentRevision + 1,
		CatalogSpec: sandboxsettings.WorkspaceCatalogSpec{Workflow: value.Workflow, Serverless: value.Serverless},
		UpdatedBy:   value.UpdatedBy,
		UpdatedAt:   value.UpdatedAt,
		Overridden:  true,
	}
	repository.overrides[workspaceID] = result
	return result, nil
}

func (repository *MemoryRepository) ResetWorkspaceOverride(_ context.Context, workspaceID, updatedBy string, updatedAt time.Time, expected uint64) (sandboxsettings.WorkspaceOverride, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	current, ok := repository.overrides[workspaceID]
	if !ok || !current.Overridden || current.Revision != expected {
		return sandboxsettings.WorkspaceOverride{}, sandboxsettings.ErrRevisionConflict
	}
	result := sandboxsettings.WorkspaceOverride{WorkspaceID: workspaceID, Revision: current.Revision + 1, UpdatedBy: updatedBy, UpdatedAt: updatedAt, Overridden: false}
	repository.overrides[workspaceID] = result
	return result, nil
}

func cloneCatalog(value sandboxsettings.Catalog) sandboxsettings.Catalog {
	if value.Images != nil {
		value.Images = append([]sandboxsettings.RuntimeImage{}, value.Images...)
		for index := range value.Images {
			value.Images[index].Uses = append([]string{}, value.Images[index].Uses...)
		}
	}
	if value.Development.Disks != nil {
		value.Development.Disks = append([]sandboxsettings.DiskTemplate{}, value.Development.Disks...)
	}
	value.Development.Images = append([]sandboxsettings.ImageTemplate(nil), value.Development.Images...)
	value.Development.Sizes = append([]sandboxsettings.ResourceTemplate(nil), value.Development.Sizes...)
	value.Development.ManagedServices = append([]sandboxsettings.ManagedServiceDefinition(nil), value.Development.ManagedServices...)
	value.Development.ClusterIDs = append([]string(nil), value.Development.ClusterIDs...)
	value.Workflow.ClusterIDs = append([]string(nil), value.Workflow.ClusterIDs...)
	value.Agents.ClusterIDs = append([]string(nil), value.Agents.ClusterIDs...)
	if value.ClusterBootstrap != nil {
		bootstrap := *value.ClusterBootstrap
		value.ClusterBootstrap = &bootstrap
	}
	value.Serverless.Sizes = append([]sandboxsettings.ResourceTemplate(nil), value.Serverless.Sizes...)
	return value
}
