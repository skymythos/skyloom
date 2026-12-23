package application

import (
	"context"
	"errors"
	"math"
	"net"
	"os"
	"strings"
	"sync/atomic"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
)

func openManagedE2BSecretStore(in executionInputs) (managed.SecretStore, error) {
	if in.postgresPool != nil && in.keyProvider != nil {
		return managed.NewPostgresSecretStore(in.postgresPool, in.keyProvider)
	}
	return managed.NewMemorySecretStore(in.keyProvider), nil
}

type managedTaskDispatcher struct {
	mgr atomic.Pointer[remotetask.Manager]
}

func (d *managedTaskDispatcher) bind(mgr *remotetask.Manager) {
	d.mgr.Store(mgr)
}

func (d *managedTaskDispatcher) CreateChildTask(ctx context.Context, workspaceID, idempotencyKey string, spec managed.ChildTaskSpec) (string, error) {
	mgr := d.mgr.Load()
	if mgr == nil {
		return "", errors.New("task manager is not bound yet")
	}
	id, err := mgr.Create(ctx, managedChildTaskRequest(workspaceID, idempotencyKey, spec))
	if errors.Is(err, remotetask.ErrTaskAcceptanceUnknown) {
		return "", errors.Join(managed.ErrChildTaskAcceptanceUnknown, err)
	}
	return id, err
}

func managedChildTaskRequest(workspaceID, idempotencyKey string, spec managed.ChildTaskSpec) taskcontract.CreateRequest {
	return taskcontract.CreateRequest{
		IdempotencyKey:  idempotencyKey,
		WorkspaceID:     workspaceID,
		Title:           firstNonEmptyValue(spec.Title, spec.FlowID, "Automation Child Task"),
		FlowID:          spec.FlowID,
		RequirementText: spec.Prompt,
		CreatedByUserID: spec.CreatedByUserID,
		Repository:      spec.Repository,
		BaseBranch:      spec.BaseBranch,
		FlowInputs:      spec.FlowInputs,
	}
}

func (d *managedTaskDispatcher) LookupChildTaskAcceptance(ctx context.Context, workspaceID, key string, spec managed.ChildTaskSpec) (string, error) {
	mgr := d.mgr.Load()
	if mgr == nil {
		return "", errors.New("task manager is not bound yet")
	}
	return mgr.LookupChildTaskAcceptance(ctx, managedChildTaskRequest(workspaceID, key, spec))
}

func (d *managedTaskDispatcher) LookupChildTaskTerminal(ctx context.Context, inv managed.InvocationRecord) (managed.InvocationState, []byte, error) {
	mgr := d.mgr.Load()
	if mgr == nil {
		return "", nil, errors.New("task manager is not bound yet")
	}
	status, title, err := mgr.LookupChildTaskTerminal(ctx, inv.WorkspaceID, inv.ChildTaskID, inv.IdempotencyKey)
	if status == "" || err != nil {
		return "", nil, err
	}
	state, payload := managed.ChildTaskTerminalResult(inv.ChildTaskID, string(status), title)
	return state, payload, nil
}

func (d *managedTaskDispatcher) CancelChildTask(ctx context.Context, workspaceID, childTaskID, reason string) error {
	mgr := d.mgr.Load()
	if mgr == nil {
		return nil
	}
	return mgr.CancelTask(ctx, workspaceID, childTaskID, "", reason)
}

type managedObservabilityAdapter struct {
	svc *observabilityrun.Service
}

func newManagedObservabilityAdapter(svc *observabilityrun.Service) managed.ObservabilityRecorder {
	if svc == nil {
		return nil
	}
	return &managedObservabilityAdapter{svc: svc}
}

