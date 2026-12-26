// Package managedrunner implements sandbox.Provider and runnerport.Client over E2B sandboxes
// and control-plane managed orchestration without launching in-sandbox Go runner servers.
package managedrunner

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

const (
	e2bEndpointPrefix        = "https://e2b.fusion.internal/"
	defaultPreviewPort       = 3000
	maxCachedProviderHandles = 4096
)

// ProviderOption configures optional E2B Provider behavior such as preview routing.
type ProviderOption func(*Provider)

// WithPreviewBaseURL configures the control-plane base URL used to populate RunnerAccess.WebEndpoint
// pointing at /internal/e2b-preview/<clusterID>/<sandboxID>/<port>/.
func WithPreviewBaseURL(baseURL string, port int) ProviderOption {
	return func(p *Provider) {
		p.previewBaseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
		if port > 0 && port <= 65535 {
			p.previewPort = port
		}
	}
}

// WithIsolatedPreviewOpenPath 配置使用独立预览域票据重定向入口（/api/v1/preview-sessions/open），取代旧同源 /internal/e2b-preview/。
func WithIsolatedPreviewOpenPath(openPath string) ProviderOption {
	return func(p *Provider) {
		p.isolatedPreviewOpenPath = strings.TrimSpace(openPath)
	}
}

// Provider implements sandbox.Provider and sandbox.RunnerAccessResolver backed by e2bpool.Pool.
type Provider struct {
	pool                    *e2bpool.Pool
	defaultClusterID        string
	previewBaseURL          string
	isolatedPreviewOpenPath string
	previewPort             int

	mu          sync.RWMutex
	handles     map[string]sandbox.Handle
	handleOrder []string
}

var (
	_ sandbox.Provider             = (*Provider)(nil)
	_ sandbox.RunnerAccessResolver = (*Provider)(nil)
)

// NewProvider constructs an E2B-backed sandbox.Provider routing to defaultClusterID.
func NewProvider(pool *e2bpool.Pool, defaultClusterID string, opts ...ProviderOption) (*Provider, error) {
	if pool == nil || strings.TrimSpace(defaultClusterID) == "" {
		return nil, fmt.Errorf("%w: pool and defaultClusterID are required", e2bpool.ErrInvalidConfig)
	}
	p := &Provider{
		pool:             pool,
		defaultClusterID: strings.TrimSpace(defaultClusterID),
		previewPort:      defaultPreviewPort,
		handles:          make(map[string]sandbox.Handle),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(p)
		}
	}
	return p, nil
}

// Create provisions an E2B sandbox via e2bpool and returns its control-plane Handle.
func (p *Provider) Create(ctx context.Context, spec sandbox.SandboxSpec) (sandbox.Handle, error) {
	clusterID := clusterFromSpec(spec, p.defaultClusterID)
	client, cfg, err := p.pool.Client(clusterID)
	if err != nil {
		return sandbox.Handle{}, err
	}
	templateID := cfg.DefaultTemplate
	if trimmed := strings.TrimSpace(spec.TemplateRef); trimmed != "" && !strings.Contains(trimmed, "@") {
		templateID = trimmed
	}
	installID := strings.TrimSpace(string(spec.InstallationID))
	if installID == "" {
		installID = "fusion-task"
	}
	runtimeGen := runtimeGenerationFromSpec(spec)
	secure := true
	sb, _, err := client.EnsureSandbox(ctx, e2bclient.IdempotencyKey{
		InstallationID:     installID,
		RunID:              spec.TaskID,
		SandboxIncarnation: runtimeGen,
	}, e2bclient.CreateRequest{
		TemplateID: templateID,
		Secure:     &secure,
		Metadata: map[string]string{
			"fusion.workspace_id":       spec.WorkspaceID,
			"fusion.task_id":            spec.TaskID,
			"fusion.sandbox_id":         spec.SandboxID,
			"fusion.runtime_generation": strconv.Itoa(runtimeGen),
		},
	})
	if err != nil {
		return sandbox.Handle{}, err
	}
	p.pool.RememberSandbox(ctx, clusterID, sb)
	endpoint := FormatEndpoint(clusterID, sb.SandboxID)
	genUint64 := uint64(max(runtimeGen, 1))
	handle := sandbox.Handle{
		ID:                 spec.SandboxID,
		TaskID:             spec.TaskID,
		Endpoint:           endpoint,
		WorkspaceID:        spec.WorkspaceID,
		InstallationID:     spec.InstallationID,
		ProviderID:         "e2b",
		ProviderInstanceID: clusterID,
		ProtocolVersion:    sandbox.ProviderProtocolV1,
		RunnerAccess: sandbox.RunnerAccess{
			Mode:        sandbox.RunnerAccessDirect,
			Endpoint:    endpoint,
			WebEndpoint: p.webEndpoint(clusterID, spec.SandboxID, sb.SandboxID, ""),
			Generation:  genUint64,
		},
		Properties: map[string]string{
			"e2b_cluster_id":     clusterID,
			"e2b_sandbox_id":     sb.SandboxID,
			"task_id":            spec.TaskID,
			"workspace_id":       spec.WorkspaceID,
			"runtime_generation": strconv.Itoa(runtimeGen),
		},
	}
	p.mu.Lock()
	p.putHandleLocked(handle)
	p.mu.Unlock()
	return handle, nil
}

