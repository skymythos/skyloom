// Package remotetask owns task-level routing in the control plane while the
// authoritative DAG, sessions, events, artifacts, and WorkNode Agent Runtime
// processes live in one Kubernetes Sandbox Pod.
package remotetask

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	clonebudget "github.com/SkyMythos-ai/fusion-harness/contracts/repositoryclone/v1"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	goruntime "runtime"
	"strconv"
	"strings"
	"time"

	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	executioncore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution"
	runnerclient "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/client"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	runtimesnapshot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/snapshot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	sandboxmodel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/model"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func New(ctx context.Context, config Config) (*Manager, error) {
	if config.AuthorizeCreation == nil || config.ModelPolicies == nil {
		return nil, errors.New("task creation authorization and model policy source are required")
	}
	if config.Provider == nil || config.ResolveModel == nil || config.ResolveGit == nil {
		return nil, errors.New("remote task provider, model resolver, and Git resolver are required")
	}
	if config.Repository == nil {
		return nil, errors.New("remote task PostgreSQL repository is required")
	}
	creationRepository, ok := config.Repository.(creationRepository)
	if !ok {
		return nil, errors.New("remote task PostgreSQL repository does not support durable creation jobs")
	}
	if config.InstallationID == "" {
		config.InstallationID = "fusion-local"
	}
	if err := config.InstallationID.Validate(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(config.TemplateRef) == "" {
		config.TemplateRef = "pod-template-v1"
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	if config.SecretLeases == nil {
		config.SecretLeases = sandbox.NewMemorySecretLeaseBroker(config.Now)
	}
	if config.SecretLeaseTTL <= 0 {
		config.SecretLeaseTTL = 2 * time.Hour
	}
	if len(config.RunnerTokenKey) < 32 {
		return nil, errors.New("runner token key must contain at least 32 bytes")
	}
	if strings.TrimSpace(config.GitProxyAddress) == "" {
		config.GitProxyAddress = "127.0.0.1:8082"
	}
	var cloneResolveIPs func(context.Context, string) ([]net.IP, error)
	if endpoint := strings.TrimSpace(config.GitCloneDNSOverHTTPS); endpoint != "" {
		resolver, resolverErr := newCloneDNSOverHTTPSResolver(endpoint)
		if resolverErr != nil {
			return nil, resolverErr
		}
		cloneResolveIPs = resolver
	}
	if config.ReadyTimeout <= 0 {
		config.ReadyTimeout = 90 * time.Second
	}
	cloneBudget, err := clonebudget.LoadBudget()
	if err != nil {
		return nil, err
	}
	// 凭据必须覆盖仓库准备、能力物化和 Runner 启动，避免克隆仍在传输时进入过期恢复。
	config.SecretLeaseTTL = max(config.SecretLeaseTTL, cloneBudget.BootstrapTimeout(config.ReadyTimeout)+time.Minute)
	customRunnerDialer := config.DialRunnerPort != nil
	if config.DialRunnerAccessPort == nil {
		config.DialRunnerAccessPort = func(access sandbox.RunnerAccess, token string) (runnerport.Client, error) {
			if err := access.Validate(); err != nil {
				return nil, err
			}
			if !customRunnerDialer {
				options := make([]runnerclient.V1Option, 0, 1)
				if access.Mode == sandbox.RunnerAccessRelay {
					options = append(options, runnerclient.WithV1RouteID(access.RouteID))
				}
				client, err := runnerclient.NewV1(access.Endpoint, token, options...)
				if err != nil {
					return nil, err
				}
				return client, nil
			}
			endpoint := access.Endpoint
			if access.Mode == sandbox.RunnerAccessRelay {
				endpoint = strings.TrimRight(endpoint, "/") + "/" + url.PathEscape(access.RouteID)
			}
			return config.DialRunnerPort(endpoint, token)
		}
	}
	if config.RetentionSweepInterval <= 0 {
		config.RetentionSweepInterval = time.Minute
	}
	if strings.TrimSpace(config.CreationWorkerID) == "" {
		workerID, workerErr := randomID("task-creation-worker-")
		if workerErr != nil {
			return nil, workerErr
		}
		config.CreationWorkerID = workerID
	}
	if config.CreationLeaseTTL <= 0 {
		config.CreationLeaseTTL = 30 * time.Second
	}
	if config.CreationPollInterval <= 0 {
		config.CreationPollInterval = 250 * time.Millisecond
	}
	if endpoint := strings.TrimSpace(config.OTLPExporterEndpoint); endpoint != "" {
		parsed, parseErr := url.Parse(endpoint)
		if parseErr != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
			return nil, errors.New("OTLP exporter endpoint must be a safe HTTP(S) base URL")
		}
		protocol := strings.TrimSpace(config.OTLPExporterProtocol)
		if protocol != "" && protocol != "grpc" && protocol != "http/protobuf" {
			return nil, errors.New("OTLP exporter protocol must be grpc or http/protobuf")
		}
		if interval := strings.TrimSpace(config.OTELMetricExportInterval); interval != "" {
			milliseconds, intervalErr := strconv.ParseInt(interval, 10, 64)
			if intervalErr != nil || milliseconds <= 0 {
				return nil, errors.New("OTEL metric export interval must be positive milliseconds")
			}
		}
	}
	managerContext, cancelManager := context.WithCancel(context.WithoutCancel(ctx))
	portableProvider := config.PortableProvider
	if config.ResolveSandbox != nil {
		if portableProvider == nil {
			bridge, bridgeErr := sandboxmodel.NewBridge(config.Provider)
			if bridgeErr != nil {
				cancelManager()
				return nil, bridgeErr
			}
			portableProvider = bridge
		}
	} else if portableProvider != nil {
		cancelManager()
		return nil, errors.New("portable Sandbox provider requires a Sandbox resolver")
	}
	manager := &Manager{
		diagnostics: config.Diagnostics, modelPolicies: config.ModelPolicies, provider: config.Provider, resolveModel: config.ResolveModel, runnerImage: config.RunnerImage,
		taskCLIURL: config.TaskCLIURL, llmProxyBaseURL: strings.TrimRight(strings.TrimSpace(config.LLMProxyBaseURL), "/"), tokenKey: append([]byte(nil), config.RunnerTokenKey...),
		repository: config.Repository, resolveGit: config.ResolveGit, resolveGitRevision: config.ResolveGitRevision, gitProxyAddress: strings.TrimSpace(config.GitProxyAddress),
		personalProviderModels: config.PersonalProviderModels,
		installationID:         config.InstallationID, templateRef: strings.TrimSpace(config.TemplateRef), secretLeases: config.SecretLeases, secretLeaseTTL: config.SecretLeaseTTL,
		readyTimeout: config.ReadyTimeout, cloneBudget: cloneBudget, dialRunnerAccess: config.DialRunnerAccessPort,
		resolveCapabilities: config.ResolveTaskCapabilities, refreshCapabilities: config.RefreshTaskCapabilities, capabilityMaterializerImage: strings.TrimSpace(config.CapabilityMaterializerImage),
		resolveKnowledge: config.ResolveTaskKnowledge, resolveKnowledgeQualityHooks: config.ResolveKnowledgeQualityHooks, resolveRequirements: config.ResolveTaskRequirements, knowledgeBaseURL: strings.TrimRight(strings.TrimSpace(config.KnowledgeBaseURL), "/"), platformCLIURL: strings.TrimRight(strings.TrimSpace(config.PlatformCLIURL), "/"), signPlatformCLIToken: config.SignPlatformCLIToken,
		resolvePersonalMemory:        config.ResolveTaskPersonalMemory,
		resolveProjectMemory:         config.ResolveTaskProjectMemory,
		resolveArtifactConfiguration: config.ResolveArtifactConfiguration,
		validateFlowInputs:           config.ValidateFlowInputs,
		planFlow:                     config.PlanTaskFlow,
		authorizeFlow:                config.AuthorizeTaskFlow,
		resolveRuntime:               config.ResolveTaskRuntime, resolveRuntimeForRequest: config.ResolveTaskRuntimeForRequest, resolveSandbox: config.ResolveSandbox, reserveResources: config.ReserveResources, releaseResources: config.ReleaseResources, resolveToolchain: config.ResolveTaskToolchain, resolveSelectedConnector: config.ResolveSelectedConnector, portableProvider: portableProvider, retentionSweepInterval: config.RetentionSweepInterval, now: config.Now,
		runtimeSnapshots: config.RuntimeSnapshots,
		recoveries:       config.Recoveries, creationRepository: creationRepository, authorizeCreation: config.AuthorizeCreation,
		creationWorkerID: strings.TrimSpace(config.CreationWorkerID), creationLeaseTTL: config.CreationLeaseTTL, creationPollInterval: config.CreationPollInterval,
		runnerRelayEndpoint:  strings.TrimRight(strings.TrimSpace(config.RunnerRelayEndpoint), "/"),
		usesInProcessRunner:  config.UsesInProcessRunner,
		notifyTaskTerminal:   config.NotifyTaskTerminal,
		observabilityBackend: config.ObservabilityBackend, otlpExporterEndpoint: strings.TrimSpace(config.OTLPExporterEndpoint), otlpExporterProtocol: strings.TrimSpace(config.OTLPExporterProtocol), otelMetricExportInterval: strings.TrimSpace(config.OTELMetricExportInterval), captureObservationContent: config.CaptureObservationContent,
		observabilityRuns: config.ObservabilityRuns,
		ctx:               managerContext, cancel: cancelManager,
		routes: make(map[string]*route), records: make(map[string]persistedRecord),
		cloneLeases:         make(map[[sha256.Size]byte]*conversationCloneEgressLease),
		cloneResolveIPs:     cloneResolveIPs,
		cloneDialContext:    (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
		cloneLeaseTTL:       conversationCloneLeaseTTL,
		managedRoleLeaseTTL: managedRoleEgressLeaseTTL,
		creationWake:        make(chan struct{}, 1),
	}
	if err := manager.load(); err != nil {
		return nil, err
	}
	manager.restoreObservabilityIndex()
	manager.wg.Add(1)
	go safego.Run("orchestration.runRecovery", manager.runRecovery)
	if manager.resolveRuntime != nil || manager.resolveRuntimeForRequest != nil {
		manager.wg.Add(1)
		go safego.Run("orchestration.runRetentionSweep", manager.runRetentionSweep)
	}
	manager.wg.Add(2)
	go safego.Run("orchestration.runCreationWorker", manager.runCreationWorker)
	go safego.Run("orchestration.runSummaryRefresh", func() { manager.runSummaryRefresh(managerContext) })
	startTerminalNotifications(manager)
	if manager.recoveries != nil {
		manager.wg.Add(1)
		go safego.Run("orchestration.runRecoveryCommands", manager.runRecoveryCommands)
	}
	return manager, nil
}
func (m *Manager) StartDemo(context.Context) (string, error) {
	return "", errors.New("demo task creation is disabled for remote sandboxes")
}
func (m *Manager) RuntimeSnapshot(_ context.Context, workspaceID, taskID string) (FrozenSandboxRuntime, error) {
	m.mu.RLock()
	record, exists := m.records[taskID]
	m.mu.RUnlock()
	if !exists || record.WorkspaceID != workspaceID {
		return FrozenSandboxRuntime{}, ErrTaskNotFound
	}
	result := FrozenSandboxRuntime{TaskID: taskID, WorkspaceID: workspaceID, Runtime: record.Request.Runtime, Selection: record.SandboxSelection, Toolchain: record.ToolchainLock}
	if record.ToolchainLock.SchemaVersion != "" {
		result.ToolchainDigest, _ = record.ToolchainLock.Digest()
	}
	if record.FrozenSandboxSpec != nil {
		digest, err := record.FrozenSandboxSpec.Digest()
		if err != nil {
			return FrozenSandboxRuntime{}, err
		}
		result.SandboxSpecDigest = digest
	}
	return result, nil
}

// AuthorizeConnectorRead is the live workload guard used by Connector Broker.
// A valid signed delegation cannot outlive its Task or be replayed by another
// user/workspace.
func (m *Manager) AuthorizeConnectorRead(ctx context.Context, taskID, userID, workspaceID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.RLock()
	record, exists := m.records[taskID]
	route := m.routes[taskID]
	m.mu.RUnlock()
	if !exists || route == nil || record.WorkspaceID != workspaceID || record.Request.CreatedByUserID != userID {
		return ErrTaskNotFound
	}
	route.mu.RLock()
	deleting, lost, archived, status := route.deleting, route.lost, route.archived, route.last.Status
	route.mu.RUnlock()
	if deleting || lost || archived || status == TaskCompleted || status == TaskFailed || status == TaskCanceled {
		return ErrTaskNotFound
	}
	return nil
}

// Close intentionally does not destroy task sandboxes. They are the durable
// execution authority and must survive a control-plane Pod restart.
func (m *Manager) Close() {
	if m.cancel != nil {
		m.cancel()
	}
	m.wg.Wait()
	m.closeConversationCloneLeases()
	m.mu.RLock()
	runners := make([]runnerport.Client, 0, len(m.routes))
	for _, value := range m.routes {
		value.mu.RLock()
		runners = append(runners, value.runner)
		value.mu.RUnlock()
	}
	m.mu.RUnlock()
	for _, runner := range runners {
		closeRunner(runner)
	}
}

func closeRunner(runner runnerport.Client) {
	if closer, ok := runner.(interface{ Close() error }); ok && closer != nil {
		_ = closer.Close()
	}
}

// createTaskPipeline executes the remote side effects for an already accepted
// Task. It is invoked only by the durable creation worker.
func (m *Manager) createTaskPipeline(ctx context.Context, lease *creationLease, accepted persistedRecord) (string, error) {
	request := accepted.Request
	// FrozenFlow is produced only by the trusted Preflight resolver below.
	request.FrozenFlow = nil
	request.ExecutionCapabilities = nil
	if request.CreatedByUserID == "" {
		return "", errors.New("authenticated task creator is required")
	}
	if retiredLocalRecord(accepted) {
		return "", executioncore.ErrTargetUnavailable
	}
	if accepted.FrozenLifecycleSpec != nil {
		return m.resumeFrozenCreation(ctx, lease, accepted)
	}
	var resolved llmgateway.ResolvedModel
	var err error
	resolved, err = m.resolveRecordModel(ctx, accepted)
	if err != nil {
		return "", fmt.Errorf("resolve task model: %w", err)
	}
	resolved = newTaskModelCapabilities(resolved)
	runtime := RuntimeSelection{Revision: 1, RunnerImage: m.runnerImage, CPURequestMillis: 250, MemoryRequestMiB: 512, CPULimitMillis: 2000, MemoryLimitMiB: 2048}

	if m.resolveRuntime != nil || m.resolveRuntimeForRequest != nil {
		if m.resolveRuntimeForRequest != nil {
			runtime, err = m.resolveRuntimeForRequest(ctx, request)
		} else {
			runtime, err = m.resolveRuntime(ctx)
		}
		if err != nil {
			return "", fmt.Errorf("resolve Sandbox Runtime Profile: %w", err)
		}
	}
	if (m.resolveRuntime != nil || m.resolveRuntimeForRequest != nil) && strings.TrimSpace(runtime.RunnerImage) == "" || runtime.CPURequestMillis <= 0 || runtime.MemoryRequestMiB <= 0 || runtime.CPULimitMillis < runtime.CPURequestMillis || runtime.MemoryLimitMiB < runtime.MemoryRequestMiB {
		return "", errors.New("resolved Sandbox Runtime Profile is invalid")
	}
	request.Runtime = runtime
	var sandboxSelection *sandboxcatalog.Selection
	if m.resolveSandbox != nil {
		if m.resolveRuntimeForRequest != nil && strings.TrimSpace(runtime.ProviderInstanceID) == "" {
			return "", errors.New("resolved Sandbox Runtime Profile has no cluster")
		}
		selection, resolveErr := m.resolveSandbox(ctx, sandboxcatalog.MatchRequest{WorkspaceID: request.WorkspaceID, Platform: "linux/" + goruntime.GOARCH, InstanceID: runtime.ProviderInstanceID}, runtime)
		if resolveErr != nil {
			return "", fmt.Errorf("resolve Sandbox Provider: %w", resolveErr)
		}
		sandboxSelection = &selection
	}
	gatewayURL, parseErr := url.Parse(resolved.BaseURL)
	if parseErr != nil {
		return "", fmt.Errorf("parse remote task LLM gateway URL: %w", parseErr)
	}
	gatewayAuthority := canonicalAuthority(gatewayURL)
	taskID := accepted.TaskID
	request.TaskID = taskID
	// The control plane, not a browser or Runner, owns the immutable execution
	// freeze instant. Persist it before deriving any contract digest.
	request.FrozenAt = m.now().UTC()
	if err := m.resolveRequirementSnapshot(ctx, &request, taskID); err != nil {
		return "", err
	}
	if m.planFlow != nil {
		// 模型规划耗时可能数分钟；先拒绝当前仓库无法使用的已批准云端工具链。
		// 这里只做预检，规划结束后仍重新解析，不能用它替代最终冻结前校验。
		if m.resolveToolchain != nil {
			if _, preflightErr := m.resolveRepositoryEnvironment(ctx, request, runtime); preflightErr != nil {
				return "", fmt.Errorf("preflight task environment: %w", preflightErr)
			}
		}
		request.PlanningModelProtocols = resolved.SupportedProtocols
		request.ExecutionCapabilities, err = m.resolveExecutionCapabilities(ctx, request, resolved, runtime, taskID)
		if err != nil {
			return "", fmt.Errorf("resolve task execution capabilities: %w", err)
		}
		planned, planErr := m.planFlow(taskPlanningContext(ctx, request, resolved), request, taskID)
		if planErr != nil {
			return "", fmt.Errorf("plan task Flow: %w", planErr)
		}
		approved := !planned.ApprovalRequired
		if !approved && m.authorizeFlow != nil {
			approved, planErr = m.authorizeFlow(ctx, planned)
			if planErr != nil {
				return "", fmt.Errorf("authorize task Flow: %w", planErr)
			}
		}
		if !approved {
			return "", fmt.Errorf("plan task Flow: %w", flowplanner.ErrApprovalRequired)
		}
		request.FrozenFlow = &planned
		if err := validatePlanningCapabilities(request.ExecutionCapabilities, planned.ExecutionCapabilities); err != nil {
			return "", fmt.Errorf("freeze task execution capabilities: %w", err)
		}
		// 重试命中已有计划时沿用原探测时间，保持 Snapshot 与 Manifest 摘要不变。
		request.ExecutionCapabilities = planned.ExecutionCapabilities.Clone()
		if planned.Source.Kind == flowplanner.SourceGenerated {
			request.FlowID = "generated"
			request.FlowVersion = fmt.Sprintf("revision-%d", planned.Revision)
		}
	}
	// 仅新建计划施加代码推进约束；恢复分支在此之前返回。
	if request.FrozenFlow != nil || request.ExecutableFlow != nil {
		flow, err := frozenExecutableFlow(request)
		if err != nil {
			return "", err
		}
		if err := validateNewCodePromotion(flow); err != nil {
			return "", fmt.Errorf("plan task code promotion: %w", err)
		}
	}
	resolved, err = freezeTaskModelProtocol(request, resolved)
	if err != nil {
		return "", fmt.Errorf("freeze task model protocol: %w", err)
	}
	request.KnowledgeSnapshotID = ""
	request.KnowledgeSnapshotSHA256 = ""
	request.PersonalMemory = PersonalMemorySnapshot{}
	request.ProjectMemory = ProjectMemorySnapshot{}
	knowledge := KnowledgeResolution{}
	if m.resolveKnowledge != nil && (m.platformCLIURL != "" || m.knowledgeBaseURL != "") {
		knowledge, err = m.resolveKnowledge(ctx, request, taskID)
		if err != nil {
			return "", fmt.Errorf("resolve task knowledge: %w", err)
		}
		expectedScopeID := request.ProjectID
		if strings.TrimSpace(expectedScopeID) == "" {
			expectedScopeID = request.WorkspaceID
		}
		if knowledge.ProjectID != expectedScopeID || knowledge.SnapshotID == "" || knowledge.SnapshotSHA256 == "" || knowledge.AccessToken == "" {
			return "", errors.New("resolved task knowledge is incomplete")
		}
		request.KnowledgeSnapshotID = knowledge.SnapshotID
		request.KnowledgeSnapshotSHA256 = knowledge.SnapshotSHA256
	}
	if knowledge.SnapshotID != "" && m.resolveKnowledgeQualityHooks != nil {
		hooks, hookErr := m.resolveKnowledgeQualityHooks(ctx, request.WorkspaceID)
		if hookErr != nil {
			return "", fmt.Errorf("resolve Knowledge Quality Hooks: %w", hookErr)
		}
		flow, flowErr := frozenExecutableFlow(request)
		if flowErr != nil {
			return "", flowErr
		}
		applyKnowledgeQualityHooks(&flow, hooks)
		request.ExecutableFlow = &flow
	}
	if m.resolvePersonalMemory != nil {
		request.PersonalMemory, err = m.resolvePersonalMemory(ctx, request, taskID)
		if err != nil {
			return "", fmt.Errorf("resolve Personal Memory: %w", err)
		}
		if request.PersonalMemory.SnapshotID == "" || request.PersonalMemory.SHA256 == "" {
			return "", errors.New("resolved Personal Memory snapshot is incomplete")
		}
	}
	if request.ProjectID != "" && m.resolveProjectMemory != nil {
		request.ProjectMemory, err = m.resolveProjectMemory(ctx, request, taskID)
		if err != nil {
			return "", fmt.Errorf("resolve Project Memory: %w", err)
		}
		if request.ProjectMemory.SnapshotID == "" || request.ProjectMemory.SHA256 == "" || request.ProjectMemory.UserID != request.CreatedByUserID || request.ProjectMemory.WorkspaceID != request.WorkspaceID || request.ProjectMemory.ProjectID != request.ProjectID {
			return "", errors.New("resolved Project Memory snapshot is incomplete or crosses Task scope")
		}
	}
	sandboxID := accepted.SandboxID
	runnerToken := m.runnerToken(sandboxID)
	// 预检后仓库分支、凭据与策略可能变化；只将本次实时解析结果冻结到 Task。
	environment, err := m.resolveRepositoryEnvironment(ctx, request, runtime)
	if err != nil {
		return "", err
	}
	repositoryURL, baseRevision := environment.repositoryURL, environment.revision
	resolvedGit, toolchainLock := environment.git, environment.toolchain
	request.Git = environment.selection()
	repositoryParsed, _ := url.Parse(repositoryURL)
	repositoryAuthority := canonicalAuthority(repositoryParsed)
	capabilities := CapabilityResolution{}
	if m.resolveCapabilities != nil {
		capabilities, err = m.resolveCapabilities(ctx, request, taskID)
		if err != nil {
			return "", fmt.Errorf("resolve task capabilities: %w", err)
		}
		if len(capabilities.Lock.Skills) > 0 && (capabilities.DownloadToken == "" || !sandbox.DigestPinnedImage(m.capabilityMaterializerImage)) {
			return "", errors.New("Skill capabilities require a task-scoped download token and digest-pinned materializer image")
		}
	}
	var artifactConfigurationPayload []byte
	request.ArtifactConfigurationSnapshots = nil
	if err := freezeTaskArtifactSelection(&request, capabilities.Lock); err != nil {
		return "", err
	}
	if request.ArtifactConfiguration != nil {
		if m.resolveArtifactConfiguration == nil {
			return "", errors.New("task artifact configuration resolution is unavailable")
		}
		payload, resolveErr := m.resolveArtifactConfiguration(ctx, request, "task:"+taskID, *request.ArtifactConfiguration)
		if resolveErr != nil {
			return "", fmt.Errorf("resolve task artifact configuration: %w", resolveErr)
		}
		if err := applyArtifactMCPConfiguration(payload, &capabilities); err != nil {
			return "", fmt.Errorf("apply task MCP artifact configuration: %w", err)
		}
		artifactConfigurationPayload, err = artifactruntime.Encode(payload)
		if err != nil {
			return "", fmt.Errorf("encode task artifact configuration: %w", err)
		}
		request.ArtifactConfigurationSnapshots = payload.Snapshots()
	}
	if err := m.resolveTaskConnectors(ctx, request, &capabilities, nil); err != nil {
		return "", err
	}
	if err := sandbox.ValidateCapabilityLock(capabilities.Lock); err != nil {
		return "", fmt.Errorf("validate task capability lock: %w", err)
	}
	materializerImage := capabilityMaterializerImageFor(capabilities.Lock, m.capabilityMaterializerImage)
	record := accepted
	record.Request = request
	record.Model = modelSelection(resolved)

	record.ModelBaseURL = resolved.BaseURL
	if err := m.checkFrozenPersonalProviderTask(ctx, record); err != nil {
		return "", err
	}
	record.GatewayAuthority = gatewayAuthority
	record.CapabilityLock = capabilities.Lock
	record.ToolchainLock = toolchainLock
	record.SandboxSelection = sandboxSelection

	provisioningRoute := &route{
		workspaceID:     request.WorkspaceID,
		sandbox:         sandbox.Handle{TaskID: sandboxID},
		repositoryHost:  repositoryAuthority,
		gatewayHost:     gatewayAuthority,
		dependencyHosts: dependencyAuthorities(toolchainLock),
		publicFallback:  toolchainLock.SourceProfile.PublicFallback,
	}
	m.mu.Lock()
	m.routes[taskID] = provisioningRoute
	m.mu.Unlock()
	routeCreated := true
	defer func() {
		if routeCreated {
			m.mu.Lock()
			delete(m.routes, taskID)
			m.mu.Unlock()
		}
	}()
	workloadKind, workloadID := observabilityWorkload(request)
	observabilityRunID := ""
	if m.observabilityRuns != nil {
		run, runErr := m.ensureObservabilityRun(ctx, record)
		if runErr != nil {
			return "", fmt.Errorf("resolve task observability run: %w", runErr)
		}
		observabilityRunID = run.RunID
	}
	bootstrap, err := m.runtimeBootstrap(request.WorkspaceID, taskID, sandboxID, 1, runnerToken, resolved, resolvedGit, knowledge, capabilities, toolchainLock, workloadKind, workloadID, observabilityRunID)
	if err != nil {
		return "", err
	}
	if err := m.attachPlatformCLIBootstrap(ctx, request, taskID, 1, knowledge, &bootstrap); err != nil {
		return "", err
	}
	bootstrap.environment = append(bootstrap.environment, m.taskCLIEnvironment(request)...)
	issuedLeases := make([]sandbox.SecretLeaseRef, 0, 5)
	revokeIssued := func() {
		for _, lease := range issuedLeases {
			_ = m.secretLeases.Revoke(context.WithoutCancel(ctx), lease.LeaseID)
		}
	}
	issueLease := func(audience string, material sandbox.SecretMaterial) (sandbox.SecretLeaseRef, error) {
		lease, issueErr := m.secretLeases.Issue(ctx, audience, m.secretLeaseTTL, true, material)
		if issueErr == nil {
			issuedLeases = append(issuedLeases, lease)
		}
		return lease, issueErr
	}
	runnerLease, err := issueLease("runner:"+sandboxID+":control", bootstrap.runner)
	if err != nil {
		return "", fmt.Errorf("issue runner secret lease: %w", err)
	}
	modelLease, err := issueLease("runner:"+sandboxID+":model", bootstrap.model)
	if err != nil {
		revokeIssued()
		return "", fmt.Errorf("issue model secret lease: %w", err)
	}
	secretLeases := []sandbox.SecretLeaseRef{runnerLease, modelLease}
	var gitLease *sandbox.SecretLeaseRef
	if len(bootstrap.git) > 0 {
		lease, issueErr := issueLease("git:"+sandboxID, bootstrap.git)
		if issueErr != nil {
			revokeIssued()
			return "", fmt.Errorf("issue Git secret lease: %w", issueErr)
		}
		gitLease = &lease
		secretLeases = append(secretLeases, lease)
	}
	if len(artifactConfigurationPayload) > 0 {
		artifactLease, issueErr := issueLease("runner:"+sandboxID+":artifact-config", sandbox.SecretMaterial{artifactruntime.SecretEnvironment: artifactConfigurationPayload})
		if issueErr != nil {
			revokeIssued()
			return "", fmt.Errorf("issue artifact configuration lease: %w", issueErr)
		}
		secretLeases = append(secretLeases, artifactLease)
	}
	if knowledge.SnapshotID != "" {
		knowledgeLease, issueErr := issueLease("runner:"+sandboxID+":knowledge", bootstrap.knowledge)
		if issueErr != nil {
			revokeIssued()
			return "", fmt.Errorf("issue Knowledge secret lease: %w", issueErr)
		}
		secretLeases = append(secretLeases, knowledgeLease)
	}
	if len(capabilities.Lock.Skills) > 0 {
		materializerLease, issueErr := issueLease("materializer:"+sandboxID, bootstrap.capabilities)
		if issueErr != nil {
			revokeIssued()
			return "", fmt.Errorf("issue capability materializer secret lease: %w", issueErr)
		}
		secretLeases = append(secretLeases, materializerLease)
	}
	for _, capabilityID := range sortedMCPSecretIDs(capabilities.MCPSecrets) {
		material := capabilities.MCPSecrets[capabilityID]
		if !capabilityLocked(capabilities.Lock, capabilityID) {
			revokeIssued()
			return "", fmt.Errorf("issue MCP secret lease: capability %q is not locked", capabilityID)
		}
		cloned := make(sandbox.SecretMaterial, len(material)+1)
		for name, value := range material {
			cloned[name] = append([]byte(nil), value...)
		}
		cloned["FUSION_MCP_EGRESS_TOKEN"] = []byte(m.mcpEgressToken(sandboxID, capabilityID))
		mcpLease, issueErr := issueLease("mcp:"+capabilityID, cloned)
		if issueErr != nil {
			revokeIssued()
			return "", fmt.Errorf("issue MCP %s secret lease: %w", capabilityID, issueErr)
		}
		secretLeases = append(secretLeases, mcpLease)
	}
	templateRef := m.templateRef
	if sandboxSelection != nil {
		templateRef = sandboxSelection.Template.ID + "@" + sandboxSelection.Template.Version
	}
	spec := sandbox.SandboxSpec{
		InstallationID: m.installationID, SandboxID: sandboxID, TaskID: taskID, WorkspaceID: request.WorkspaceID,
		RuntimeRevision: runtime.Revision, TemplateRef: templateRef,
		Resources: sandbox.ResourceRequirements{
			Requests: map[string]string{"cpu": strconv.Itoa(runtime.CPURequestMillis) + "m", "memory": strconv.Itoa(runtime.MemoryRequestMiB) + "Mi"},
			Limits:   map[string]string{"cpu": strconv.Itoa(runtime.CPULimitMillis) + "m", "memory": strconv.Itoa(runtime.MemoryLimitMiB) + "Mi"},
		},
		Bootstrap: sandbox.BootstrapPlan{
			Runtime:      sandbox.RuntimePlan{Image: runtime.RunnerImage, Env: bootstrap.environment},
			Repository:   sandbox.RepositoryPlan{URL: repositoryURL, BaseBranch: request.BaseBranch, BaseRevision: baseRevision, GitLease: gitLease},
			Capabilities: capabilities.Lock, CapabilityMaterializerImage: materializerImage, Toolchain: toolchainLock.ToRunnerLock(), SecretLeases: secretLeases,
			Network:     taskNetworkIntent(),
			Readiness:   sandbox.Readiness{HTTPPath: "/healthz", Port: 8081, Timeout: m.readyTimeout},
			AccessPorts: diagnosticAccessPorts(m.diagnostics != nil),
		},
		RequiredFeatures: []sandbox.Feature{sandbox.FeatureLifecycle, sandbox.FeatureBootstrap, sandbox.FeatureRunnerAccess, sandbox.FeatureSecretLease},
	}
	if err := spec.Validate(); err != nil {
		revokeIssued()
		return "", fmt.Errorf("freeze task SandboxSpec: %w", err)
	}
	record.CreationBootstrapExpiresAt = replacementBootstrapExpiry(secretLeases, capabilities.DownloadExpiresAt)
	record.FrozenLifecycleSpec = &spec
	var sandboxHandle sandbox.Handle
	if sandboxSelection != nil {
		frozen := sandboxmodel.Spec{Selection: *sandboxSelection, PolicyRevision: sandboxSelection.PolicyRevision, Lifecycle: spec}
		if _, digestErr := frozen.Digest(); digestErr != nil {
			revokeIssued()
			return "", fmt.Errorf("freeze task SandboxSpec: %w", digestErr)
		}
		record.FrozenSandboxSpec = &frozen
	}
	if err := m.checkpointCreation(ctx, lease, &record, CreationProvisioning); err != nil {
		revokeIssued()
		return "", err
	}
	if record.FrozenSandboxSpec != nil {
		sandboxHandle, err = m.portableProvider.Create(ctx, *record.FrozenSandboxSpec)
	} else {
		sandboxHandle, err = m.provider.Create(ctx, spec)
	}
	if err != nil {
		// The remote result can be indeterminate (for example a lost gRPC
		// response after durable Create). Keep the short leases valid until TTL
		// so an accepted asynchronous bootstrap is not cut off.
		return "", fmt.Errorf("create task sandbox: %w", err)
	}
	instanceID := ""
	if sandboxSelection != nil {
		instanceID = sandboxSelection.InstanceID
	}
	sandboxHandle = assignFrozenHandle(sandboxHandle, sandboxID, instanceID)
	// Persist the handle before the ledger write. A ledger failure must not
	// delete the Sandbox or allocate a second SandboxID on retry.
	record.Sandbox = sandboxHandle
	if err := m.checkpointCreation(ctx, lease, &record, CreationProvisioning); err != nil {
		return "", err
	}
	if err := m.reserveFrozenSandbox(ctx, sandboxHandle, sandboxID, spec.Resources); err != nil {
		return "", fmt.Errorf("record sandbox resource reservation: %w", err)
	}
	// Do not compensate an indeterminate remote result by deleting the
	// Sandbox. The durable worker retries the exact frozen spec and the
	// Provider reconciles the stable SandboxID/spec digest.
	if err := m.checkpointCreation(ctx, lease, &record, CreationWaitingRunner); err != nil {
		return "", err
	}
	access, err := m.waitReady(ctx, sandboxHandle, runnerToken)
	if err != nil {
		return "", err
	}
	sandboxHandle.RunnerAccess = access
	record.Sandbox = sandboxHandle
	record.CreationStartRejected = false
	if err := m.checkpointCreation(ctx, lease, &record, CreationStartingExecution); err != nil {
		return "", err
	}
	runner, err := m.dialRunnerAccess(access, runnerToken)
	if err != nil {
		return "", fmt.Errorf("connect sandbox runner: %w", err)
	}
	published := false
	defer func() {
		if !published {
			closeRunner(runner)
		}
	}()
	if sealer, ok := m.provider.(sandbox.SecretSealer); ok {
		if err := sealer.SealSecrets(ctx, sandboxHandle); err != nil {
			return "", fmt.Errorf("seal task sandbox credentials: %w", err)
		}
	}
	if err := m.provider.Bind(ctx, sandboxHandle, taskID, request.WorkspaceID); err != nil {
		return "", fmt.Errorf("bind task sandbox route: %w", err)
	}
	createdTaskID, _, err := m.startRunner(ctx, runner, record, m.publishConfig(resolvedGit), resolved.Secret)
	if err != nil {
		if errors.Is(err, runnerport.ErrExecutionManifestInvalid) {
			record.CreationStartRejected = true
			if checkpointErr := m.checkpointCreation(ctx, lease, &record, CreationStartingExecution); checkpointErr != nil {
				return "", checkpointErr
			}
		}
		return "", fmt.Errorf("start task in sandbox: %w", err)
	}
	if createdTaskID != taskID {
		return "", errors.New("sandbox runner returned a different assigned task ID")
	}
	execution, err := runner.GetExecution(ctx, runnerport.ExecutionScope{WorkspaceID: request.WorkspaceID, TaskID: taskID})
	if err != nil {
		return "", fmt.Errorf("read initial task snapshot: %w", err)
	}
	snapshot := hydrateRunnerSnapshot(initialSnapshot(record), executionSnapshot(execution))
	sandboxHandle.PublicTaskID = taskID
	sandboxHandle.WorkspaceID = request.WorkspaceID
	provisioningRoute.mu.Lock()
	provisioningRoute.sandbox = sandboxHandle
	provisioningRoute.runner = runner
	provisioningRoute.last = snapshot
	provisioningRoute.mu.Unlock()
	published = true
	revokeIssued()
	routeCreated = false
	return taskID, nil
}

// Delete removes both the provider resource and the control-plane route record.
// The route is marked deleting first so concurrent reads fail closed instead of
// calling a Runner whose Sandbox is being torn down.
func (m *Manager) Delete(ctx context.Context, workspaceID, taskID string) error {
	record, err := m.repository.Get(ctx, taskID)
	if errors.Is(err, errRecordNotFound) || err == nil && record.WorkspaceID != workspaceID {
		return ErrTaskNotFound
	}
	if err != nil {
		return err
	}
	if err = authorizeTaskDelete(ctx, workspaceID, record); err != nil {
		return err
	}
	if isPersonalTask(record) {
		if !personalTaskOwner(ctx, record) {
			return ErrTaskNotFound
		}
		return executioncore.ErrTargetUnavailable
	}
	if retiredLocalRecord(record) {
		return executioncore.ErrTargetUnavailable
	}
	// Fence non-completed creation through the durable job before cleanup or deletion.
	if record.Creation.Status != CreationSucceeded {
		creationJobs := m.creationRepository
		if creationJobs == nil {
			creationJobs, _ = m.repository.(creationRepository)
		}
		if creationJobs == nil {
			if record.Creation.Status == CreationRunning {
				return errors.New("task creation is still running")
			}
		} else {
			canceled, cancelErr := creationJobs.CancelCreation(ctx, creationCancelRequest{WorkspaceID: workspaceID, TaskID: taskID})
			switch {
			case cancelErr == nil:
				record = canceled.Record
				m.cacheCreationRecord(record)
			case errors.Is(cancelErr, errCreationRunning):
				return errors.New("task creation is still running")
			case errors.Is(cancelErr, errCreationJobUnavailable):
				// Records predating durable creation jobs have no worker that can
				// race this deletion and are safe to remove.
				if record.Creation.Status == CreationRunning {
					return errors.New("task creation is still running")
				}
			default:
				return cancelErr
			}
		}
	}
	if m.observabilityRuns != nil {
		if _, err := m.ensureObservabilityRun(ctx, record); err != nil {
			return fmt.Errorf("preserve task observability run: %w", err)
		}
	}

	m.mu.RLock()
	value := m.routes[taskID]
	m.mu.RUnlock()
	var runner runnerport.Client
	handle := record.Sandbox
	if value != nil {
		value.lifecycleMu.Lock()
		defer value.lifecycleMu.Unlock()
		value.mu.Lock()
		if value.deleting {
			value.mu.Unlock()
			return ErrTaskNotFound
		}
		value.deleting = true
		handle = value.sandbox
		runner = value.runner
		value.mu.Unlock()
	}

	handles := taskDeletionHandles(record, handle)
	for _, deletionHandle := range handles {
		if err := m.deleteSandbox(ctx, deletionHandle, sandboxDeletionTaskDeleted); err != nil {
			resetRouteDeleting(value)
			return fmt.Errorf("delete task sandbox: %w", err)
		}
	}

	if err := m.removeRecord(ctx, record); err != nil {
		resetRouteDeleting(value)
		return err
	}
	if err := m.finalizeTaskDeletion(ctx, workspaceID, taskID); err != nil {
		return err
	}
	m.mu.Lock()
	delete(m.routes, taskID)
	for index, orderedTaskID := range m.taskOrder {
		if orderedTaskID == taskID {
			m.taskOrder = append(m.taskOrder[:index], m.taskOrder[index+1:]...)
			break
		}
	}
	m.mu.Unlock()
	closeRunner(runner)
	return nil
}

func taskDeletionHandles(record persistedRecord, active sandbox.Handle) []sandbox.Handle {
	candidates := make([]sandbox.Handle, 0, 2+len(record.CreationRuntimeHistory))
	for _, previous := range record.CreationRuntimeHistory {
		if previous.Sandbox.ID != "" {
			candidates = append(candidates, previous.Sandbox)
		}
	}
	if !record.SandboxDeleted {
		if active.TaskID != "" || active.ID != "" {
			candidates = append(candidates, active)
		} else if record.Sandbox.TaskID != "" || record.Sandbox.ID != "" {
			candidates = append(candidates, record.Sandbox)
		}
	}
	if record.Restore != nil && !record.Restore.SandboxDeleted && (record.Restore.NewSandbox.TaskID != "" || record.Restore.NewSandbox.ID != "") {
		candidates = append(candidates, record.Restore.NewSandbox)
	}
	seen := make(map[string]struct{}, len(candidates))
	result := make([]sandbox.Handle, 0, len(candidates))
	for _, candidate := range candidates {
		key := candidate.ID + "\x00" + candidate.TaskID
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, candidate)
	}
	return result
}

