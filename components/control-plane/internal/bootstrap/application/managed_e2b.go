package application

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/managedworker"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/edition"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/managedrunner"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	memoryengine "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/engine"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/platformcli"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

const e2bProviderID = "e2b"

type managedE2BRuntime struct {
	publishedSteps   *managedworker.PublishedStepGate
	cfg              managedE2BSettings
	pool             *e2bpool.Pool
	syncer           *e2bpool.TemplateSyncer
	ctrl             *e2bpool.Controller
	store            managed.Store
	blobs            transcriptstore.BlobSink
	orch             *managed.Orchestrator
	worker           *managedworker.Worker
	modelProxy       *managed.ModelProxy
	taskDispatcher   *managedTaskDispatcher
	taskProvider     atomic.Pointer[managedrunner.Provider]
	previewBaseURL   string
	selfPeerURL      string
	livePeerToken    string
	previewProxy     http.Handler
	managedLLM       http.Handler
	managedLive      http.Handler
	managedMCP       http.Handler
	mcpBridge        *managed.MCPBridge
	catalogDef       sandboxcatalog.ProviderDefinition
	catalogInstances map[string]sandboxcatalog.ProviderInstance
	mountedSyncMu    sync.Mutex
	baseMountedIDs   []string
}

func openManagedE2BRuntime(life *lifecycle, in executionInputs) (*managedE2BRuntime, error) {
	cfg, err := loadManagedE2BConfig(os.LookupEnv)
	if err != nil {
		return nil, failStartup(2, "load Managed E2B config", err)
	}
	rt, err := buildManagedE2BRuntime(cfg, in)
	if err != nil {
		return nil, err
	}
	if err := rt.bootstrapCatalog(in); err != nil {
		return nil, err
	}
	workerCtx, stopWorker := context.WithCancel(life.Context())
	rt.orch.Start(workerCtx)
	if rt.ctrl != nil {
		rt.ctrl.Start(workerCtx)
	}
	life.OnStop(func() {
		stopWorker()
		if rt.ctrl != nil {
			rt.ctrl.Stop()
		}
		rt.orch.Stop()
	})
	return rt, nil
}

type managedE2BDeps struct {
	pool           *e2bpool.Pool
	syncer         *e2bpool.TemplateSyncer
	store          managed.Store
	blobs          transcriptstore.BlobSink
	runSecrets     managed.SecretStore
	modelProxy     *managed.ModelProxy
	mcpBridge      *managed.MCPBridge
	dispatcher     *managedTaskDispatcher
	previewBaseURL string
	selfPeerURL    string
	previewStatic  string
	scopedKey      []byte
	livePeerToken  string
}

func openManagedE2BDeps(cfg managedE2BSettings, in executionInputs) (*managedE2BDeps, error) {
	e2bRepo, runStore, err := openManagedE2BStores(in)
	if err != nil {
		return nil, err
	}
	blobs, err := openManagedE2BBlobSink(cfg, in)
	if err != nil {
		return nil, failStartup(2, "configure Managed E2B transcript S3 store", err)
	}
	pool, err := openManagedE2BPool(cfg, in)
	if err != nil {
		return nil, err
	}
	syncer, err := e2bpool.NewTemplateSyncer(pool, e2bRepo)
	if err != nil {
		return nil, failStartup(2, "configure Managed E2B template syncer", err)
	}
	runSecrets, secErr := openManagedE2BSecretStore(in)
	if secErr != nil {
		return nil, failStartup(2, "configure Managed E2B secret store", secErr)
	}
	previewBase := resolveExecutionEndpoints(in.opts).internalBaseURL
	dispatcher := &managedTaskDispatcher{}
	previewStatic, scopedKey, livePeerToken := resolveManagedInternalAuth(cfg.previewToken, []byte(os.Getenv("FUSION_SANDBOX_TOKEN_KEY")))
	modelProxy := in.modelProxy
	if modelProxy == nil {
		modelProxy = managed.NewModelProxy(managed.ModelProxyConfig{InternalBaseURL: previewBase})
	}
	return &managedE2BDeps{
		pool: pool, syncer: syncer, store: runStore, blobs: blobs, runSecrets: runSecrets,
		modelProxy: modelProxy,
		mcpBridge:  managed.NewMCPBridge(managed.MCPBridgeConfig{DisableTaskCreation: true, InternalBaseURL: previewBase, Store: runStore, Dispatcher: dispatcher, SigningKey: scopedKey}),
		dispatcher: dispatcher, previewBaseURL: previewBase, selfPeerURL: resolveSelfPodPeerURL(in.opts.Address),
		previewStatic: previewStatic, scopedKey: scopedKey, livePeerToken: livePeerToken,
	}, nil
}