// Get returns current sandbox readiness from the underlying E2B cluster.
func (p *Provider) Get(ctx context.Context, handle sandbox.Handle) (sandbox.Status, error) {
	clusterID, e2bID := resolveHandleIDs(handle, p.defaultClusterID)
	client, _, err := p.pool.Client(clusterID)
	if err != nil {
		return sandbox.Status{}, err
	}
	info, err := client.Get(ctx, e2bID)
	if err != nil {
		if errors.Is(err, e2bclient.ErrNotFound) {
			p.evictStaleHandle(ctx, clusterID, e2bID, handle.ID)
			return sandbox.Status{}, sandbox.ErrNotFound
		}
		return sandbox.Status{}, err
	}
	if info.State == e2bclient.StateKilling {
		p.evictStaleHandle(ctx, clusterID, e2bID, handle.ID)
	}
	phase := mapE2BPhase(info.State)
	endpoint := FormatEndpoint(clusterID, e2bID)
	return sandbox.Status{
		Phase:    phase,
		Ready:    phase == sandbox.PhaseRunning,
		Endpoint: endpoint,
		RunnerAccess: sandbox.RunnerAccess{
			Mode:        sandbox.RunnerAccessDirect,
			Endpoint:    endpoint,
			WebEndpoint: p.webEndpoint(clusterID, handle.ID, e2bID, handle.Properties["e2b_preview_port"]),
			Generation:  handleGeneration(handle),
		},
	}, nil
}

// List returns active handles tracked in this control-plane installation.
func (p *Provider) List(ctx context.Context) ([]sandbox.Handle, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := make([]sandbox.Handle, 0, len(p.handles))
	for _, h := range p.handles {
		out = append(out, h)
	}
	return out, nil
}

// HasTask reports whether a live Task handle currently exists for taskID,
// recovering handles from E2B cluster metadata after control-plane restarts.
func (p *Provider) HasTask(ctx context.Context, taskID string) bool {
	trimmed := strings.TrimSpace(taskID)
	if p == nil || trimmed == "" {
		return false
	}
	p.mu.RLock()
	for _, h := range p.handles {
		if h.TaskID == trimmed {
			p.mu.RUnlock()
			return true
		}
	}
	p.mu.RUnlock()
	return p.recoverTaskHandle(ctx, trimmed)
}

func (p *Provider) recoverTaskHandle(ctx context.Context, taskID string) bool {
	lookupCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	for _, cluster := range p.pool.ListClusters() {
		client, _, err := p.pool.Client(cluster.ClusterID)
		if err != nil {
			continue
		}
		items, err := client.List(lookupCtx, map[string]string{"fusion.task_id": taskID})
		if err != nil {
			continue
		}
		for _, sb := range items {
			if sb.State == e2bclient.StateKilling || sb.Metadata["fusion.task_id"] != taskID {
				continue
			}
			p.cacheRecoveredHandle(cluster.ClusterID, taskID, sb)
			return true
		}
	}
	return false
}