func (m *Manager) Snapshot(ctx context.Context, workspaceID, taskID string) (TaskSnapshot, error) {
	if principal, ok := iam.PrincipalFromContext(ctx); ok && !principal.IsService() && !principal.CanAccessWorkspace(workspaceID) {
		return TaskSnapshot{}, ErrTaskNotFound
	}
	record, err := m.repository.Get(ctx, taskID)
	if errors.Is(err, errRecordNotFound) || err == nil && record.WorkspaceID != workspaceID {
		return TaskSnapshot{}, ErrTaskNotFound
	}
	if err != nil {
		return TaskSnapshot{}, err
	}
	if isPersonalTask(record) {
		if !personalTaskOwner(ctx, record) {
			return TaskSnapshot{}, ErrTaskNotFound
		}
		m.cacheCreationRecord(record)
		return m.readPersonalSnapshot(record), nil
	}
	if record.Creation.Status != CreationSucceeded {
		m.cacheCreationRecord(record)
		return initialSnapshot(record), nil
	}
	if retiredLocalRecord(record) {
		return TaskSnapshot{}, executioncore.ErrTargetUnavailable
	}
	if cachedSnapshotCurrent(record, record.FinalSnapshot) && terminalListStatus(record.FinalSnapshot.Status) {
		return m.withLearningReceipt(ctx, record, cachedTaskSnapshot(record))
	}
	if m.usesDurableTaskObservation(record) {
		m.mu.RLock()
		value := m.routes[taskID]
		m.mu.RUnlock()
		if observationRouteDeleting(value) {
			return TaskSnapshot{}, ErrTaskNotFound
		}
		return m.withLearningReceipt(ctx, record, listedSnapshot(record))
	}
	m.cacheCreationRecord(record)
	route, err := m.route(workspaceID, taskID)
	if err != nil {
		return TaskSnapshot{}, err
	}
	snapshot, err := m.snapshot(ctx, route, workspaceID, taskID)
	if err != nil {
		return TaskSnapshot{}, err
	}
	return m.withLearningReceipt(ctx, record, snapshot)
}