func buildManagedE2BRuntime(cfg managedE2BSettings, in executionInputs) (*managedE2BRuntime, error) {
	deps, err := openManagedE2BDeps(cfg, in)
	if err != nil {
		return nil, err
	}
	workerID := managed.EncodeWorkerID(firstNonEmptyValue(os.Getenv("HOSTNAME"), "control-plane-worker"), deps.selfPeerURL)
	publishedSteps := managedworker.NewPublishedStepGate()
	orch, err := managed.NewOrchestrator(managed.Config{
		AuthorizeAutomationStep: publishedSteps.Authorize,
		Pool:                    deps.pool, Templates: deps.syncer, Store: deps.store, Secrets: deps.runSecrets,
		SecretVault: in.secretVault, EgressProxyURL: strings.TrimSpace(os.Getenv("FUSION_EGRESS_GATEWAY_URL")),
		Blobs:      deps.blobs,
		ModelProxy: deps.modelProxy, GitProxy: in.gitProxy, MCPBridge: deps.mcpBridge, InstallationID: in.opts.SandboxInstallationID,
		ChildDispatcher: deps.dispatcher, Observability: newManagedObservabilityAdapter(in.observabilityRunService),
		WorkerID: workerID, SelfPeerURL: deps.selfPeerURL, LivePeerToken: deps.livePeerToken,
		AttachPlatformCLI: managedPlatformCLIAttacherWithMemory(deps.previewBaseURL, in.memoryStore),
	})
	if err != nil {
		return nil, failStartup(2, "configure Managed E2B orchestrator", err)
	}
	worker, err := managedworker.New(
		orch,
		cfg.agentsClusterID,
		managedworker.WithClusterResolver(resolveManagedAutomationCluster(in, deps.pool, cfg.agentsClusterID)),
	)
	if err != nil {
		return nil, failStartup(2, "configure Managed E2B automation worker", err)
	}
	rt := &managedE2BRuntime{
		publishedSteps: publishedSteps,
		cfg:            cfg, pool: deps.pool, syncer: deps.syncer, store: deps.store, blobs: deps.blobs, orch: orch, worker: worker,
		modelProxy: deps.modelProxy, mcpBridge: deps.mcpBridge, taskDispatcher: deps.dispatcher,
		previewBaseURL: deps.previewBaseURL, selfPeerURL: deps.selfPeerURL,
	}
	wireManagedE2BHandlers(rt, deps.pool, orch, deps.store, deps.modelProxy, deps.mcpBridge, deps.previewStatic, deps.scopedKey, deps.livePeerToken)
	rt.ctrl, err = e2bpool.NewController(e2bpool.ControllerConfig{
		Pool: deps.pool, Syncer: deps.syncer, InstallationID: in.opts.SandboxInstallationID,
		IsRunActive:       rt.runActiveChecker(),
		Clusters:          rt.catalogClusterSource(in),
		Images:            rt.catalogImageSource(in),
		OnClustersChanged: rt.onClustersChanged(in),
	})
	if err != nil {
		return nil, failStartup(2, "configure Managed E2B pool controller", err)
	}
	return rt, nil
}

func managedPlatformCLIAttacherWithMemory(internalBaseURL string, memStore any) func(context.Context, *managed.RunSpec) error {
	cliAttacher := managedPlatformCLIAttacherFromEnv(internalBaseURL)
	projector, _ := memStore.(store.TreeProjector)
	if cliAttacher == nil && projector == nil {
		return nil
	}
	return func(ctx context.Context, spec *managed.RunSpec) error {
		if cliAttacher != nil {
			if err := cliAttacher(ctx, spec); err != nil {
				return err
			}
		}
		attachMemorySnapshotsToSpec(ctx, projector, spec)
		return nil
	}
}

func resolveManagedSpecMemoryScope(spec *managed.RunSpec) memoryengine.ScopeInput {
	return edition.ResolveManagedSpecMemoryScope(spec)
}

func attachMemorySnapshotsToSpec(ctx context.Context, projector store.TreeProjector, spec *managed.RunSpec) {
	if projector == nil || spec == nil || len(spec.Nodes) == 0 {
		return
	}
	chain := memoryengine.ResolveReadChain(resolveManagedSpecMemoryScope(spec))
	files, err := projector.ExportScopeSnapshot(ctx, chain)
	if err != nil || len(files) == 0 {
		return
	}
	nodes := append([]managed.NodeSpec(nil), spec.Nodes...)
	for i := range nodes {
		mat := cloneManagedNodeMaterialization(nodes[i].Materialize)
		mat.MemorySnapshots = append([]store.SnapshotFile(nil), files...)
		nodes[i].Materialize = mat
	}
	spec.Nodes = nodes
}