func (a *managedObservabilityAdapter) EnsureRun(ctx context.Context, req managed.ObservabilityStart) error {
	kind := observabilityrun.WorkloadKindWorkflow
	workloadID := req.RunID
	title := firstNonEmptyValue(req.Title, req.RunID)
	flowID := ""
	if req.Domain == managed.DomainSession {
		kind = observabilityrun.WorkloadKindManagedAgent
		workloadID = firstNonEmptyValue(req.AgentID, req.RunID)
		flowID = strings.TrimSpace(req.AgentID)
		title = firstNonEmptyValue(req.Title, req.AgentName, req.RunID)
	}
	_, err := a.svc.Ensure(ctx, observabilityrun.EnsureRequest{
		WorkspaceID:  req.WorkspaceID,
		TaskID:       req.RunID,
		Title:        title,
		Repository:   req.Repository,
		FlowID:       flowID,
		ModelID:      req.ModelID,
		WorkloadKind: kind,
		WorkloadID:   workloadID,
		Status:       "running",
	})
	return err
}

func (a *managedObservabilityAdapter) UpdateTrace(ctx context.Context, workspaceID, runID, traceID string, partial bool) error {
	if strings.TrimSpace(traceID) == "" {
		return nil
	}
	run, err := a.svc.GetByTask(ctx, workspaceID, runID)
	if err != nil {
		return err
	}
	_, err = a.svc.UpdateTrace(ctx, workspaceID, run.RunID, observabilityrun.TraceUpdate{
		TraceID: traceID,
		Partial: partial,
	})
	return err
}

func clampInt64(v uint64) int64 {
	if v > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(v)
}

func usageUpdateFromManaged(inTokens, outTokens, cacheRead, cacheWrite uint64, turns int, elapsedMs int64, traceID string) observabilityrun.UsageUpdate {
	return observabilityrun.UsageUpdate{
		InputTokens:      clampInt64(inTokens),
		OutputTokens:     clampInt64(outTokens),
		CacheReadTokens:  clampInt64(cacheRead),
		CacheWriteTokens: clampInt64(cacheWrite),
		Turns:            turns,
		DurationMillis:   elapsedMs,
		TraceID:          traceID,
	}
}

func (a *managedObservabilityAdapter) RecordProgress(ctx context.Context, req managed.ObservabilityProgress) error {
	update := usageUpdateFromManaged(req.InputTokens, req.OutputTokens, req.CacheReadTokens, req.CacheWriteTokens, req.Turns, req.ActiveElapsedMs, req.TraceID)
	if _, err := a.svc.RecordUsage(ctx, req.WorkspaceID, req.RunID, update); err != nil {
		return err
	}
	if strings.TrimSpace(req.TraceID) != "" {
		_ = a.UpdateTrace(ctx, req.WorkspaceID, req.RunID, req.TraceID, true)
	}
	return nil
}

func (a *managedObservabilityAdapter) FinishRun(ctx context.Context, req managed.ObservabilityFinish) error {
	update := usageUpdateFromManaged(req.InputTokens, req.OutputTokens, req.CacheReadTokens, req.CacheWriteTokens, req.Turns, req.ActiveElapsedMs, req.TraceID)
	_, _ = a.svc.RecordUsage(ctx, req.WorkspaceID, req.RunID, update)
	_, err := a.svc.MarkTerminal(ctx, req.WorkspaceID, req.RunID, req.Status, req.EndedAt)
	return err
}

func resolveSelfPodPeerURL(listenAddr string) string {
	podIP := strings.TrimSpace(os.Getenv("FUSION_POD_IP"))
	if podIP == "" {
		return ""
	}
	port := "8080"
	if _, parsedPort, err := net.SplitHostPort(strings.TrimSpace(listenAddr)); err == nil && parsedPort != "" {
		port = parsedPort
	}
	return "http://" + net.JoinHostPort(podIP, port)
}

func (rt *managedE2BRuntime) catalogClusterSource(in executionInputs) e2bpool.ClusterSource {
	if in.sandboxCatalogService == nil {
		return nil
	}
	staticIDs := make(map[string]bool, len(rt.cfg.clusters))
	for _, c := range rt.cfg.clusters {
		staticIDs[c.ClusterID] = true
	}
	return func(ctx context.Context) ([]e2bpool.ClusterConfig, error) {
		instances, err := in.sandboxCatalogService.ListInstancesInternal(ctx)
		if err != nil {
			return nil, err
		}
		var out []e2bpool.ClusterConfig
		for _, inst := range instances {
			cfg, ok := dynamicClusterConfigFromInstance(ctx, in.sandboxCatalogService, staticIDs, rt.cfg.taskTemplateID, inst)
			if ok {
				out = append(out, cfg)
			}
		}
		return out, nil
	}
}