func (m *Manager) withLearningReceipt(ctx context.Context, record persistedRecord, snapshot TaskSnapshot) (TaskSnapshot, error) {
	var err error
	taskID := record.TaskID
	snapshot.MemoryContribution = nil
	// A Task is visible to workspace members, but its learning receipt belongs to
	// the author. Background callers have no principal and receive no receipt.
	if principal, authenticated := iam.PrincipalFromContext(ctx); authenticated && principal.SubjectID != "" && principal.SubjectID == record.Request.CreatedByUserID {
		if reader, ok := m.repository.(taskMemoryContributionStatusReader); ok && snapshot.ExecutionGeneration > 0 {
			snapshot.MemoryContribution, err = reader.GetTaskMemoryContributionStatus(ctx, taskID, snapshot.ExecutionGeneration)
			if err != nil {
				return TaskSnapshot{}, err
			}
		}
	}
	return snapshot, nil
}

func (m *Manager) reconcileTerminalObservabilityRuns(ctx context.Context, workspaceID string) error {
	type candidate struct {
		record persistedRecord
		route  *route
	}
	m.mu.RLock()
	candidates := make([]candidate, 0, len(m.records))
	for taskID, record := range m.records {
		if record.WorkspaceID == workspaceID && !isPersonalTask(record) {
			candidates = append(candidates, candidate{record: record, route: m.routes[taskID]})
		}
	}
	m.mu.RUnlock()
	for _, candidate := range candidates {
		if m.usesDurableTaskObservation(candidate.record) {
			continue
		}
		status := initialSnapshot(candidate.record).Status
		endedAt := time.Now().UTC()
		if m.now != nil {
			endedAt = m.now().UTC()
		}
		if candidate.record.Creation.CompletedAt != nil {
			endedAt = candidate.record.Creation.CompletedAt.UTC()
		}
		if candidate.route != nil {
			candidate.route.mu.RLock()
			last := candidate.route.last
			candidate.route.mu.RUnlock()
			if candidate.record.Request.RuntimeClass == "serverless" && last.Status != TaskCompleted && last.Status != TaskFailed && last.Status != TaskCanceled {
				if snapshot, err := m.snapshot(ctx, candidate.route, candidate.record.WorkspaceID, candidate.record.TaskID); err == nil {
					last = snapshot
				}
			}
			if last.Status == TaskCompleted || last.Status == TaskFailed || last.Status == TaskCanceled {
				status = last.Status
				if candidate.record.TerminalAt != nil {
					endedAt = candidate.record.TerminalAt.UTC()
				}
			}
		}
		if status != TaskCompleted && status != TaskFailed && status != TaskCanceled {
			continue
		}
		if err := m.markObservabilityRunTerminal(ctx, candidate.record, status, endedAt); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) GetObservabilityRun(ctx context.Context, workspaceID, runID string) (ObservabilityRunDetail, error) {
	if m.observabilityRuns == nil {
		return ObservabilityRunDetail{}, ErrTaskNotFound
	}
	run, err := m.observabilityRuns.Get(ctx, workspaceID, runID)
	if errors.Is(err, observabilityrun.ErrRunNotFound) {
		return ObservabilityRunDetail{}, ErrTaskNotFound
	}
	if err != nil {
		return ObservabilityRunDetail{}, err
	}
	detail := ObservabilityRunDetail{Run: run}
	if run.Availability == observabilityrun.AvailabilityExpired || run.Availability == observabilityrun.AvailabilityPurged {
		return detail, nil
	}
	if m.observabilityBackend == nil {
		detail.Error = "telemetry backend unavailable"
		return detail, nil
	}
	report, queryErr := m.observabilityBackend.QueryTask(ctx, observability.TaskQuery{WorkspaceID: workspaceID, TaskID: run.TaskID})
	if errors.Is(queryErr, observability.ErrTelemetryNotFound) {
		detail.Report = reportFromObservabilityRunIndex(run)
		return detail, nil
	}
	if queryErr != nil {
		detail.Error = queryErr.Error()
		return detail, nil
	}
	report = reportWithRunLifecycle(run, report)
	detail.Report = report
	updated, updateErr := m.observabilityRuns.UpdateTrace(ctx, workspaceID, runID, traceMetadata(report))
	if updateErr == nil {
		detail.Run = updated
	}
	return detail, nil
}

// QueueMessage 在当前身份与模型权限复验后发送普通会话消息；不创建恢复命令或新的 DAG Attempt。
func (m *Manager) QueueMessage(ctx context.Context, workspaceID, taskID, workNodeID, message string) error {
	route, err := m.route(workspaceID, taskID)
	if err != nil {
		return err
	}
	route.mu.RLock()
	runner, unavailable := route.runner, route.archived || route.lost || route.deleting
	route.mu.RUnlock()
	if unavailable || runner == nil {
		return taskcontract.ErrSessionContinuationUnavailable
	}
	m.mu.RLock()
	record, exists := m.records[taskID]
	m.mu.RUnlock()
	if !exists || record.WorkspaceID != workspaceID || record.SandboxDeleted || record.Lost {
		return ErrTaskNotFound
	}
	principal, authenticated := iam.PrincipalFromContext(ctx)
	if !authenticated || principal.SubjectID == "" || principal.SubjectID != record.Request.CreatedByUserID {
		return taskpolicy.ErrForbidden
	}
	authorized, err := m.authorizeCreationIntent(ctx, record.Request)
	if err != nil {
		return err
	}
	if err = m.checkFrozenPersonalProviderTask(authorized, record); err != nil {
		return err
	}
	_, err = runner.ApplyCommand(authorized, runnerport.ApplyCommandRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: workspaceID, TaskID: taskID}, RequestedByUserID: principal.SubjectID, IdempotencyKey: operationKey("message", taskID), Command: runnerport.SendMessageCommand{WorkNodeID: workNodeID, Message: message}})
	return mapRunnerPortError(err)
}

