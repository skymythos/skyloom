// Package managedworker implements agentsservice.Worker over control-plane managed E2B orchestration.
package managedworker

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"runtime"
	"slices"
	"strings"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/dagengine"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

const (
	defaultModelAPIKeyEnv = "FUSION_MODEL_API_KEY"
	// Automation 节点在每次 Run 独占的 Sandbox 可写目录中启动，物理避开 /tmp/fusion-runtime 配置暂存区。
	automationWorkDir = "/workspace/run"
)

// ClusterResolver 根据工作区动态解析本次 Automation Run 使用的 E2B 集群 ID。
// 返回空字符串时由 Worker 回落到默认集群；返回非空错误时拒绝本次创建。
type ClusterResolver func(ctx context.Context, workspaceID string) (string, error)

// Option 配置 Worker 的可选行为。
type Option func(*Worker)

// WithClusterResolver 配置按运行目录动态解析 Automation E2B 集群的函数。
func WithClusterResolver(resolver ClusterResolver) Option {
	return func(w *Worker) { w.resolveCluster = resolver }
}

// WithPlatform 显式覆盖 Worker 上报的 sandbox 运行平台（默认 linux/<GOARCH>）。
func WithPlatform(platform string) Option {
	return func(w *Worker) {
		if trimmed := strings.TrimSpace(platform); trimmed != "" {
			w.platform = trimmed
		}
	}
}

// WithLegacyRunLookup returns a copy that can project records created before
// managed execution persisted the digest of the admitted Automation run.
func (w *Worker) WithLegacyRunLookup(lookup func(context.Context, string, string) (automation.Run, error)) *Worker {
	worker := *w
	worker.lookupLegacyRun = lookup
	return &worker
}

// Worker implements agentsservice.Worker backed by *managed.Orchestrator and an E2B cluster ID.
type Worker struct {
	orch            *managed.Orchestrator
	clusterID       string
	platform        string
	resolveCluster  ClusterResolver
	lookupLegacyRun func(context.Context, string, string) (automation.Run, error)
}

var _ agentsservice.Worker = (*Worker)(nil)

// New constructs a Worker dispatching Automation runs onto clusterID via orch.
func New(orch *managed.Orchestrator, clusterID string, opts ...Option) (*Worker, error) {
	if orch == nil || strings.TrimSpace(clusterID) == "" {
		return nil, fmt.Errorf("%w: orchestrator and clusterID are required", agentsservice.ErrInvalid)
	}
	w := &Worker{orch: orch, clusterID: strings.TrimSpace(clusterID), platform: "linux/" + runtime.GOARCH}
	for _, opt := range opts {
		if opt != nil {
			opt(w)
		}
	}
	return w, nil
}

// Info 上报工作区 Automation E2B 沙箱的执行平台，供发布与试运行校验 CLI 包兼容性。
func (w *Worker) Info(ctx context.Context, workspaceID string) (automation.WorkerInfo, error) {
	if _, err := w.resolveTargetCluster(ctx, workspaceID); err != nil {
		return automation.WorkerInfo{}, err
	}
	return automation.WorkerInfo{Platform: w.platform}, nil
}

// Start compiles req into a managed.RunSpec, enqueues execution, and returns an initial Run view.
func (w *Worker) Start(ctx context.Context, req automation.ExecuteRequest) (automation.Run, error) {
	clusterID, err := w.resolveTargetCluster(ctx, req.WorkspaceID())
	if err != nil {
		return automation.Run{}, err
	}
	spec, err := w.buildRunSpec(req, clusterID, 1)
	if err != nil {
		return automation.Run{}, err
	}
	rec, err := w.orch.SubmitRun(ctx, spec)
	if err != nil {
		return automation.Run{}, err
	}
	return w.projectRun(ctx, rec, &req)
}

// Get fetches current managed run progress formatted as automation.Run.
func (w *Worker) Get(ctx context.Context, workspaceID, runID string) (automation.Run, error) {
	rec, err := w.orch.GetRun(ctx, workspaceID, runID)
	if err != nil {
		return automation.Run{}, mapStoreError(err)
	}
	return w.projectRun(ctx, rec, nil)
}

// Cancel terminates an active Automation run and releases its E2B sandbox.
func (w *Worker) Cancel(ctx context.Context, workspaceID, runID string) (automation.Run, error) {
	if _, err := w.Get(ctx, workspaceID, runID); err != nil {
		return automation.Run{}, err
	}
	rec, err := w.orch.CancelRun(ctx, workspaceID, runID, "canceled by automation control plane")
	if err != nil {
		return automation.Run{}, mapStoreError(err)
	}
	return w.projectRun(ctx, rec, nil)
}