func managedPlatformCLIAttacherFromEnv(internalBaseURL string) func(context.Context, *managed.RunSpec) error {
	signer, err := platformcli.NewSigner([]byte(os.Getenv("FUSION_SANDBOX_TOKEN_KEY")))
	if err != nil {
		return nil
	}
	return managedPlatformCLIAttacher(signer, strings.TrimRight(strings.TrimSpace(internalBaseURL), "/")+platformcli.BasePath)
}

func managedPlatformCLIAttacher(signer *platformcli.Signer, endpoint string) func(context.Context, *managed.RunSpec) error {
	if signer == nil || strings.TrimSpace(endpoint) == "" {
		return nil
	}
	return func(_ context.Context, spec *managed.RunSpec) error {
		return attachManagedPlatformCLIToSpec(signer, endpoint, spec)
	}
}

func attachManagedPlatformCLIToSpec(signer *platformcli.Signer, endpoint string, spec *managed.RunSpec) error {
	if spec == nil {
		return nil
	}
	wsID := strings.TrimSpace(spec.WorkspaceID)
	subjectID := strings.TrimSpace(spec.ActorUserID)
	runID := strings.TrimSpace(spec.RunID)
	if wsID == "" || subjectID == "" || runID == "" {
		return nil
	}
	orgID := ""
	if spec.WorkspaceScope != nil {
		orgID = strings.TrimSpace(spec.WorkspaceScope.OrgID)
	}
	scopeIn := resolveManagedSpecMemoryScope(spec)
	token, err := signer.Sign(platformcli.Claims{
		SubjectID:          subjectID,
		OrganizationID:     orgID,
		WorkspaceID:        wsID,
		ScopeKind:          platformcli.ScopeManagedRun,
		ExecutionID:        runID,
		AgentID:            strings.TrimSpace(spec.AgentID),
		AudienceKind:       string(spec.AudienceKind),
		AudienceID:         scopeIn.AudienceID,
		MemoryScopeKind:    scopeIn.Kind,
		MemorySharedOwner:  scopeIn.SharedOwner,
		IsExternalIM:       scopeIn.IsExternalIM,
		IsMultiUserSession: scopeIn.IsMultiUserSession,
		DisablePersonalMem: !scopeIn.IncludePersonalBase,
	}, 2*time.Hour)
	if err != nil {
		return err
	}
	nodes := append([]managed.NodeSpec(nil), spec.Nodes...)
	for i := range nodes {
		mat := cloneManagedNodeMaterialization(nodes[i].Materialize)
		if mat.PlatformCLI == nil {
			mat.PlatformCLI = &managed.PlatformCLIAccess{Endpoint: endpoint, Token: token}
		} else {
			cliCopy := *mat.PlatformCLI
			cliCopy.Endpoint, cliCopy.Token = endpoint, token
			mat.PlatformCLI = &cliCopy
		}
		nodes[i].Materialize = mat
	}
	spec.Nodes = nodes
	return nil
}

func cloneManagedNodeMaterialization(in *managed.NodeMaterializationSpec) *managed.NodeMaterializationSpec {
	if in == nil {
		return &managed.NodeMaterializationSpec{}
	}
	cp := *in
	cp.MemorySnapshots = append([]store.SnapshotFile(nil), in.MemorySnapshots...)
	return &cp
}

func resolveManagedAutomationCluster(in executionInputs, pool *e2bpool.Pool, fallbackClusterID string) managedworker.ClusterResolver {
	if in.sandboxRuntimeService == nil {
		return nil
	}
	return func(ctx context.Context, workspaceID string) (string, error) {
		profile, err := in.sandboxRuntimeService.ResolveAgents(ctx, workspaceID)
		if err != nil {
			return "", err
		}
		clusterID := firstNonEmptyValue(strings.TrimSpace(profile.ProviderInstanceID), fallbackClusterID)
		if !pool.HasCluster(clusterID) {
			return "", fmt.Errorf("%w: E2B automation cluster %q is not mounted", agentsservice.ErrUnavailable, clusterID)
		}
		if err := in.sandboxRuntimeService.RequireRunnableTaskCluster(ctx, clusterID); err != nil {
			return "", err
		}
		return clusterID, nil
	}
}

func wireManagedE2BHandlers(
	rt *managedE2BRuntime,
	pool *e2bpool.Pool,
	orch *managed.Orchestrator,
	runStore managed.Store,
	modelProxy *managed.ModelProxy,
	mcpBridge *managed.MCPBridge,
	previewStatic string,
	scopedKey []byte,
	livePeerToken string,
) {
	rt.livePeerToken = livePeerToken
	rt.previewProxy = managed.NewPreviewProxy(pool, previewStatic, managed.WithPreviewScopedTokenKey(scopedKey))
	rt.managedLLM = modelProxy
	rt.managedMCP = mcpBridge
	rt.managedLive = managed.NewLivePeerHandler(
		orch.Live(),
		livePeerToken,
		managed.WithLivePeerStore(runStore),
		managed.WithLivePeerCancel(func(wsID, runID string) {
			orch.CancelLocalExecution(wsID, runID)
		}),
	)
}