func (p *Provider) cacheRecoveredHandle(clusterID, taskID string, sb e2bclient.SandboxInfo) {
	logicalID := strings.TrimSpace(sb.Metadata["fusion.sandbox_id"])
	if logicalID == "" {
		logicalID = sb.SandboxID
	}
	endpoint := FormatEndpoint(clusterID, sb.SandboxID)
	wsID := strings.TrimSpace(sb.Metadata["fusion.workspace_id"])
	gen := parseGenerationString(sb.Metadata["fusion.runtime_generation"])
	handle := sandbox.Handle{
		ID:                 logicalID,
		TaskID:             taskID,
		Endpoint:           endpoint,
		WorkspaceID:        wsID,
		ProviderID:         "e2b",
		ProviderInstanceID: clusterID,
		ProtocolVersion:    sandbox.ProviderProtocolV1,
		RunnerAccess: sandbox.RunnerAccess{
			Mode:        sandbox.RunnerAccessDirect,
			Endpoint:    endpoint,
			WebEndpoint: p.webEndpoint(clusterID, logicalID, sb.SandboxID, ""),
			Generation:  clampPositiveUint64(gen),
		},
		Properties: map[string]string{
			"e2b_cluster_id":     clusterID,
			"e2b_sandbox_id":     sb.SandboxID,
			"task_id":            taskID,
			"workspace_id":       wsID,
			"runtime_generation": strconv.Itoa(gen),
		},
	}
	p.mu.Lock()
	p.putHandleLocked(handle)
	p.mu.Unlock()
}

// Bind records the task/workspace correlation on handle.
func (p *Provider) Bind(_ context.Context, handle sandbox.Handle, taskID, workspaceID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if handle.Properties == nil {
		handle.Properties = make(map[string]string)
	}
	handle.WorkspaceID = workspaceID
	handle.TaskID = taskID
	handle.Properties["workspace_id"] = workspaceID
	handle.Properties["task_id"] = taskID
	p.putHandleLocked(handle)
	return nil
}

func (p *Provider) putHandleLocked(handle sandbox.Handle) {
	if _, exists := p.handles[handle.ID]; !exists {
		p.handleOrder = append(p.handleOrder, handle.ID)
	}
	p.handles[handle.ID] = handle
	for len(p.handles) > maxCachedProviderHandles && len(p.handleOrder) > 0 {
		oldest := p.handleOrder[0]
		p.handleOrder = p.handleOrder[1:]
		delete(p.handles, oldest)
	}
	if len(p.handleOrder) > 2*maxCachedProviderHandles {
		p.compactHandleOrderLocked()
	}
}

func (p *Provider) compactHandleOrderLocked() {
	kept := make([]string, 0, len(p.handles))
	for _, id := range p.handleOrder {
		if _, ok := p.handles[id]; ok {
			kept = append(kept, id)
		}
	}
	p.handleOrder = kept
}

func (p *Provider) evictStaleHandle(ctx context.Context, clusterID, e2bID, handleID string) {
	p.pool.ForgetSandbox(ctx, clusterID, e2bID)
	p.mu.Lock()
	delete(p.handles, handleID)
	p.mu.Unlock()
}

// Delete releases the remote E2B sandbox immediately.
func (p *Provider) Delete(ctx context.Context, handle sandbox.Handle) error {
	clusterID, e2bID := resolveHandleIDs(handle, p.defaultClusterID)
	client, _, err := p.pool.Client(clusterID)
	if err != nil {
		return err
	}
	err = client.Delete(ctx, e2bID)
	if errors.Is(err, e2bclient.ErrNotFound) {
		err = nil
	}
	p.pool.ForgetSandbox(ctx, clusterID, e2bID)
	p.mu.Lock()
	delete(p.handles, handle.ID)
	p.mu.Unlock()
	return err
}

// ResolveRunnerAccess returns the synthetic e2b runner access endpoint and optional preview proxy URL.
func (p *Provider) ResolveRunnerAccess(_ context.Context, handle sandbox.Handle) (sandbox.RunnerAccess, error) {
	clusterID, e2bID := resolveHandleIDs(handle, p.defaultClusterID)
	return sandbox.RunnerAccess{
		Mode:        sandbox.RunnerAccessDirect,
		Endpoint:    FormatEndpoint(clusterID, e2bID),
		WebEndpoint: p.webEndpoint(clusterID, handle.ID, e2bID, handle.Properties["e2b_preview_port"]),
		Generation:  handleGeneration(handle),
	}, nil
}

