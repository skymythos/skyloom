package knowledgesync

import (
	"context"
	"errors"

	connectordefinition "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/definition"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync/githubwiki"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
)

// SyncDeps carries dependencies needed to assemble a knowledge SyncService.
type SyncDeps struct {
	Identity       *identity.Service
	Workspaces     SyncWorkspace
	KnowledgeBase  *knowledge.Service
	Definitions    *connectordefinition.Service
	Git            *gitconnector.Registry
	Enterprise     enterpriseconnector.Service
	EnterpriseRepo enterpriseconnector.Repository
}

// NewSyncService constructs the knowledge synchronization application service.
func NewSyncService(deps SyncDeps, repository documentsync.TaskRepository, tree SyncTree) (*SyncService, error) {
	service := &SyncService{
		repository:  repository,
		identities:  deps.Identity,
		tree:        tree,
		connections: deps.Enterprise,
		knowledge:   deps.KnowledgeBase,
		workspaces:  deps.Workspaces,
	}
	if deps.Definitions != nil {
		service.definitions = deps.Definitions
	}
	if deps.Git != nil {
		reader, err := githubwiki.NewReader(deps.Git, githubwiki.Options{})
		if err != nil {
			return nil, err
		}
		service.git, service.wiki = deps.Git, reader
	}
	service.providerStatuses = providerStatuses(deps.EnterpriseRepo)
	service.providerRevision = providerRevision(deps.EnterpriseRepo)
	return service, nil
}

// SetOpenAPIKeys binds the OpenAPI key service used for API sync imports.
func (service *SyncService) SetOpenAPIKeys(svc *openapikey.Service) {
	if service == nil {
		return
	}
	service.openApiKeys = svc
}

// ListAPISyncTasks lists API-pushed knowledge sync tasks for workspaceID.
func (service *SyncService) ListAPISyncTasks(ctx context.Context, workspaceID string) ([]openapikey.ResourceOption, error) {
	if service == nil || service.repository == nil {
		return []openapikey.ResourceOption{}, nil
	}
	roots, err := service.repository.ListRoots(ctx)
	if err != nil {
		return nil, err
	}
	out := []openapikey.ResourceOption{}
	for _, root := range roots {
		if root.WorkspaceID != workspaceID || root.Task == nil || root.Task.Deleted || root.Task.SourceType != "api" {
			continue
		}
		status := "active"
		if root.Paused {
			status = "paused"
		}
		out = append(out, openapikey.ResourceOption{ID: root.ID, Name: root.Task.Name, Status: status})
	}
	return out, nil
}

func providerStatuses(repository enterpriseconnector.Repository) func(context.Context, string) ([]enterpriseconnector.ProviderStatus, error) {
	return func(ctx context.Context, org string) ([]enterpriseconnector.ProviderStatus, error) {
		if repository == nil {
			return []enterpriseconnector.ProviderStatus{}, nil
		}
		records, err := repository.ListProviderConfigs(ctx, org)
		if err != nil {
			return nil, err
		}
		result := []enterpriseconnector.ProviderStatus{}
		for _, record := range records {
			config := record.Config
			enabled := config.ContentEnabled && config.AppID != "" && record.Secret.Ciphertext != "" && enterpriseconnector.CapabilitiesForProvider(config.ID).Documents
			result = append(result, enterpriseconnector.ProviderStatus{ID: config.ID, Name: config.Name, ContentGrantEnabled: enabled})
		}
		return result, nil
	}
}

func providerRevision(repository enterpriseconnector.Repository) func(context.Context, string, string) (uint64, error) {
	return func(ctx context.Context, org, provider string) (uint64, error) {
		if repository == nil {
			return 0, nil
		}
		record, err := repository.GetProviderConfig(ctx, org, provider)
		if errors.Is(err, enterpriseconnector.ErrNotFound) {
			return 0, nil
		}
		return record.Config.Revision, err
	}
}