func (m *Manager) Subscribe(ctx context.Context, workspaceID, taskID string, afterSeq uint64) (TaskSubscription, error) {
	if record, err := m.repository.Get(ctx, taskID); err == nil && isPersonalTask(record) {
		return m.subscribePersonal(ctx, record, workspaceID, afterSeq)
	}
	value, err := m.route(workspaceID, taskID)
	if err != nil {
		return TaskSubscription{}, err
	}
	value.mu.RLock()
	if value.archived || value.lost {
		snapshot := value.last.Clone()
		value.mu.RUnlock()
		return m.subscribeOffline(ctx, workspaceID, taskID, snapshot, afterSeq)
	}
	value.mu.RUnlock()
	subscription, err := value.runner.WatchExecution(ctx, runnerport.WatchExecutionRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: workspaceID, TaskID: taskID}, AfterSequence: afterSeq})
	if err != nil {
		if snapshot, snapshotErr := m.snapshot(ctx, value, workspaceID, taskID); snapshotErr == nil && snapshot.Status == TaskFailed {
			event := TaskEvent{Seq: afterSeq + 1, TaskID: taskID, Type: "task.failed", Snapshot: &snapshot, At: time.Now().UTC()}
			return TaskSubscription{ID: "lost:" + taskID, Backlog: []TaskEvent{event}, Events: closedEvents()}, nil
		}
		return TaskSubscription{}, mapRunnerPortError(err)
	}
	lastSequence := afterSeq
	if subscription.CurrentSequence > lastSequence {
		lastSequence = subscription.CurrentSequence
	}
	upstreamEvents := subscription.Events
	events := make(chan TaskEvent, 256)
	go safego.Run("orchestration.forwardSubscriptionEvents", func() {
		defer close(events)
		for incoming := range upstreamEvents {
			event := m.hydrateRunnerEvent(taskID, taskEvent(incoming))
			if event.Seq > lastSequence {
				lastSequence = event.Seq
			}
			select {
			case events <- event:
			case <-ctx.Done():
				return
			}
		}
		probeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		if snapshot, snapshotErr := m.snapshot(probeCtx, value, workspaceID, taskID); snapshotErr == nil && snapshot.Status == TaskFailed {
			event := TaskEvent{Seq: lastSequence + 1, TaskID: taskID, Type: "task.failed", Snapshot: &snapshot, At: time.Now().UTC()}
			select {
			case events <- event:
			case <-ctx.Done():
			}
		}
	})
	return TaskSubscription{ID: subscription.ID, Events: events}, nil
}