func (p *Provider) webEndpoint(clusterID, fusionSandboxID, e2bSandboxID, explicitPort string) string {
	if p == nil || (p.previewBaseURL == "" && p.isolatedPreviewOpenPath == "") {
		return ""
	}
	port := p.previewPort
	if port <= 0 {
		port = defaultPreviewPort
	}
	if n, err := strconv.Atoi(strings.TrimSpace(explicitPort)); err == nil && n > 0 && n <= 65535 {
		port = n
	}
	if p.isolatedPreviewOpenPath != "" {
		targetID := strings.TrimSpace(e2bSandboxID)
		if c := strings.TrimSpace(clusterID); c != "" && targetID != "" {
			targetID = c + "~" + targetID
		}
		return fmt.Sprintf("%s?sandboxId=%s&port=%d", p.isolatedPreviewOpenPath, targetID, port)
	}
	pathID := strings.TrimSpace(e2bSandboxID)
	if logical := strings.TrimSpace(fusionSandboxID); logical != "" && logical != pathID {
		pathID = logical + "~" + pathID
	}
	return fmt.Sprintf("%s/internal/e2b-preview/%s/%s/%d/", p.previewBaseURL, strings.TrimSpace(clusterID), pathID, port)
}

// FormatEndpoint encodes (clusterID, sandboxID) as an in-process E2B runner endpoint HTTPS URL
// conforming to sandbox.RunnerAccess validation.
func FormatEndpoint(clusterID, sandboxID string) string {
	return e2bEndpointPrefix + strings.TrimSpace(clusterID) + "/" + strings.TrimSpace(sandboxID)
}

// ParseEndpoint extracts (clusterID, sandboxID) from an E2B runner endpoint URL.
func ParseEndpoint(endpoint string) (string, string, bool) {
	trimmed := strings.TrimSpace(endpoint)
	var rest string
	switch {
	case strings.HasPrefix(trimmed, e2bEndpointPrefix):
		rest = strings.TrimPrefix(trimmed, e2bEndpointPrefix)
	default:
		return "", "", false
	}
	clusterID, sandboxID, ok := strings.Cut(rest, "/")
	if !ok || strings.TrimSpace(clusterID) == "" || strings.TrimSpace(sandboxID) == "" {
		return "", "", false
	}
	return strings.TrimSpace(clusterID), strings.TrimSpace(sandboxID), true
}

func runtimeGenerationFromSpec(spec sandbox.SandboxSpec) int {
	for _, env := range spec.Bootstrap.Runtime.Env {
		if env.Name == "FUSION_TASK_RUNTIME_GENERATION" {
			return parseGenerationString(env.Value)
		}
	}
	return 1
}

func handleGeneration(handle sandbox.Handle) uint64 {
	if gen := parseGenerationString(handle.Properties["runtime_generation"]); gen > 1 {
		return uint64(gen)
	}
	if handle.RunnerAccess.Generation > 1 {
		return handle.RunnerAccess.Generation
	}
	return 1
}

func parseGenerationString(raw string) int {
	if n, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && n >= 1 {
		return n
	}
	return 1
}

func clusterFromSpec(spec sandbox.SandboxSpec, fallback string) string {
	for _, env := range spec.Bootstrap.Runtime.Env {
		if env.Name == "FUSION_E2B_CLUSTER_ID" && strings.TrimSpace(env.Value) != "" {
			return strings.TrimSpace(env.Value)
		}
	}
	return fallback
}

func resolveHandleIDs(handle sandbox.Handle, fallbackCluster string) (string, string) {
	clusterID := strings.TrimSpace(handle.ProviderInstanceID)
	e2bID := strings.TrimSpace(handle.Properties["e2b_sandbox_id"])
	if c, s, ok := ParseEndpoint(handle.Endpoint); ok {
		if clusterID == "" {
			clusterID = c
		}
		if e2bID == "" {
			e2bID = s
		}
	}
	if clusterID == "" {
		clusterID = strings.TrimSpace(handle.Properties["e2b_cluster_id"])
	}
	if clusterID == "" {
		clusterID = fallbackCluster
	}
	if e2bID == "" {
		e2bID = handle.ID
	}
	return clusterID, e2bID
}

func mapE2BPhase(state e2bclient.SandboxState) sandbox.Phase {
	switch state {
	case e2bclient.StateRunning:
		return sandbox.PhaseRunning
	case e2bclient.StatePaused:
		return sandbox.PhasePending
	case e2bclient.StateKilling:
		return sandbox.PhaseSucceeded
	default:
		return sandbox.PhasePending
	}
}
