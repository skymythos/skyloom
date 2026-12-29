package application

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	autopilotservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	appcowork "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/cowork"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/edition"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/autopilotim"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	httpautopilot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/autopilot"
	openapikeyhttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/openapikey"
	implugins "github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins"
)

func configureAutopilotService(f foundation, s services, x *execution) (*autopilotservice.Service, error) {
	apStore, err := openAutopilotStore(f)
	if err != nil {
		return nil, err
	}
	orch, defaultClusterID, resolveCluster := autopilotOrchestratorFromExecution(s, x)
	var gw *llmgateway.Registry
	var cipher autopilotservice.IMCipher
	if f.stores != nil {
		gw = f.stores.gatewayRegistry
	}
	if f.keyProvider != nil {
		cipher = f.keyProvider
	}
	service := &autopilotservice.Service{
		Store:                   apStore,
		Orch:                    orch,
		IMCipher:                cipher,
		IMVerifier:              autopilotservice.NewHTTPIMVerifier(autopilotservice.HTTPIMVerifierConfig{}),
		ResolvePublicBaseURL:    autopilotPublicBaseURLResolver(f),
		ResolveCluster:           resolveCluster,
		EnsureDefaultEnvironment: appcowork.AutopilotDefaultEnvironmentEnsurer(s.marketplace.EnvironmentConfig, s.marketplace.SandboxRuntime),
		ResolveEnvironmentImage:  appcowork.AutopilotEnvironmentImageResolver(s.marketplace.EnvironmentConfig, s.marketplace.SandboxRuntime, findPinnedAgentImage),
		ResolveSessionModel:     buildAutopilotSessionModelResolver(gw),
		ResolveSessionMCP:       autopilotSessionMCPResolver(f, s),
		MemoryRecall:            appcowork.AutopilotMemoryRecall(s.memory.runtimeEnabled, s.memory.nativeEngine),
		DefaultClusterID:        defaultClusterID,
	}
	if f.stores != nil {
		if err := appcowork.ConfigureAutopilotPublication(service, s.marketplace.EnvironmentConfig, f.stores.marketplaceAssetService, f.identity.service); err != nil {
			return nil, err
		}
	}
	return service, nil
}

func openAutopilotStore(f foundation) (autopilotservice.Store, error) {
	if f.stores == nil || f.stores.postgresPool == nil {
		return autopilotservice.NewMemoryStore(), nil
	}
	pg := autopilotservice.NewPostgresStore(f.stores.postgresPool)
	if err := migrateForStartup(false, pg.Migrate); err != nil {
		return nil, failStartup(2, "migrate Autopilot store", err)
	}
	return pg, nil
}

func autopilotOrchestratorFromExecution(s services, x *execution) (autopilotservice.SessionOrchestrator, string, func(context.Context, string) (string, error)) {
	if x == nil || x.managedE2B == nil {
		return nil, "", nil
	}
	var orch autopilotservice.SessionOrchestrator
	if x.managedE2B.orch != nil {
		orch = x.managedE2B.orch
	}
	defaultClusterID := x.managedE2B.cfg.agentsClusterID
	var resolveCluster func(context.Context, string) (string, error)
	if x.managedE2B.pool != nil && s.marketplace.SandboxRuntime != nil {
		resolveCluster = resolveManagedAutomationCluster(executionInputs{sandboxRuntimeService: s.marketplace.SandboxRuntime}, x.managedE2B.pool, defaultClusterID)
	}
	return orch, defaultClusterID, resolveCluster
}

func autopilotPublicBaseURLResolver(f foundation) func() string {
	if f.stores == nil || f.stores.webhookConfig == nil {
		return nil
	}
	wc := f.stores.webhookConfig
	return func() string {
		u, err := wc.ConsolePublicBaseURL(f.life.Context())
		if err != nil {
			return ""
		}
		return u
	}
}

func findPinnedAgentImage(images []sandboxsettings.RuntimeImage, imageID string) (string, string, error) {
	for _, img := range images {
		if img.ID != imageID || !img.Enabled || !slices.Contains(img.Uses, "agents") {
			continue
		}
		_, digest, pinned := digestPinnedRunnerImage(img.Image)
		if !pinned {
			return "", "", fmt.Errorf("%w: runtime image %s missing sha256 digest", autopilotservice.ErrInvalid, imageID)
		}
		return img.ID, digest, nil
	}
	return "", "", fmt.Errorf("%w: runtime image %s unavailable", autopilotservice.ErrInvalid, imageID)
}

func autopilotSessionMCPResolver(f foundation, s services) autopilotservice.SessionMCPResolver {
	var assets autopilotservice.MarketplacePolicyLookup
	if f.stores != nil && f.stores.marketplaceAssetService != nil {
		assets = f.stores.marketplaceAssetService
	}
	var envSvc autopilotservice.RuntimeEnvironmentResolver
	if s.marketplace.EnvironmentConfig != nil {
		envSvc = s.marketplace.EnvironmentConfig
	}
	return autopilotservice.NewSessionMCPResolver(envSvc, assets)
}