// ServeGitProxy is the internal task-scoped egress gateway. Separate
// credentials restrict init clone traffic to the repository authority and
// runner traffic to the frozen LLM gateway plus the deployment-owned
// open-source dependency allow-list. HTTPS uses end-to-end CONNECT tunnels;
// explicitly approved HTTP gateways use standard forward-proxy requests.
func (m *Manager) ServeGitProxy(writer http.ResponseWriter, request *http.Request) {
	taskID, token, ok := proxyCredentials(request.Header.Get("Proxy-Authorization"))
	if !ok {
		writer.Header().Set("Proxy-Authenticate", `Basic realm="fusion-git"`)
		http.Error(writer, "proxy authentication required", http.StatusProxyAuthRequired)
		return
	}
	if lease := m.conversationCloneLease(taskID, token); lease != nil {
		m.serveConversationCloneEgress(writer, request, lease)
		return
	}
	value, err := m.route("", taskID)
	if err != nil {
		http.Error(writer, "unauthorized", http.StatusUnauthorized)
		return
	}
	value.mu.RLock()
	sandboxID := value.sandbox.TaskID
	repositoryAuthority := value.repositoryHost
	gatewayAuthority := value.gatewayHost
	dependencyHosts := value.dependencyHosts
	publicFallback := value.publicFallback
	value.mu.RUnlock()
	m.mu.RLock()
	record, recordExists := m.records[taskID]
	m.mu.RUnlock()
	if dependencyHosts == nil {
		if recordExists {
			dependencyHosts = dependencyAuthorities(record.ToolchainLock)
			publicFallback = record.ToolchainLock.SchemaVersion == "" || record.ToolchainLock.SourceProfile.PublicFallback
		}
	}
	requestAuthority := request.Host
	forwardHTTP := request.Method != http.MethodConnect
	if forwardHTTP {
		if request.URL == nil || !request.URL.IsAbs() || !strings.EqualFold(request.URL.Scheme, "http") || request.URL.User != nil {
			http.Error(writer, "CONNECT required", http.StatusMethodNotAllowed)
			return
		}
		requestAuthority = canonicalAuthority(request.URL)
		if !strings.EqualFold(requestAuthority, canonicalAuthority(&url.URL{Scheme: request.URL.Scheme, Host: request.Host})) {
			http.Error(writer, "egress authority is not allowed", http.StatusForbidden)
			return
		}
	}
	allowedAuthority := ""
	allowGitHubAPI := false
	if hmac.Equal([]byte(token), []byte(m.gitProxyToken(sandboxID))) {
		if forwardHTTP {
			http.Error(writer, "egress authority is not allowed", http.StatusForbidden)
			return
		}
		allowedAuthority = repositoryAuthority
		allowGitHubAPI = strings.EqualFold(repositoryAuthority, "github.com:443") && strings.EqualFold(requestAuthority, "api.github.com:443")
	} else if hmac.Equal([]byte(token), []byte(m.llmEgressToken(sandboxID))) {
		allowedAuthority = gatewayAuthority
		if !forwardHTTP {
			if _, allowed := dependencyHosts[strings.ToLower(requestAuthority)]; allowed {
				allowedAuthority = requestAuthority
			} else if publicFallback && publicOpenSourceAuthority(requestAuthority) {
				allowedAuthority = requestAuthority
			}
		}
	} else if remote, allowed := m.remoteMCPForToken(record, sandboxID, token); allowed {
		parsed, parseErr := url.Parse(remote.URL)
		if parseErr != nil || parsed.Scheme != "https" || forwardHTTP {
			http.Error(writer, "egress authority is not allowed", http.StatusForbidden)
			return
		}
		allowedAuthority = canonicalAuthority(parsed)
	} else {
		http.Error(writer, "unauthorized", http.StatusUnauthorized)
		return
	}
	if !strings.EqualFold(requestAuthority, allowedAuthority) && !allowGitHubAPI {
		http.Error(writer, "egress authority is not allowed", http.StatusForbidden)
		return
	}
	if forwardHTTP {
		m.forwardHTTPProxy(writer, request)
		return
	}
	upstreamAuthority := allowedAuthority
	if allowGitHubAPI {
		upstreamAuthority = "api.github.com:443"
	}
	upstream, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(request.Context(), "tcp", upstreamAuthority)
	if err != nil {
		http.Error(writer, "egress authority unavailable", http.StatusBadGateway)
		return
	}
	hijacker, ok := writer.(http.Hijacker)
	if !ok {
		_ = upstream.Close()
		http.Error(writer, "connection upgrade unavailable", http.StatusInternalServerError)
		return
	}
	client, buffer, err := hijacker.Hijack()
	if err != nil {
		_ = upstream.Close()
		return
	}
	defer client.Close()
	defer upstream.Close()
	_, _ = buffer.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
	if err := buffer.Flush(); err != nil {
		return
	}
	done := make(chan struct{}, 2)
	go safego.Run("orchestration.tunnelToUpstream", func() { _, _ = io.Copy(upstream, client); done <- struct{}{} })
	go safego.Run("orchestration.tunnelToClient", func() { _, _ = io.Copy(client, upstream); done <- struct{}{} })
	<-done
}

