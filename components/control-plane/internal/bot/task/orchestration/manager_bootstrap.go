package remotetask

import (
	"context"
	"errors"
	"fmt"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	executioncore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/llmproxy"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"maps"
	"net/url"
	"slices"
	"sort"
	"strings"
)

func capabilityMaterializerImageFor(lock sandbox.CapabilityLock, configured string) string {
	if len(lock.Skills) == 0 {
		return ""
	}
	return configured
}

func capabilityLocked(lock sandbox.CapabilityLock, id string) bool {
	for _, value := range lock.StdioMCP {
		if value.ID == id {
			return true
		}
	}
	for _, value := range lock.LocalMCP {
		if value.ID == id {
			return true
		}
	}
	for _, value := range lock.RemoteMCP {
		if value.ID == id {
			return true
		}
	}
	return false
}

func sortedMCPSecretIDs(values map[string]sandbox.SecretMaterial) []string {
	ids := make([]string, 0, len(values))
	for id := range values {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Rebuild creates a new Task from the original business input. Runtime-bound
// selections are deliberately refreshed so Create resolves the current model
// credential, Git connector revision, knowledge snapshot, capabilities, and
// Sandbox Runtime Profile for the operator initiating the rebuild. The source
// connector identity remains a user-editable default.
func (m *Manager) Rebuild(ctx context.Context, workspaceID, taskID, createdByUserID string) (string, error) {
	if strings.TrimSpace(createdByUserID) == "" {
		return "", errors.New("authenticated task rebuilder is required")
	}
	m.mu.RLock()
	record, exists := m.records[taskID]
	m.mu.RUnlock()
	if !exists || record.WorkspaceID != workspaceID {
		return "", ErrTaskNotFound
	}
	if isPersonalTask(record) {
		if !personalTaskOwner(ctx, record) {
			return "", ErrTaskNotFound
		}
		return "", executioncore.ErrTargetUnavailable
	}
	request := record.Request
	if request.CreationSource != nil && request.CreatedByUserID != createdByUserID {
		return "", taskpolicy.ErrForbidden
	}
	if request.PersonalProviderModel && !personalProviderTaskOwner(ctx, request.CreatedByUserID, workspaceID) {
		return "", taskpolicy.ErrForbidden
	}
	request.TaskID = ""
	request.IdempotencyKey = ""
	request.CreatedByUserID = createdByUserID
	request.KnowledgeSnapshotID = ""
	request.KnowledgeSnapshotSHA256 = ""
	request.PersonalMemory = PersonalMemorySnapshot{}
	request.ProjectMemory = ProjectMemorySnapshot{}
	request.Git = GitSelection{ConnectorID: request.Git.ConnectorID}
	request.Runtime = RuntimeSelection{}
	request.Documents = append([]TaskDocument(nil), request.Documents...)
	request.WorkItems = append([]WorkItem(nil), request.WorkItems...)
	request.FlowInputs = cloneStringMap(request.FlowInputs)
	return m.createTask(ctx, request)
}

func cloneStringMap(source map[string]string) map[string]string {
	cloned := make(map[string]string, len(source))
	maps.Copy(cloned, source)
	return cloned
}

func normalizeRepositoryURL(repository string) (string, error) {
	value := strings.TrimSpace(repository)
	if repositorySlug.MatchString(value) {
		return "https://github.com/" + value + ".git", nil
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New("task repository must be an HTTPS Git URL or owner/repository slug")
	}
	return parsed.String(), nil
}

func modelSelection(model llmgateway.ResolvedModel) ModelSelection {
	source := ""
	if model.CredentialSource == llmgateway.CredentialSourceWorkspace {
		source = string(model.CredentialSource)
	}
	return ModelSelection{GatewayID: model.GatewayID, GatewayRevision: model.GatewayRevision, CredentialRevision: model.CredentialRevision, CredentialSource: source, Profile: model.Model, ProviderID: model.ProviderID, ModelID: model.ModelID, Protocol: string(model.Protocol), SupportedProtocols: modelProtocolStrings(model.SupportedProtocols), ContextWindowTokens: model.ContextWindowTokens, MaxOutputTokens: model.MaxOutputTokens, InputModalities: slices.Clone(model.InputModalities), Pricing: model.Pricing}
}

type runtimeBootstrapMaterial struct {
	environment  []sandbox.EnvVar
	runner       sandbox.SecretMaterial
	model        sandbox.SecretMaterial
	git          sandbox.SecretMaterial
	knowledge    sandbox.SecretMaterial
	capabilities sandbox.SecretMaterial
}

func cloneSecretMaterial(value sandbox.SecretMaterial) sandbox.SecretMaterial {
	cloned := make(sandbox.SecretMaterial, len(value))
	for name, secret := range value {
		cloned[name] = append([]byte(nil), secret...)
	}
	return cloned
}

func (m *Manager) attachPlatformCLIBootstrap(
	ctx context.Context,
	request CreateRequest,
	taskID string,
	runtimeGeneration int,
	knowledge KnowledgeResolution,
	bootstrap *runtimeBootstrapMaterial,
) error {
	if m.signPlatformCLIToken == nil {
		if knowledge.AccessToken != "" {
			bootstrap.runner["SKYMYTHOS_CLI_TOKEN"] = []byte(knowledge.AccessToken)
		}
		return nil
	}
	token, err := m.signPlatformCLIToken(ctx, request, taskID, runtimeGeneration, knowledge)
	if err != nil {
		return err
	}
	if token != "" {
		bootstrap.runner["SKYMYTHOS_CLI_TOKEN"] = []byte(token)
		if knowledge.SnapshotID != "" {
			bootstrap.knowledge["SKYMYTHOS_CLI_TOKEN"] = []byte(token)
		}
	}
	return nil
}

func creationPhase(step CreationStep) CreationPhase {
	switch step {
	case CreationFreezing:
		return CreationPhaseFreezing
	case CreationProvisioning:
		return CreationPhaseProvisioning
	case CreationWaitingRunner:
		return CreationPhaseWaitingReady
	case CreationStartingExecution:
		return CreationPhaseStarting
	case CreationDone:
		return CreationPhaseDone
	default:
		return CreationPhaseAccepted
	}
}

// repositoryEnvironment 仅在一次解析中持有凭据，预检结果不写入 Task 或传给 Planner。
// 最终冻结只使用非敏感 selection 与工具链锁；凭据仍通过现有 Secret Lease 下发。
type repositoryEnvironment struct {
	repositoryURL string
	revision      string
	git           gitconnector.ResolvedCredential
	toolchain     toolchain.Lock
}

func (environment repositoryEnvironment) selection() GitSelection {
	git := environment.git
	return GitSelection{ConnectorID: git.ConnectorID, ConnectorRevision: git.ConnectorRevision, CredentialRevision: git.CredentialRevision, Provider: string(git.Provider), RepositoryAuthority: git.RepositoryAuthority, BaseRevision: environment.revision}
}

// resolveRepositoryEnvironment 共享规划前预检与最终冻结的真实校验路径。
// 同一仓库/执行目标先解析授权凭据与当前提交，再按提交和 Runner 解析工具链；
// 例如 Go 最低版本不满足 → 保留 ErrNoMatch，调用方可以在进入 Planner 前拒绝。
// 不创建 Sandbox、不持久化结果；本机来源在凭据读取前拒绝。
func (m *Manager) resolveRepositoryEnvironment(ctx context.Context, request CreateRequest, runtime RuntimeSelection) (repositoryEnvironment, error) {
	environment := repositoryEnvironment{}
	if err := rejectRetiredLocalExecution(request); err != nil {
		return environment, err
	}
	repositoryURL, err := normalizeRepositoryURL(request.Repository)
	if err != nil {
		return environment, err
	}
	if m.resolveGit == nil {
		return environment, errors.New("git credential resolution is unavailable")
	}
	var requestedGit *gitconnector.Selection
	if request.Git.ConnectorID != "" {
		requestedGit = &gitconnector.Selection{ConnectorID: request.Git.ConnectorID}
	}
	resolvedGit, err := m.resolveGit(ctx, request.CreatedByUserID, repositoryURL, requestedGit)
	if err != nil {
		return environment, fmt.Errorf("resolve task Git credential: %w", err)
	}
	if m.resolveGitRevision == nil {
		return environment, errors.New("git revision resolution is unavailable")
	}
	revision, err := m.resolveGitRevision(ctx, resolvedGit, repositoryURL, request.BaseBranch)
	if err != nil {
		return environment, fmt.Errorf("freeze task Git revision: %w", err)
	}
	environment.repositoryURL, environment.revision, environment.git = repositoryURL, revision, resolvedGit
	request.Git = environment.selection()
	if err := m.populateToolchain(ctx, &environment, request, resolvedGit, repositoryURL, revision, runtime); err != nil {
		return repositoryEnvironment{}, err
	}
	return environment, nil
}

func (m *Manager) populateToolchain(ctx context.Context, environment *repositoryEnvironment, request CreateRequest, resolvedGit gitconnector.ResolvedCredential, repositoryURL, revision string, runtime RuntimeSelection) error {
	if m.resolveToolchain == nil {
		return nil
	}
	lock, err := m.resolveToolchain(ctx, request, resolvedGit, repositoryURL, revision, runtime)
	if err != nil {
		return fmt.Errorf("resolve task toolchain: %w", err)
	}
	if err = lock.Validate(); err != nil {
		return fmt.Errorf("validate task toolchain lock: %w", err)
	}
	environment.toolchain = lock
	return nil
}

func (m *Manager) proxyTaskModel(workspaceID, taskID, sandboxID string, generation int, model llmgateway.ResolvedModel) llmgateway.ResolvedModel {
	if m == nil || m.llmProxyBaseURL == "" || len(m.tokenKey) < 32 || strings.TrimSpace(sandboxID) == "" {
		return model
	}
	tok, err := llmproxy.Sign(m.tokenKey, llmproxy.Claims{
		Kind:        "task",
		WorkspaceID: workspaceID,
		TaskID:      taskID,
		SandboxID:   sandboxID,
		GatewayID:   model.GatewayID,
		Model:       model.Model,
		Protocol:    string(model.Protocol),
		Generation:  generation,
	})
	if err != nil {
		return model
	}
	model.BaseURL = llmgateway.RuntimeBaseURL(llmproxy.ProxyBaseURL(m.llmProxyBaseURL, tok), model.Protocol)
	model.Secret = tok
	return model
}

func (m *Manager) proxyRecordModelBaseURL(record persistedRecord) persistedRecord {
	if m == nil || m.llmProxyBaseURL == "" || len(m.tokenKey) < 32 || strings.TrimSpace(record.SandboxID) == "" {
		return record
	}
	protocol := frozenModelProtocol(record.Model)
	tok, err := llmproxy.Sign(m.tokenKey, llmproxy.Claims{
		Kind:        "task",
		WorkspaceID: record.WorkspaceID,
		TaskID:      record.TaskID,
		SandboxID:   record.SandboxID,
		GatewayID:   record.Model.GatewayID,
		Model:       record.Model.Profile,
		Protocol:    string(protocol),
		Generation:  record.RuntimeGeneration,
	})
	if err != nil {
		return record
	}
	record.ModelBaseURL = llmgateway.RuntimeBaseURL(llmproxy.ProxyBaseURL(m.llmProxyBaseURL, tok), protocol)
	return record
}

func (m *Manager) ResolveTaskModelProxy(ctx context.Context, claims llmproxy.Claims) (managed.ModelLeaseSpec, error) {
	record, ok := m.lookupActiveTaskForProxy(claims)
	if !ok {
		return managed.ModelLeaseSpec{}, llmproxy.ErrUnavailable
	}
	if record.Request.CreatedByUserID != "" {
		ctx = iam.WithPrincipal(ctx, iam.Principal{SubjectID: record.Request.CreatedByUserID, WorkspaceIDs: []string{record.WorkspaceID}})
	}
	resolved, err := m.resolveRecordModel(ctx, record)
	if err != nil {
		return managed.ModelLeaseSpec{}, err
	}
	return taskModelLeaseSpec(record.TaskID, claims, resolved), nil
}

func (m *Manager) lookupActiveTaskForProxy(claims llmproxy.Claims) (persistedRecord, bool) {
	if m == nil || strings.TrimSpace(claims.TaskID) == "" || strings.TrimSpace(claims.SandboxID) == "" {
		return persistedRecord{}, false
	}
	m.mu.RLock()
	record, exists := m.records[claims.TaskID]
	route := m.routes[claims.TaskID]
	m.mu.RUnlock()
	if !exists || routeIsTerminal(route) || !recordValidForProxy(record, claims) {
		return persistedRecord{}, false
	}
	return record, true
}

func recordValidForProxy(record persistedRecord, claims llmproxy.Claims) bool {
	if record.SandboxDeleted || record.Lost {
		return false
	}
	if claims.WorkspaceID != "" && record.WorkspaceID != claims.WorkspaceID {
		return false
	}
	return recordMatchesSandbox(record, claims.SandboxID)
}

func routeIsTerminal(r *route) bool {
	if r == nil {
		return false
	}
	r.mu.RLock()
	status := r.last.Status
	r.mu.RUnlock()
	return status == TaskCompleted || status == TaskFailed || status == TaskCanceled
}

func recordMatchesSandbox(record persistedRecord, sandboxID string) bool {
	if record.SandboxID == sandboxID {
		return true
	}
	return record.Restore != nil && record.Restore.State == RestorePreparing && record.Restore.NewSandbox.TaskID == sandboxID
}

func taskModelLeaseSpec(taskID string, claims llmproxy.Claims, resolved llmgateway.ResolvedModel) managed.ModelLeaseSpec {
	base := resolved.RawBaseURL
	if base == "" {
		base = resolved.BaseURL
	}
	protocol := strings.TrimSpace(claims.Protocol)
	if protocol == "" {
		protocol = string(resolved.Protocol)
	}
	return managed.ModelLeaseSpec{
		RunKey:   "task:" + taskID + ":" + claims.SandboxID,
		Protocol: protocol,
		BaseURL:  base,
		APIKey:   resolved.Secret,
	}
}