func wireAutopilotRoutes(life *lifecycle, mux *http.ServeMux, f foundation, s services, x *execution, hostname string, turnTimeouts autopilotim.TurnTimeoutProvider, larkMods ...larkModule) (*autopilotservice.Service, error) {
	if mux == nil {
		return nil, nil
	}
	svc, err := configureAutopilotService(f, s, x)
	if err != nil {
		return nil, err
	}
	keySvc := attachAutopilotToOpenApiKeyCatalog(f, svc)
	sup, err := startAutopilotIMSupervisor(life, f, s, x, svc, hostname, turnTimeouts)
	if err != nil {
		return nil, err
	}
	authMiddleware := autopilotAuthMiddleware(f)
	var larkMod larkModule
	if len(larkMods) > 0 {
		larkMod = larkMods[0]
	}
	if err := installEditionGroupSchedule(life, mux, f, s, svc, sup, keySvc, authMiddleware, larkMod); err != nil {
		return nil, err
	}
	if life != nil && svc != nil && svc.Orch != nil {
		schedCtx, cancelSched := context.WithCancel(life.Context())
		life.OnStop(cancelSched)
		life.Go("autopilot-trigger-scheduler", func() {
			svc.RunTriggerScheduler(schedCtx)
		})
	}
	mux.HandleFunc("POST /api/v1/autopilot/im/connections/{connectionId}/events", sup.ServeWebhook)
	mux.Handle("/api/v1/autopilot/", openapikeyhttp.DualAuthMiddleware(keySvc, authMiddleware, httpautopilot.Handler{Service: svc}))
	mux.Handle("/api/autopilot/compat/", openapikeyhttp.DualAuthMiddleware(keySvc, authMiddleware, httpautopilot.CompatHandler{Service: svc}))
	return svc, nil
}

func managedAgentCatalogLister(svc *autopilotservice.Service) func(context.Context, string) ([]openapikey.ResourceOption, error) {
	if svc == nil {
		return nil
	}
	return func(ctx context.Context, workspaceID string) ([]openapikey.ResourceOption, error) {
		if svc.Store == nil {
			return []openapikey.ResourceOption{}, nil
		}
		agents, err := svc.Store.ListAgents(ctx, workspaceID)
		if err != nil {
			return nil, err
		}
		out := make([]openapikey.ResourceOption, 0, len(agents))
		for _, agent := range agents {
			status := "draft"
			if agent.PublishedVersion != nil {
				status = "published"
			}
			out = append(out, openapikey.ResourceOption{ID: agent.ID, Name: agent.Name, Status: status})
		}
		return out, nil
	}
}

func attachAutopilotToOpenApiKeyCatalog(f foundation, svc *autopilotservice.Service) *openapikey.Service {
	keySvc := openApiKeyServiceFromFoundation(f)
	if keySvc != nil {
		if cat, ok := keySvc.Catalog.(*applicationOpenApiKeyCatalog); ok && svc != nil {
			cat.listManagedAgents = managedAgentCatalogLister(svc)
		}
	}
	return keySvc
}

func startAutopilotIMSupervisor(life *lifecycle, f foundation, s services, x *execution, svc *autopilotservice.Service, hostname string, turnTimeouts autopilotim.TurnTimeoutProvider) (*autopilotim.Supervisor, error) {
	registry, err := implugins.NewRegistry()
	if err != nil {
		return nil, failStartup(2, "configure Autopilot IM plugin registry", err)
	}
	sup, err := autopilotim.NewSupervisor(appcowork.AutopilotIMConfig(
		svc, registry, f.identity.service, s.connectors.enterprise,
		autopilotPublicBaseURLResolver(f), larkAPIDomain,
		"autopilot-im-"+strings.TrimSpace(hostname), turnTimeouts,
		autopilotSessionFileReader(x),
	))
	if err != nil {
		return nil, failStartup(2, "configure Autopilot IM supervisor", err)
	}
	svc.OnIMChange = sup.Notify
	if life != nil && f.keyProvider != nil {
		runCtx, cancel := context.WithCancel(life.Context())
		life.OnStop(cancel)
		life.Go("autopilot-im-supervisor", func() {
			if runErr := sup.Run(runCtx); runErr != nil {
				slog.Warn("autopilot IM supervisor stopped with error", "error", runErr)
			}
		})
	}
	return sup, nil
}

func autopilotSessionFileReader(x *execution) autopilotim.SessionFileReader {
	if x == nil || x.managedE2B == nil {
		return nil
	}
	return appcowork.NewAutopilotSessionFileReader(x.managedE2B.orch, x.managedE2B.pool)
}

func buildAutopilotSessionModelResolver(registry *llmgateway.Registry) autopilotservice.SessionModelResolver {
	return appcowork.BuildAutopilotSessionModelResolver(registry)
}

func autopilotAuthMiddleware(f foundation) func(http.Handler) http.Handler {
	return newAuthWithRBAC(f)
}

func wireEditionAutopilot(life *lifecycle, mux *http.ServeMux, f foundation, s services, x *execution, c collabLayer, cowork *coworkLayer) (*autopilotservice.Service, error) {
	autopilotSvc, err := wireAutopilotRoutes(life, mux, f, s, x, c.lark.Hostname, c.workspace.runtimeSettings, c.lark)
	if err != nil {
		return nil, err
	}
	if autopilotSvc != nil && c.workspace.resourceReceipt != nil {
		c.workspace.resourceReceipt.ManagedAgents = edition.AdaptManagedAgentReceipt(autopilotSvc)
	}
	if autopilotSvc != nil {
		if directory, ok := s.planning.EmployeeWorkNodes.directory.(*employee.Service); ok && directory != nil {
			autopilotSvc.LoadEmployeeSource = directory.ManagedAgentSource
		}
	}
	if cowork != nil && cowork.service != nil {
		cowork.service.RequireManagedAgents = true
		cowork.service.PublishedAgents = appcowork.PublishedAgents{Service: autopilotSvc}
	}
	return autopilotSvc, nil
}