func (m *Manager) forwardHTTPProxy(writer http.ResponseWriter, request *http.Request) {
	outbound := request.Clone(request.Context())
	outbound.RequestURI = ""
	outbound.Header = request.Header.Clone()
	outbound.Header.Del("Proxy-Authorization")
	outbound.Header.Del("Proxy-Connection")
	transport := &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 10 * time.Second}).DialContext}
	response, err := transport.RoundTrip(outbound)
	if err != nil {
		http.Error(writer, "egress authority unavailable", http.StatusBadGateway)
		return
	}
	defer response.Body.Close()
	for name, values := range response.Header {
		for _, value := range values {
			writer.Header().Add(name, value)
		}
	}
	writer.WriteHeader(response.StatusCode)
	_, _ = io.Copy(writer, response.Body)
}

func (m *Manager) snapshot(ctx context.Context, value *route, workspaceID, taskID string) (TaskSnapshot, error) {
	m.mu.RLock()
	source, recorded := m.records[taskID]
	m.mu.RUnlock()
	if recorded && retiredLocalRecord(source) {
		return TaskSnapshot{}, executioncore.ErrTargetUnavailable
	}
	value.mu.RLock()
	if value.deleting {
		value.mu.RUnlock()
		return TaskSnapshot{}, ErrTaskNotFound
	}
	if value.archived {
		snapshot := value.last
		value.mu.RUnlock()
		return snapshot, nil
	}
	if value.lost {
		snapshot := value.last
		value.mu.RUnlock()
		return snapshot, nil
	}
	runner := value.runner
	handle := value.sandbox
	if runner == nil {
		snapshot := value.last
		value.mu.RUnlock()
		if snapshot.TaskID != "" && (snapshot.Status == TaskCompleted || snapshot.Status == TaskFailed || snapshot.Status == TaskCanceled) {
			// Terminal cleanup retires the Runner after freezing the immutable
			// snapshot. Serve that view, while creation routes without a published
			// Runner continue to report their transient not-ready state.
			return snapshot, nil
		}
		return TaskSnapshot{}, errRunnerNotPublished
	}
	value.mu.RUnlock()

	execution, runnerErr := runner.GetExecution(ctx, runnerport.ExecutionScope{WorkspaceID: workspaceID, TaskID: taskID})
	if runnerErr == nil {

		snapshot := executionSnapshot(execution)
		m.mu.RLock()
		record, exists := m.records[taskID]
		m.mu.RUnlock()
		if exists {
			if !matchesTaskObservation(record, snapshot) {
				return TaskSnapshot{}, errTaskObservationMismatch
			}
			snapshot = hydrateRunnerSnapshot(initialSnapshot(record), snapshot)
		}
		value.mu.Lock()
		value.last = snapshot
		value.mu.Unlock()
		if err := m.persistListSnapshot(ctx, snapshot); err != nil {
			return TaskSnapshot{}, err
		}
		if m.observabilityRuns != nil && m.observabilityRuns.Facts != nil {
			if err := m.observabilityRuns.ObserveExecution(ctx, workspaceID, taskID, string(snapshot.Status), execution.ExecutionGeneration); err != nil {
				return TaskSnapshot{}, err
			}
			if !m.syncObservationFacts(ctx, workspaceID, taskID, execution.ObservationFacts) {
				return snapshot, nil
			}
		}
		m.observeTerminal(ctx, taskID, handle, runner, snapshot)
		return snapshot, nil
	}
	m.mu.RLock()
	record := m.records[taskID]
	m.mu.RUnlock()
	if retiredLocalRecord(record) {
		return TaskSnapshot{}, mapRunnerPortError(runnerErr)
	}
	status, providerErr := m.provider.Get(ctx, handle)
	if errors.Is(providerErr, sandbox.ErrNotFound) || providerErr == nil && status.Phase.Terminal() {
		snapshot, recovered := m.recoverInProcessSnapshot(ctx, record)
		if !recovered && m.isInProcessRunnerRecord(record) {
			return TaskSnapshot{}, mapRunnerPortError(runnerErr)
		}
		if recovered && !terminalListStatus(snapshot.Status) {
			return snapshot, nil
		}
		value.mu.Lock()
		if recovered && (snapshot.Status == TaskCompleted || snapshot.Status == TaskCanceled) {
			value.archived = true
		} else {
			value.lost = true
		}
		if !recovered {
			snapshot = failedSandboxSnapshot(value.last, workspaceID, taskID)
		}
		value.last = snapshot
		value.mu.Unlock()
		if !recovered || snapshot.Status == TaskFailed {
			m.markRecordLost(taskID)
		}
		return snapshot, nil
	}
	return TaskSnapshot{}, mapRunnerPortError(runnerErr)
}

func (m *Manager) waitReady(ctx context.Context, handle sandbox.Handle, runnerToken string) (sandbox.RunnerAccess, error) {
	readyCtx, cancel := context.WithTimeout(ctx, m.bootstrapWaitTimeout())
	defer cancel()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		status, err := m.provider.Get(readyCtx, handle)
		if err == nil && status.Phase.Terminal() {
			return sandbox.RunnerAccess{}, fmt.Errorf("wait for sandbox runner: sandbox reached terminal phase %s", status.Phase)
		}
		if err == nil && status.Ready {
			access, accessErr := m.resolveRunnerAccess(readyCtx, handle, status.RunnerAccess, status.Endpoint)
			if accessErr == nil {
				runner, dialErr := m.dialRunnerAccess(access, runnerToken)
				if dialErr == nil && runner.Health(readyCtx) == nil {
					return access, nil
				}
			}
		}
		select {
		case <-readyCtx.Done():
			return sandbox.RunnerAccess{}, fmt.Errorf("wait for sandbox runner: %w", readyCtx.Err())
		case <-ticker.C:
		}
	}
}