// Recover re-attaches or restarts execution for an Automation run across control-plane restarts.
// 已落库的 Run 复用其原 ClusterID，避免运行目录调整默认集群后中断恢复。
func (w *Worker) Recover(ctx context.Context, req automation.ExecuteRequest) (automation.Run, error) {
	wsID, runID := strings.TrimSpace(req.WorkspaceID()), strings.TrimSpace(req.RunID)
	if wsID == "" || runID == "" {
		return automation.Run{}, agentsservice.ErrInvalid
	}
	clusterID, err := w.recoverClusterID(ctx, wsID, runID)
	if err != nil {
		return automation.Run{}, err
	}
	spec, err := w.buildRunSpec(req, clusterID, 1)
	if err != nil {
		return automation.Run{}, err
	}
	rec, err := w.orch.SubmitRun(ctx, spec)
	if err != nil {
		return automation.Run{}, err
	}
	return w.projectRun(ctx, rec, &req)
}

func (w *Worker) recoverClusterID(ctx context.Context, wsID, runID string) (string, error) {
	existing, err := w.orch.GetRun(ctx, wsID, runID)
	if err == nil {
		if existingCluster := strings.TrimSpace(existing.Spec.ClusterID); existingCluster != "" {
			return existingCluster, nil
		}
	} else if !errors.Is(err, managed.ErrRunNotFound) {
		return "", mapStoreError(err)
	}
	return w.resolveTargetCluster(ctx, wsID)
}

func (w *Worker) resolveTargetCluster(ctx context.Context, workspaceID string) (string, error) {
	if w.resolveCluster == nil {
		return w.clusterID, nil
	}
	resolved, err := w.resolveCluster(ctx, strings.TrimSpace(workspaceID))
	if err != nil {
		return "", err
	}
	if trimmed := strings.TrimSpace(resolved); trimmed != "" {
		return trimmed, nil
	}
	return w.clusterID, nil
}

// InvokeChildTask creates an idempotent child Task and parks the parent Automation Run in StateWaiting
// while releasing its idle E2B sandbox.
func (w *Worker) InvokeChildTask(
	ctx context.Context,
	rec managed.RunRecord,
	nodeID string,
	attempt int,
	idempotencyKey string,
	dagState map[string]dagengine.State,
	createChild func(context.Context) (string, error),
) (string, error) {
	if createChild == nil {
		return "", fmt.Errorf("%w: child task creator is required", agentsservice.ErrInvalid)
	}
	childTaskID, err := createChild(ctx)
	if err != nil {
		return "", err
	}
	if _, err := w.orch.ParkForChildTask(ctx, rec, nodeID, attempt, idempotencyKey, childTaskID, dagState); err != nil {
		return "", err
	}
	return childTaskID, nil
}

// OnChildTaskTerminal wakes any waiting parent Automation Run when a child Task reaches terminal status.
func (w *Worker) OnChildTaskTerminal(ctx context.Context, childTaskID, status, summary string) error {
	if w == nil || strings.TrimSpace(childTaskID) == "" {
		return nil
	}
	invState, payload := managed.ChildTaskTerminalResult(childTaskID, status, summary)
	_, _, err := w.orch.WakeChildTask(ctx, childTaskID, invState, payload)
	if errors.Is(err, managed.ErrInvocationNotFound) {
		return nil
	}
	return err
}

func (w *Worker) buildRunSpec(req automation.ExecuteRequest, clusterID string, generation uint64) (managed.RunSpec, error) {
	wsID := strings.TrimSpace(req.WorkspaceID())
	runID := strings.TrimSpace(req.RunID)
	if wsID == "" || runID == "" {
		return managed.RunSpec{}, agentsservice.ErrInvalid
	}
	if strings.TrimSpace(clusterID) == "" {
		clusterID = w.clusterID
	}
	models := indexCredentials(req.Models)
	deps := collectDependencies(req.Revision.Definition.Graph.Edges)
	matByNode := indexNodeMaterialization(req.Nodes)

	nodes := make([]managed.NodeSpec, 0, len(req.Revision.Definition.Graph.WorkNodes))
	var imageDigest, templateKey string
	for _, n := range req.Revision.Definition.Graph.WorkNodes {
		mat := matByNode[n.ID]
		node := convertWorkNode(n, req.UserMessage, deps[n.ID], models, mat, req.Downloads)
		if req.Revision.Definition.AuthoringVersion == automation.ManagedAgentAuthoring {
			if err := bindPublishedStep(&node, n, req, mat.Memory); err != nil {
				return managed.RunSpec{}, fmt.Errorf("%w: node %q: %w", agentsservice.ErrInvalid, n.ID, err)
			}
			if n.ManagedImageDigest != "" || n.ManagedImageTemplateID != "" {
				if (imageDigest != "" || templateKey != "") && (imageDigest != n.ManagedImageDigest || templateKey != n.ManagedImageTemplateID) {
					return managed.RunSpec{}, fmt.Errorf("%w: node %q requires an incompatible sandbox image", agentsservice.ErrInvalid, n.ID)
				}
				imageDigest, templateKey = n.ManagedImageDigest, n.ManagedImageTemplateID
			}
		}
		nodes = append(nodes, node)
	}
	policy := req.Revision.Definition.Policy
	timeoutSeconds := 0
	if policy != nil && policy.TimeoutMinutes > 0 {
		timeoutSeconds = policy.TimeoutMinutes * 60
	}
	waitTimeoutSeconds := int(automation.EffectiveWaitTTL(policy).Seconds())
	return managed.RunSpec{
		WorkspaceID:        wsID,
		RunID:              runID,
		Domain:             managed.DomainAutomation,
		ActorUserID:        strings.TrimSpace(req.RunAs),
		ClusterID:          strings.TrimSpace(clusterID),
		ImageDigest:        imageDigest,
		TemplateKey:        templateKey,
		Parallelism:        max(len(nodes), 1),
		TimeoutSeconds:     timeoutSeconds,
		WaitTimeoutSeconds: waitTimeoutSeconds,
		Nodes:              nodes,
		Automation:         &managed.AutomationExecution{Digest: req.Revision.Digest, Generation: max(generation, 1)},
	}, nil
}