func dynamicClusterConfigFromInstance(
	ctx context.Context,
	svc *sandboxcatalog.Service,
	staticIDs map[string]bool,
	defaultTemplate string,
	inst sandboxcatalog.ProviderInstance,
) (e2bpool.ClusterConfig, bool) {
	if staticIDs[inst.ID] || inst.ProviderID != e2bProviderID || inst.State != sandboxcatalog.InstanceEnabled {
		return e2bpool.ClusterConfig{}, false
	}
	ep := strings.TrimSpace(inst.Endpoint)
	if !strings.HasPrefix(ep, "http://") && !strings.HasPrefix(ep, "https://") {
		return e2bpool.ClusterConfig{}, false
	}
	tok, err := svc.OpenConnectionToken(ctx, inst.ID)
	if err != nil && !errors.Is(err, sandboxcatalog.ErrNotFound) {
		return e2bpool.ClusterConfig{}, false
	}
	var e2bCfg sandboxcatalog.E2BClusterConfig
	if inst.E2BConfig != nil {
		e2bCfg = *inst.E2BConfig
	}
	return e2bpool.ClusterConfig{
		ClusterID:       inst.ID,
		Role:            e2bpool.RoleGeneral,
		DefaultTemplate: firstNonEmptyValue(e2bCfg.DefaultTemplate, defaultTemplate, defaultE2BTaskTemplateID),
		ClientConfig: e2bclient.Config{
			APIURL:        ep,
			APIKey:        tok,
			SandboxDomain: firstNonEmptyValue(e2bCfg.SandboxDomain, defaultE2BSandboxDomain),
			DataProxyAddr: e2bCfg.DataProxyAddr,
			DataScheme:    defaultDataScheme(e2bCfg.DataScheme, e2bCfg.DataProxyAddr),
			Capabilities: e2bclient.Capabilities{
				SupportsPauseResume:           e2bCfg.SupportsPauseResume,
				SupportsTemplateBuildV2:       e2bCfg.SupportsTemplateBuildV2,
				SupportsEgressHeaderInjection: e2bCfg.SupportsEgressHeaderInjection,
				IsolationRuntime:              e2bCfg.IsolationRuntime,
			},
		},
	}, true
}

func (rt *managedE2BRuntime) catalogImageSource(in executionInputs) e2bpool.ImageSource {
	if in.sandboxRuntimeService == nil {
		return nil
	}
	return func(ctx context.Context) ([]e2bpool.CatalogImageSpec, error) {
		cat, err := in.sandboxRuntimeService.ResolveCatalog(ctx)
		if err != nil {
			return nil, err
		}
		clusters := rt.pool.ListClusters()
		candidates := collectPinnedCatalogImages(cat)
		out := make([]e2bpool.CatalogImageSpec, 0, len(candidates)*len(clusters))
		for _, cluster := range clusters {
			for _, img := range candidates {
				img.ClusterID = cluster.ClusterID
				out = append(out, img)
			}
		}
		return out, nil
	}
}

func collectPinnedCatalogImages(cat sandboxsettings.Catalog) []e2bpool.CatalogImageSpec {
	type pair struct{ key, image string }
	entries := []pair{
		{key: "workflow-default", image: cat.Workflow.Image},
		{key: "agents-default", image: cat.Agents.Image},
	}
	for _, img := range cat.Images {
		if img.Enabled {
			entries = append(entries, pair{key: img.ID, image: img.Image})
		}
	}
	out := make([]e2bpool.CatalogImageSpec, 0, len(entries))
	seen := make(map[string]bool, len(entries))
	for _, e := range entries {
		ref, digest, pinned := digestPinnedRunnerImage(e.image)
		if !pinned || strings.TrimSpace(e.key) == "" || seen[e.key] {
			continue
		}
		seen[e.key] = true
		out = append(out, e2bpool.CatalogImageSpec{
			LogicalTemplateKey: strings.TrimSpace(e.key),
			ImageRef:           ref,
			ImageDigest:        digest,
		})
	}
	return out
}