func (m *Manager) runtimeBootstrap(workspaceID, taskID, sandboxID string, runtimeGeneration int, runnerToken string, model llmgateway.ResolvedModel, git gitconnector.ResolvedCredential, knowledge KnowledgeResolution, capabilities CapabilityResolution, toolchainLock toolchain.Lock, workloadKind, workloadID, observabilityRunID string) (runtimeBootstrapMaterial, error) {
	model = m.proxyTaskModel(workspaceID, taskID, sandboxID, runtimeGeneration, model)
	pricingJSON, _ := json.Marshal(model.Pricing)
	environment := []sandbox.EnvVar{
		{Name: clonebudget.TimeoutEnvironment, Value: m.repositoryCloneBudget().Total.String()},
		{Name: "FUSION_WORKSPACE_ID", Value: workspaceID},
		{Name: "FUSION_TASK_ID", Value: taskID},
		{Name: "FUSION_TASK_RUNTIME_GENERATION", Value: strconv.Itoa(runtimeGeneration)},
		{Name: "FUSION_TASK_GATEWAY_ID", Value: model.GatewayID},
		{Name: "FUSION_TASK_GATEWAY_REVISION", Value: strconv.FormatUint(model.GatewayRevision, 10)},
		{Name: "FUSION_TASK_CREDENTIAL_REVISION", Value: strconv.FormatUint(model.CredentialRevision, 10)},
		{Name: "FUSION_TASK_MODEL_PROFILE", Value: model.Model},
		{Name: "FUSION_TASK_PROVIDER_ID", Value: model.ProviderID},
		{Name: "FUSION_TASK_MODEL_ID", Value: model.ModelID},
		{Name: "FUSION_TASK_MODEL_PROTOCOL", Value: string(model.Protocol)},
		{Name: "FUSION_TASK_MODEL_CONTEXT_WINDOW", Value: strconv.Itoa(model.ContextWindowTokens)},
		{Name: "FUSION_TASK_MODEL_MAX_OUTPUT", Value: strconv.Itoa(model.MaxOutputTokens)},
		{Name: "FUSION_TASK_MODEL_PRICING_JSON", Value: string(pricingJSON)},
		{Name: "FUSION_TASK_BASE_URL", Value: model.BaseURL},
		{Name: "FUSION_WORKLOAD_KIND", Value: workloadKind},
		{Name: "FUSION_WORKLOAD_ID", Value: workloadID},
		{Name: "FUSION_OBSERVABILITY_RUN_ID", Value: observabilityRunID},
	}
	if len(model.InputModalities) > 0 {
		environment = append(environment, sandbox.EnvVar{Name: "FUSION_TASK_MODEL_INPUT_MODALITIES", Value: strings.Join(model.InputModalities, ",")})
	}
	if toolchainLock.SchemaVersion != "" {
		if content, marshalErr := jsonMarshalToolchain(toolchainLock); marshalErr == nil {
			environment = append(environment, sandbox.EnvVar{Name: "FUSION_TOOLCHAIN_LOCK_JSON", Value: content})
		}
		for name, value := range toolchainLock.ActivationEnvironment() {
			environment = append(environment, sandbox.EnvVar{Name: name, Value: value})
		}
		environment = append(environment, dependencySourceEnvironment(toolchainLock)...)
	}
	endpoint := m.platformCLIURL
	if endpoint == "" {
		endpoint = m.knowledgeBaseURL
	}
	if endpoint != "" {
		environment = append(environment, sandbox.EnvVar{Name: "SKYMYTHOS_CLI_ENDPOINT", Value: endpoint})
	}
	if knowledge.SnapshotID != "" {
		environment = append(environment,
			sandbox.EnvVar{Name: "SKYMYTHOS_KNOWLEDGE_PROJECT_ID", Value: knowledge.ProjectID},
			sandbox.EnvVar{Name: "SKYMYTHOS_KNOWLEDGE_SNAPSHOT_ID", Value: knowledge.SnapshotID},
		)
	}
	if m.otlpExporterEndpoint != "" {
		environment = append(environment,
			sandbox.EnvVar{Name: "OTEL_EXPORTER_OTLP_ENDPOINT", Value: m.otlpExporterEndpoint},
			sandbox.EnvVar{Name: "OTEL_SERVICE_NAME", Value: "fusion-runner-controller"},
			sandbox.EnvVar{Name: "OTEL_TRACES_EXPORTER", Value: "otlp"},
			sandbox.EnvVar{Name: "OTEL_METRICS_EXPORTER", Value: "otlp"},
			sandbox.EnvVar{Name: "OTEL_LOGS_EXPORTER", Value: "otlp"},
		)
		if m.captureObservationContent {
			environment = append(environment, sandbox.EnvVar{Name: "FUSION_OBSERVABILITY_CAPTURE_CONTENT", Value: "true"})
		}
		if m.otlpExporterProtocol != "" {
			environment = append(environment, sandbox.EnvVar{Name: "OTEL_EXPORTER_OTLP_PROTOCOL", Value: m.otlpExporterProtocol})
		}
		if m.otelMetricExportInterval != "" {
			environment = append(environment, sandbox.EnvVar{Name: "OTEL_METRIC_EXPORT_INTERVAL", Value: m.otelMetricExportInterval})
		}
	}
	gitMaterial := sandbox.SecretMaterial{}
	if !git.Anonymous {
		gitMaterial["FUSION_GIT_TOKEN"] = []byte(git.Secret)
	}
	material := runtimeBootstrapMaterial{
		environment: environment,
		runner: sandbox.SecretMaterial{
			"FUSION_RUNNER_TOKEN":          []byte(runnerToken),
			"FUSION_SANDBOX_GATEWAY_TOKEN": []byte(m.sandboxGatewayToken(sandboxID)),
		},
		model: sandbox.SecretMaterial{
			sandbox.RunnerModelAPIKeyEnv: []byte(model.Secret),
		},
		git:          gitMaterial,
		knowledge:    sandbox.SecretMaterial{"SKYMYTHOS_CLI_TOKEN": []byte(knowledge.AccessToken)},
		capabilities: sandbox.SecretMaterial{"FUSION_CAPABILITY_DOWNLOAD_TOKEN": []byte(capabilities.DownloadToken)},
	}
	if m.diagnostics != nil {
		generation, valid := positiveDiagnosticGeneration(runtimeGeneration)
		if !valid {
			return runtimeBootstrapMaterial{}, errors.New("diagnostic runtime generation must be positive")
		}
		env, secrets, err := m.diagnostics.Bootstrap(sandboxidentity.Identity{Kind: "task", ID: taskID, Generation: generation})
		if err != nil {
			return runtimeBootstrapMaterial{}, err
		}
		material.environment = append(material.environment, env...)
		maps.Copy(material.runner, secrets)
	}
	return material, nil
}

func initialSnapshot(record persistedRecord) TaskSnapshot {
	status := TaskCreating
	runtimeAvailable := false
	creation := &CreationProgress{
		RunID: record.Creation.RunID, Status: record.Creation.Status, Phase: creationPhase(record.Creation.Step),
		Attempt: record.Creation.Attempts, AcceptedAt: record.Creation.AcceptedAt, UpdatedAt: record.Creation.UpdatedAt,
		RetryAt: record.Creation.RetryAt, CompletedAt: record.Creation.CompletedAt,
	}
	if record.Creation.Status == CreationSucceeded {
		status = TaskRunning
		runtimeAvailable = true
	} else {
		if record.Creation.Failure != nil {
			creation.Failure = &CreationFailure{Code: record.Creation.Failure.Code, Message: record.Creation.Failure.Message, Retryable: record.Creation.Failure.Retryable}
		}
		if record.Creation.Status == CreationFailed {
			status = TaskFailed
		}
	}
	snapshot := TaskSnapshot{
		TaskID: record.TaskID, WorkspaceID: record.WorkspaceID, Status: status, Creation: creation,
		ExecutionTarget: record.Request.ExecutionTarget,
		CreatedByUserID: record.Request.CreatedByUserID, ProjectID: record.Request.ProjectID,
		Knowledge:      KnowledgeSnapshot{ProjectID: record.Request.ProjectID, KnowledgeBaseIDs: append([]string(nil), record.Request.KnowledgeBaseIDs...), SnapshotID: record.Request.KnowledgeSnapshotID, SHA256: record.Request.KnowledgeSnapshotSHA256},
		PersonalMemory: record.Request.PersonalMemory.Clone(),
		ProjectMemory:  record.Request.ProjectMemory.Clone(),
		Title:          record.Request.Title, FlowID: record.Request.FlowID, FlowVersion: record.Request.FlowVersion,
		Repository: record.Request.Repository, BaseBranch: record.Request.BaseBranch, Model: cloneModelSelection(record.Model), Git: record.Request.Git,
		Runtime: record.Request.Runtime, LarkConnectionID: record.Request.LarkConnectionID, ConnectorSelections: append([]taskcontract.ConnectorSelection(nil), record.Request.ConnectorSelections...), ArtifactConfiguration: artifactruntime.CloneSelection(record.Request.ArtifactConfiguration), ArtifactConfigurationSnapshots: append([]artifactruntime.Snapshot(nil), record.Request.ArtifactConfigurationSnapshots...), RuntimeAvailable: runtimeAvailable, RuntimeGeneration: record.RuntimeGeneration, ExecutionGeneration: record.ActiveExecutionGeneration,
		Context: TaskContext{
			Objective: record.Request.Title, FlowInputs: cloneStringMap(record.Request.FlowInputs), Revision: 1,
			FrozenAt: record.Request.FrozenAt, Documents: append([]TaskDocument(nil), record.Request.Documents...),
			WorkItems: append([]WorkItem(nil), record.Request.WorkItems...), PersonalMemory: record.Request.PersonalMemory.Clone(), ProjectMemory: record.Request.ProjectMemory.Clone(),
		},
	}
	agentByStage := make(map[string]StageAgentSnapshot)
	if record.Model.ProviderID != "" && record.Model.ModelID != "" {
		if manifest, err := buildExecutionManifest(record); err == nil {
			for _, worknode := range manifest.Spec.Flow.WorkNodes {
				agentByStage[worknode.ID] = stageAgentSnapshot(worknode)
			}
		}
	}
	if flow, err := frozenExecutableFlow(record.Request); err == nil {
		for _, worknode := range flow.WorkNodes {
			snapshot.WorkNodes = append(snapshot.WorkNodes, StageSnapshot{
				ID: worknode.ID, Title: worknode.Title, DependsOn: append([]string(nil), worknode.DependsOn...),
				Inputs: append([]string(nil), worknode.Inputs...), Outputs: append([]string(nil), worknode.Outputs...), Status: StagePending,
				Agent: agentByStage[worknode.ID],
			})
		}
	}
	return snapshot
}