func resolveManagedInternalAuth(previewToken string, sandboxTokenKey []byte) (previewStatic string, scopedKey []byte, livePeerToken string) {
	previewStatic = strings.TrimSpace(previewToken)
	scopedKey = bytes.Clone(sandboxTokenKey)
	if previewStatic == "" && len(scopedKey) == 0 {
		ephemeral := make([]byte, 32)
		_, _ = rand.Read(ephemeral)
		scopedKey = ephemeral
	}
	livePeerToken = previewStatic
	if livePeerToken == "" {
		mac := hmac.New(sha256.New, scopedKey)
		_, _ = mac.Write([]byte("managed-live-peer:v1"))
		livePeerToken = hex.EncodeToString(mac.Sum(nil))
	}
	return previewStatic, scopedKey, livePeerToken
}

func openManagedE2BPool(cfg managedE2BSettings, in executionInputs) (*e2bpool.Pool, error) {
	pool, err := e2bpool.NewPool(cfg.clusters...)
	if err != nil {
		return nil, failStartup(2, "configure Managed E2B cluster pool", err)
	}
	if in.postgresPool != nil && in.keyProvider != nil {
		tokenStore, tokenErr := e2bpool.NewPostgresTokenStore(in.postgresPool, in.keyProvider)
		if tokenErr != nil {
			return nil, failStartup(2, "configure Managed E2B sandbox token store", tokenErr)
		}
		pool.SetTokenStore(tokenStore)
	}
	return pool, nil
}

func (rt *managedE2BRuntime) runActiveChecker() e2bpool.ActiveRunChecker {
	return func(ctx context.Context, workspaceID, runID string) (bool, error) {
		rec, err := rt.store.GetRun(ctx, workspaceID, runID)
		if err != nil {
			if errors.Is(err, managed.ErrRunNotFound) {
				return false, nil
			}
			return true, err
		}
		if !rec.State.Terminal() {
			return true, nil
		}
		if rec.Spec.RetainSandboxOnExit && time.Since(rec.UpdatedAt) < 35*time.Minute {
			return true, nil
		}
		return false, nil
	}
}

func openManagedE2BStores(in executionInputs) (e2bpool.TemplateRepository, managed.Store, error) {
	if in.postgresPool == nil {
		return e2bpool.NewMemoryTemplateRepository(), managed.NewMemoryStore(), nil
	}
	e2bRepo := e2bpool.NewPostgresTemplateRepository(in.postgresPool)
	if err := migrateForStartup(in.skipMigrations, e2bRepo.Migrate); err != nil {
		return nil, nil, failStartup(1, "configure Managed E2B template repository", err)
	}
	runStore := managed.NewPostgresStore(in.postgresPool)
	if err := migrateForStartup(in.skipMigrations, runStore.Migrate); err != nil {
		return nil, nil, failStartup(1, "configure Managed E2B run store", err)
	}
	return e2bRepo, runStore, nil
}

func openManagedE2BBlobSink(cfg managedE2BSettings, in executionInputs) (transcriptstore.BlobSink, error) {
	if cfg.s3UseMemory || (in.postgresPool == nil && strings.TrimSpace(cfg.s3.Endpoint) == "") {
		return transcriptstore.NewMemoryBlobSink(), nil
	}
	sink, err := transcriptstore.NewS3BlobSink(cfg.s3)
	if err != nil {
		return nil, err
	}
	if cfg.transcriptRetentionDays > 0 {
		ruleCtx, cancel := context.WithTimeout(defaultContext(in.ctx), 5*time.Second)
		defer cancel()
		if ruleErr := sink.EnsureLifecycleRule(ruleCtx, cfg.transcriptRetentionDays); ruleErr != nil {
			slog.Warn("apply managed transcript S3 lifecycle rule", "bucket", cfg.s3.Bucket, "retention_days", cfg.transcriptRetentionDays, "error", ruleErr)
		}
	}
	return sink, nil
}

func (rt *managedE2BRuntime) onChildTaskTerminal(ctx context.Context, event remotetask.TaskTerminalNotification) error {
	if rt == nil || rt.worker == nil {
		return nil
	}
	status := "failed"
	switch event.Status {
	case remotetask.TaskCompleted:
		status = "completed"
	case remotetask.TaskCanceled:
		status = "canceled"
	}
	return rt.worker.OnChildTaskTerminal(ctx, event.TaskID, status, event.Title)
}
