package application

import (
	"context"
	"net/http"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	appknowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/knowledgesync"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	httpidempotency "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/idempotency"
	openapikeyhttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/openapikey"
)

type flowCatalogLister interface {
	ListFlows(context.Context, string) ([]agentsservice.FlowRecord, error)
}

type applicationOpenApiKeyCatalog struct {
	flows             *agentsservice.Service
	syncSvc           *appknowledge.SyncService
	knowledgeSvc      *knowledge.Service
	listManagedAgents func(context.Context, string) ([]openapikey.ResourceOption, error)
}

func (c applicationOpenApiKeyCatalog) ListManagedAgents(ctx context.Context, workspaceID string) ([]openapikey.ResourceOption, error) {
	if c.listManagedAgents == nil {
		return []openapikey.ResourceOption{}, nil
	}
	return c.listManagedAgents(ctx, workspaceID)
}

func (c applicationOpenApiKeyCatalog) ListAutomationFlows(ctx context.Context, workspaceID string) ([]openapikey.ResourceOption, error) {
	if c.flows == nil || c.flows.Store == nil {
		return []openapikey.ResourceOption{}, nil
	}
	lister, ok := c.flows.Store.(flowCatalogLister)
	if !ok {
		return []openapikey.ResourceOption{}, nil
	}
	flows, err := lister.ListFlows(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	out := make([]openapikey.ResourceOption, 0, len(flows))
	for _, flow := range flows {
		status := "published"
		if flow.Paused {
			status = "paused"
		} else if flow.PublishedRevision == nil {
			status = "draft"
		}
		out = append(out, openapikey.ResourceOption{ID: flow.ID, Name: flow.Name, Status: status})
	}
	return out, nil
}

func (c applicationOpenApiKeyCatalog) ListKnowledgeSyncTasks(ctx context.Context, workspaceID string) ([]openapikey.ResourceOption, error) {
	return c.syncSvc.ListAPISyncTasks(ctx, workspaceID)
}

func (c applicationOpenApiKeyCatalog) ListWorkspaceKnowledgeBases(ctx context.Context, principal iam.Principal, workspaceID string) ([]openapikey.ResourceOption, error) {
	if c.knowledgeSvc == nil {
		return []openapikey.ResourceOption{}, nil
	}
	bases, err := c.knowledgeSvc.ListWorkspace(ctx, appknowledge.TaskPrincipal(principal), workspaceID)
	if err != nil {
		return nil, err
	}
	out := make([]openapikey.ResourceOption, 0, len(bases))
	for _, base := range bases {
		if base.Scope == knowledge.KnowledgeScopeSelf || base.OwnerWorkspaceID != workspaceID || base.Status != knowledge.KnowledgeBaseActive {
			continue
		}
		out = append(out, openapikey.ResourceOption{ID: base.ID, Name: base.Name, Status: string(base.Status)})
	}
	return out, nil
}

func openApiKeyServiceFromFoundation(f foundation) *openapikey.Service {
	if f.stores == nil {
		return nil
	}
	return f.stores.openApiKeys
}

func configureOpenApiKeys(f foundation, s services, cowork coworkLayer) (*openapikey.Service, error) {
	if f.stores == nil || f.stores.postgresPool == nil {
		return nil, nil
	}
	if err := migrateForStartup(false, func(ctx context.Context) error {
		return openapikey.Migrate(ctx, f.stores.postgresPool)
	}); err != nil {
		return nil, failStartup(1, "migrate OpenAPI keys", err)
	}
	var resolve openapikey.PrincipalResolver
	if f.identity.service != nil {
		resolve = f.identity.service.ResolveActivePrincipal
	}
	svc := &openapikey.Service{
		Store:   openapikey.PostgresStore{Pool: f.stores.postgresPool},
		Resolve: resolve,
		Catalog: &applicationOpenApiKeyCatalog{
			flows:        cowork.service,
			syncSvc:      s.connectors.knowledgeSyncHTTP.Service,
			knowledgeSvc: s.knowledge.base,
		},
	}
	f.stores.openApiKeys = svc
	if s.connectors.knowledgeSyncHTTP.Service != nil {
		s.connectors.knowledgeSyncHTTP.Service.SetOpenAPIKeys(svc)
	}
	return svc, nil
}

func wrapKnowledgeOpenApiHTTP(f foundation, protectedHTTP func(http.Handler) http.Handler, knowledgeHandler http.Handler) http.Handler {
	var store httpidempotency.Store
	if f.stores != nil && f.stores.postgresPool != nil {
		store = httpidempotency.NewPostgresStore(f.stores.postgresPool)
	}
	return openapikeyhttp.DualAuthMiddleware(
		openApiKeyServiceFromFoundation(f),
		func(http.Handler) http.Handler { return protectedHTTP(knowledgeHandler) },
		httpidempotency.Middleware(store, knowledgeHandler),
	)
}