func buildWorkerNodeMaterialization(mat automation.NodeMaterialization, downloads *automation.CapabilityDownloads) *managed.NodeMaterializationSpec {
	if len(mat.Packages) == 0 && len(mat.MCPEndpoints) == 0 && len(mat.LarkCLI) == 0 && len(mat.GitCredentials) == 0 {
		return nil
	}
	spec := &managed.NodeMaterializationSpec{
		LarkCLI:        slices.Clone(mat.LarkCLI),
		GitCredentials: slices.Clone(mat.GitCredentials),
	}
	for _, pkg := range mat.Packages {
		item := managed.SkillPackageSpec{
			Kind:   pkg.Kind,
			Name:   pkg.Name,
			Digest: pkg.Digest,
		}
		if downloads != nil && strings.TrimSpace(pkg.Digest) != "" {
			item.DownloadURL = downloads.URL(pkg.Digest)
			item.DownloadToken = downloads.Token
		}
		spec.Packages = append(spec.Packages, item)
	}
	for _, ep := range mat.MCPEndpoints {
		hdrs := make(map[string]string, len(ep.Headers))
		for _, h := range ep.Headers {
			if k := strings.TrimSpace(h.Name); k != "" {
				hdrs[k] = h.Value
			}
		}
		spec.MCPServers = append(spec.MCPServers, managed.MCPServerSpec{
			Name:    ep.Name,
			Type:    "http",
			URL:     ep.URL,
			Headers: hdrs,
		})
	}
	return spec
}

func indexCredentials(creds []automation.ModelCredential) map[string]automation.ModelCredential {
	out := make(map[string]automation.ModelCredential, len(creds))
	for _, c := range creds {
		out[c.Ref] = c
	}
	return out
}

func indexNodeMaterialization(nodes []automation.NodeMaterialization) map[string]automation.NodeMaterialization {
	out := make(map[string]automation.NodeMaterialization, len(nodes))
	for _, n := range nodes {
		out[n.NodeID] = n
	}
	return out
}

func collectDependencies(edges []automation.Edge) map[string][]string {
	out := make(map[string][]string)
	for _, e := range edges {
		out[e.Target] = append(out[e.Target], e.Source)
	}
	return out
}

func resolveCredentialForNode(n automation.Node, models map[string]automation.ModelCredential) automation.ModelCredential {
	if cred, ok := models[n.Model]; ok {
		return cred
	}
	if n.FallbackModel != "" {
		if cred, ok := models[n.FallbackModel]; ok {
			return cred
		}
	}
	return automation.ModelCredential{}
}

func resolveRuntimeID(n automation.Node, protocol string) string {
	for _, candidate := range []string{n.RuntimeID, n.RuntimeOverride} {
		if trimmed := strings.TrimSpace(candidate); trimmed != "" {
			return trimmed
		}
	}
	if def, ok := agentruntime.Default(protocol); ok {
		return def.RuntimeID
	}
	return agentruntime.DefaultTaskRuntimeID
}

func cloneMaterializedValues(vals map[string]string) map[string]string {
	if len(vals) == 0 {
		return nil
	}
	return maps.Clone(vals)
}

func convertVaultSecrets(bindings []automation.VaultSecretBinding) []managed.VaultSecretBinding {
	if len(bindings) == 0 {
		return nil
	}
	out := make([]managed.VaultSecretBinding, 0, len(bindings))
	for _, b := range bindings {
		out = append(out, managed.VaultSecretBinding{
			EnvName:      b.EnvName,
			EntryID:      b.EntryID,
			OrgID:        b.OrgID,
			WorkspaceID:  b.WorkspaceID,
			OwnerID:      b.OwnerID,
			Purpose:      b.Purpose,
			AllowedHosts: slices.Clone(b.AllowedHosts),
		})
	}
	return out
}

func mapStoreError(err error) error {
	if errors.Is(err, managed.ErrRunNotFound) {
		return agentsservice.ErrNotFound
	}
	return err
}