func (m *Manager) sweepRetention() {
	m.mu.RLock()
	taskIDs := append([]string(nil), m.taskOrder...)
	m.mu.RUnlock()
	for _, taskID := range taskIDs {
		m.mu.RLock()
		record, exists := m.records[taskID]
		value := m.routes[taskID]
		m.mu.RUnlock()
		if exists && isPersonalTask(record) {
			_, _ = m.personalSnapshot(m.ctx, record)
			continue
		}
		if exists && !retiredLocalRecord(record) {
			m.expireFailedRestore(record)
			m.mu.RLock()
			record, exists = m.records[taskID]
			m.mu.RUnlock()
		}
		if !exists || value == nil || retiredLocalRecord(record) || record.Creation.Status != CreationSucceeded || record.SandboxDeleted || record.Lost || record.Request.Runtime.MaxRetentionSeconds <= 0 {
			continue
		}
		value.mu.RLock()
		runnerReady := value.runner != nil
		value.mu.RUnlock()
		if !runnerReady {
			// Creation records are cached before a Runner connection exists. The
			// retention sweep must not treat that transient route as executable.
			continue
		}
		if record.RetainUntil != nil && !m.now().UTC().Before(*record.RetainUntil) {
			m.archiveExpired(taskID, value, record)
			continue
		}
		probeCtx, cancel := context.WithTimeout(m.ctx, 5*time.Second)
		_, _ = m.snapshot(probeCtx, value, record.WorkspaceID, taskID)
		cancel()
	}
}

func (m *Manager) observeTerminal(ctx context.Context, taskID string, handle sandbox.Handle, runner runnerport.Client, snapshot TaskSnapshot) {
	if snapshot.Status != TaskCompleted && snapshot.Status != TaskFailed && snapshot.Status != TaskCanceled {
		return
	}
	m.mu.RLock()
	preview, previewExists := m.records[taskID]
	m.mu.RUnlock()
	if !previewExists || !matchesTerminalTask(preview, handle, snapshot) {
		return
	}
	_ = m.markObservabilityRunTerminal(context.WithoutCancel(ctx), preview, snapshot.Status, m.now().UTC())
	if preview.TerminalAt != nil || m.repository == nil {
		return
	}
	previewGeneration := snapshot.ExecutionGeneration
	if previewGeneration < 1 {
		previewGeneration = preview.ActiveExecutionGeneration
	}
	if previewGeneration < 1 {
		previewGeneration = 1
	}
	snapshot.ExecutionGeneration = previewGeneration
	contribution := collectTaskMemoryContribution(ctx, runner, snapshot)
	m.mu.Lock()
	record, exists := m.records[taskID]
	if !exists || record.TerminalAt != nil || !matchesTerminalTask(record, handle, snapshot) {
		m.mu.Unlock()
		return
	}
	terminalAt := m.now().UTC()
	retainUntil := terminalAt.Add(time.Duration(record.Request.Runtime.MaxRetentionSeconds) * time.Second)
	executionGeneration := snapshot.ExecutionGeneration
	if executionGeneration < 1 {
		executionGeneration = record.ActiveExecutionGeneration
	}
	if executionGeneration < 1 {
		executionGeneration = 1
	}
	record.ActiveExecutionGeneration = executionGeneration
	record.RetentionExecutionGeneration = executionGeneration
	record.TerminalAt = &terminalAt
	if record.Request.Runtime.MaxRetentionSeconds > 0 {
		record.RetainUntil = &retainUntil
	} else {
		record.RetainUntil = nil
	}
	var saved persistedRecord
	var err error
	if repository, ok := m.repository.(terminalLearningRepository); ok {
		saved, err = repository.SaveTerminalWithLearning(m.ctx, record, record.Revision, snapshot, contribution)
	} else if contribution != nil {
		if repository, ok := m.repository.(terminalMemoryRepository); ok {
			saved, err = repository.SaveTerminalWithMemoryContribution(m.ctx, record, record.Revision, *contribution)
		} else {
			saved, err = m.repository.Save(m.ctx, record, record.Revision)
		}
	} else {
		saved, err = m.repository.Save(m.ctx, record, record.Revision)
	}
	if err != nil {
		m.mu.Unlock()
		return
	}
	record = saved
	m.records[taskID] = saved
	m.mu.Unlock()
	if marker, ok := m.provider.(sandbox.RetentionMarker); ok && !retiredLocalRecord(record) && record.RetainUntil != nil {
		_ = marker.MarkRetention(ctx, handle, terminalAt, retainUntil)
	}
	if _, durable := m.repository.(terminalNotificationStore); !durable && m.notifyTaskTerminal != nil && record.Request.CreatedByUserID != "" {
		_ = m.notifyTaskTerminal(context.WithoutCancel(ctx), TaskTerminalNotification{WorkspaceID: record.WorkspaceID, TaskID: record.TaskID, OwnerUserID: record.Request.CreatedByUserID, Title: record.Request.Title, Status: snapshot.Status})
	}
	if m.runtimeSnapshots != nil && !retiredLocalRecord(record) {
		snapshotID, err := randomID("runtime-snapshot-")
		if err != nil {
			m.recordSnapshotFailure(taskID, executionGeneration, "", err)
			return
		}
		m.mu.Lock()
		record = m.records[taskID]
		captureScheduled := false
		if record.ActiveExecutionGeneration == executionGeneration {
			record.SnapshotID = snapshotID
			record.SnapshotStatus = string(runtimesnapshot.SnapshotPending)
			record.SnapshotFailure = ""
			if saved, saveErr := m.repository.Save(m.ctx, record, record.Revision); saveErr == nil {
				record = saved
				m.records[taskID] = saved
				captureScheduled = true
			}
		}
		m.mu.Unlock()
		if !captureScheduled {
			return
		}
		safego.GoContext(&m.wg, context.WithoutCancel(ctx), "orchestration.captureRuntimeSnapshot", func(baseCtx context.Context) {
			captureCtx, cancel := context.WithTimeout(baseCtx, 30*time.Minute)
			defer cancel()
			captured, captureErr := m.runtimeSnapshots.Capture(captureCtx, CaptureRuntimeRequest{SnapshotID: snapshotID, TaskID: taskID, WorkspaceID: snapshot.WorkspaceID, Sandbox: handle, Runner: runner, RuntimeGeneration: record.RuntimeGeneration, ExecutionGeneration: executionGeneration, CreatedAt: terminalAt})
			if captureErr != nil || captured.Status != runtimesnapshot.SnapshotReady || captured.Manifest.TaskID != taskID || captured.Manifest.ExecutionGeneration != executionGeneration || captured.ManifestSHA256 == "" {
				if captureErr == nil {
					captureErr = errors.New("runtime snapshot capture did not become ready for the retained execution")
				}
				m.recordSnapshotFailure(taskID, executionGeneration, snapshotID, captureErr)
				return
			}
			m.mu.Lock()
			current, ok := m.records[taskID]
			if ok && current.ActiveExecutionGeneration == executionGeneration && current.SnapshotID == snapshotID {
				current.SnapshotStatus = string(runtimesnapshot.SnapshotReady)
				current.SnapshotManifestSHA256 = captured.ManifestSHA256
				current.SnapshotFailure = ""
				current.SnapshotRetryAt = nil
				if saved, saveErr := m.repository.Save(m.ctx, current, current.Revision); saveErr == nil {
					m.records[taskID] = saved
				}
			}
			m.mu.Unlock()
		})
	}
}

func (m *Manager) archiveExpired(taskID string, value *route, record persistedRecord) {
	value.lifecycleMu.Lock()
	defer value.lifecycleMu.Unlock()
	m.mu.RLock()
	currentRecord, exists := m.records[taskID]
	m.mu.RUnlock()
	if !exists || retiredLocalRecord(currentRecord) || currentRecord.RetainUntil == nil || m.now().UTC().Before(*currentRecord.RetainUntil) {
		return
	}
	record = currentRecord
	value.mu.RLock()
	if value.archived || value.lost {
		value.mu.RUnlock()
		return
	}
	snapshot := value.last.Clone()
	handle := value.sandbox
	value.mu.RUnlock()
	if snapshot.Status != TaskCompleted && snapshot.Status != TaskFailed && snapshot.Status != TaskCanceled {
		return
	}
	snapshotGeneration := snapshot.ExecutionGeneration
	if snapshotGeneration < 1 {
		snapshotGeneration = record.RetentionExecutionGeneration
	}
	if record.RetentionExecutionGeneration < 1 || record.ActiveExecutionGeneration != record.RetentionExecutionGeneration || snapshotGeneration != record.RetentionExecutionGeneration {
		return
	}
	if m.runtimeSnapshots != nil {
		if record.SnapshotStatus != string(runtimesnapshot.SnapshotReady) || record.SnapshotID == "" {
			return
		}
		verifyCtx, cancel := context.WithTimeout(m.ctx, 5*time.Minute)
		verified, err := m.runtimeSnapshots.VerifyReady(verifyCtx, record.SnapshotID)
		cancel()
		if err != nil || verified.Status != runtimesnapshot.SnapshotReady || verified.Manifest.ExecutionGeneration != record.RetentionExecutionGeneration || verified.Manifest.TaskID != taskID || verified.ManifestSHA256 != record.SnapshotManifestSHA256 {
			if err == nil {
				err = errors.New("runtime snapshot no longer matches retained execution")
			}
			m.recordSnapshotFailure(taskID, record.RetentionExecutionGeneration, record.SnapshotID, err)
			return
		}
	}
	// Persist the immutable final view and deletion intent before calling the
	// Provider. A control-plane crash after Delete can therefore retry/finalize
	// without losing the task's terminal evidence.
	snapshot.RuntimeAvailable = false
	snapshot.RuntimeGeneration = record.RuntimeGeneration
	record.FinalSnapshot = &snapshot
	record.DeletionPending = true
	if err := m.updateRecord(&record); err != nil {
		return
	}
	cleanupCtx, cancel := context.WithTimeout(m.ctx, 15*time.Second)
	err := m.deleteSandbox(cleanupCtx, handle, sandboxDeletionLifecycleExpired)
	cancel()
	if err != nil {
		return
	}
	record.DeletionPending = false
	record.SandboxDeleted = true
	if err := m.updateRecord(&record); err != nil {
		return
	}
	value.mu.Lock()
	runner := value.runner
	value.archived = true
	value.runner = nil
	value.last = snapshot
	value.mu.Unlock()
	closeRunner(runner)
}

func startTerminalNotifications(m *Manager) {
	db, ok := m.repository.(terminalNotificationStore)
	if !ok || m.notifyTaskTerminal == nil {
		return
	}
	safego.GoContext(&m.wg, m.ctx, "orchestration.runTerminalNotifications", func(ctx context.Context) {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			for range 32 {
				more, err := deliverTerminalNotification(ctx, db, m.notifyTaskTerminal)
				if err != nil || !more {
					break
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	})
}

func deliverTerminalNotification(ctx context.Context, db terminalNotificationStore, notify func(context.Context, TaskTerminalNotification) error) (bool, error) {
	bounded, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	d, err := db.claimTerminalNotification(bounded)
	if err != nil || d.id == "" {
		return false, err
	}
	if d.current {
		err = notify(bounded, d.event)
	}
	ackCtx, finish := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer finish()
	return true, db.settleTerminalNotification(ackCtx, d, err == nil)
}
