package remotetask

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// prepareCreationReplacement renews the live credentials and short-lived
// bootstrap material for an already frozen Task. It does not persist state,
// stop the old Sandbox, or call a Sandbox Provider.
func (m *Manager) prepareCreationReplacement(ctx context.Context, record persistedRecord, runtime RuntimeSelection) (prepared persistedRecord, issued []sandbox.SecretLeaseRef, err error) {
	if err := rejectRetiredLocalRecord(record); err != nil {
		return record, nil, err
	}
	if m == nil || record.TaskID == "" || record.WorkspaceID == "" || record.FrozenLifecycleSpec == nil || record.RuntimeGeneration < 1 {
		return record, nil, errors.New("creation replacement requires a frozen task runtime")
	}
	if err := validateReplacementRuntime(record.Request.Runtime, runtime); err != nil {
		return record, nil, err
	}
	issuedLeases := make([]sandbox.SecretLeaseRef, 0, 8)
	defer func() {
		if err == nil {
			return
		}
		for _, lease := range issuedLeases {
			_ = m.secretLeases.Revoke(context.WithoutCancel(ctx), lease.LeaseID)
		}
		issued = nil
		prepared = record
	}()

	request := record.Request
	request.Runtime = runtime
	resolvedModel, err := m.resolveRecordModel(ctx, record)
	if err != nil {
		return record, nil, fmt.Errorf("resolve replacement task model: %w", err)
	}
	resolvedModel = refreshedFrozenModel(record.Model, resolvedModel)
	if err := validateReplacementModel(record, resolvedModel); err != nil {
		return record, nil, err
	}
	// Context, output capacity, and pricing are frozen execution decisions. A
	// live credential refresh may advance registry revisions without changing
	// those recorded model semantics.
	resolvedModel.ContextWindowTokens = record.Model.ContextWindowTokens
	resolvedModel.MaxOutputTokens = record.Model.MaxOutputTokens
	resolvedModel.InputModalities = slices.Clone(record.Model.InputModalities)
	resolvedModel.Pricing = record.Model.Pricing

	repositoryURL, err := normalizeRepositoryURL(request.Repository)
	if err != nil {
		return record, nil, err
	}
	gitSelection := &gitconnector.Selection{ConnectorID: request.Git.ConnectorID, ConnectorRevision: request.Git.ConnectorRevision, CredentialRevision: request.Git.CredentialRevision, Provider: gitconnector.Provider(request.Git.Provider), RepositoryAuthority: request.Git.RepositoryAuthority}
	resolvedGit, err := m.resolveGit(ctx, request.CreatedByUserID, repositoryURL, gitSelection)
	if err != nil {
		return record, nil, fmt.Errorf("resolve replacement task Git credential: %w", err)
	}
	if !reflect.DeepEqual(resolvedGit.Selection, *gitSelection) {
		return record, nil, errors.New("replacement task Git selection changed")
	}

	knowledge := KnowledgeResolution{}
	if request.KnowledgeSnapshotID != "" {
		if m.resolveKnowledge == nil {
			return record, nil, errors.New("replacement task Knowledge access renewal is unavailable")
		}
		knowledge, err = m.resolveKnowledge(ctx, request, record.TaskID)
		expectedScopeID := request.ProjectID
		if expectedScopeID == "" {
			expectedScopeID = request.WorkspaceID
		}
		if err != nil || knowledge.ProjectID != expectedScopeID || knowledge.SnapshotID != request.KnowledgeSnapshotID || knowledge.SnapshotSHA256 != request.KnowledgeSnapshotSHA256 || knowledge.AccessToken == "" {
			return record, nil, errors.New("replacement task Knowledge snapshot changed or access renewal is incomplete")
		}
	}

	capabilities, artifactPayload, err := m.prepareFrozenCapabilities(ctx, request, record)
	if err != nil {
		return record, nil, err
	}

	toolchainLock, err := m.prepareReplacementToolchain(ctx, request, record.ToolchainLock, resolvedGit, repositoryURL, runtime)
	if err != nil {
		return record, nil, err
	}

	sandboxID, err := randomID("sandbox-")
	if err != nil {
		return record, nil, err
	}
	runtimeGeneration := record.RuntimeGeneration + 1
	runnerToken := m.runnerToken(sandboxID)
	workloadKind, workloadID := observabilityWorkload(request)
	observabilityRunID := environmentValue(record.FrozenLifecycleSpec.Bootstrap.Runtime.Env, "FUSION_OBSERVABILITY_RUN_ID")
	bootstrap, err := m.runtimeBootstrap(record.WorkspaceID, record.TaskID, sandboxID, runtimeGeneration, runnerToken, resolvedModel, resolvedGit, knowledge, capabilities, toolchainLock, workloadKind, workloadID, observabilityRunID)
	if err != nil {
		return record, nil, err
	}
	if err := m.attachPlatformCLIBootstrap(ctx, request, record.TaskID, runtimeGeneration, knowledge, &bootstrap); err != nil {
		return record, nil, err
	}
	bootstrap.environment = append(bootstrap.environment, m.taskCLIEnvironment(record.Request)...)

	issue := func(audience string, material sandbox.SecretMaterial) (sandbox.SecretLeaseRef, error) {
		lease, issueErr := m.secretLeases.Issue(ctx, audience, m.secretLeaseTTL, true, material)
		if issueErr == nil {
			issuedLeases = append(issuedLeases, lease)
		}
		return lease, issueErr
	}
	runnerLease, err := issue("runner:"+sandboxID+":control", bootstrap.runner)
	if err != nil {
		return record, nil, fmt.Errorf("issue replacement runner secret lease: %w", err)
	}
	modelLease, err := issue("runner:"+sandboxID+":model", bootstrap.model)
	if err != nil {
		return record, nil, fmt.Errorf("issue replacement model secret lease: %w", err)
	}
	secretLeases := []sandbox.SecretLeaseRef{runnerLease, modelLease}
	var gitLease *sandbox.SecretLeaseRef
	if len(bootstrap.git) > 0 {
		lease, issueErr := issue("git:"+sandboxID, bootstrap.git)
		if issueErr != nil {
			return record, nil, fmt.Errorf("issue replacement Git secret lease: %w", issueErr)
		}
		gitLease = &lease
		secretLeases = append(secretLeases, lease)
	}
	if len(artifactPayload) > 0 {
		lease, issueErr := issue("runner:"+sandboxID+":artifact-config", sandbox.SecretMaterial{artifactruntime.SecretEnvironment: artifactPayload})
		if issueErr != nil {
			return record, nil, fmt.Errorf("issue replacement artifact configuration lease: %w", issueErr)
		}
		secretLeases = append(secretLeases, lease)
	}
	if knowledge.SnapshotID != "" {
		lease, issueErr := issue("runner:"+sandboxID+":knowledge", bootstrap.knowledge)
		if issueErr != nil {
			return record, nil, fmt.Errorf("issue replacement Knowledge secret lease: %w", issueErr)
		}
		secretLeases = append(secretLeases, lease)
	}
	if len(capabilities.Lock.Skills) > 0 {
		if capabilities.DownloadToken == "" || !sandbox.DigestPinnedImage(m.capabilityMaterializerImage) {
			return record, nil, errors.New("replacement Skill capabilities require renewed download access and a digest-pinned materializer image")
		}
		lease, issueErr := issue("materializer:"+sandboxID, bootstrap.capabilities)
		if issueErr != nil {
			return record, nil, fmt.Errorf("issue replacement capability materializer secret lease: %w", issueErr)
		}
		secretLeases = append(secretLeases, lease)
	}
	for _, capabilityID := range sortedMCPSecretIDs(capabilities.MCPSecrets) {
		if !capabilityLocked(capabilities.Lock, capabilityID) {
			return record, nil, fmt.Errorf("replacement MCP capability %q is not locked", capabilityID)
		}
		material := cloneSecretMaterial(capabilities.MCPSecrets[capabilityID])
		material["FUSION_MCP_EGRESS_TOKEN"] = []byte(m.mcpEgressToken(sandboxID, capabilityID))
		lease, issueErr := issue("mcp:"+capabilityID, material)
		if issueErr != nil {
			return record, nil, fmt.Errorf("issue replacement MCP %s secret lease: %w", capabilityID, issueErr)
		}
		secretLeases = append(secretLeases, lease)
	}

	spec := *record.FrozenLifecycleSpec
	spec.SandboxID = sandboxID
	spec.RuntimeRevision = runtime.Revision
	spec.Bootstrap.Runtime.Image = runtime.RunnerImage
	spec.Bootstrap.Runtime.Env = bootstrap.environment
	spec.Bootstrap.Repository.GitLease = gitLease
	spec.Bootstrap.Capabilities = record.CapabilityLock
	spec.Bootstrap.CapabilityMaterializerImage = capabilityMaterializerImageFor(record.CapabilityLock, m.capabilityMaterializerImage)
	spec.Bootstrap.Toolchain = toolchainLock.ToRunnerLock()
	spec.Bootstrap.SecretLeases = secretLeases
	if err := spec.Validate(); err != nil {
		return record, nil, fmt.Errorf("validate replacement task SandboxSpec: %w", err)
	}

	prepared = record
	prepared.SandboxID = sandboxID
	prepared.Sandbox = sandbox.Handle{}
	prepared.RuntimeGeneration = runtimeGeneration
	prepared.Request = request
	prepared.Model = modelSelection(resolvedModel)
	prepared.Model.Pricing = record.Model.Pricing
	prepared.ModelBaseURL = resolvedModel.BaseURL
	prepared.ToolchainLock = toolchainLock
	prepared.FrozenLifecycleSpec = &spec
	prepared.CreationBootstrapExpiresAt = replacementBootstrapExpiry(issuedLeases, capabilities.DownloadExpiresAt)
	if record.FrozenSandboxSpec != nil {
		portable := *record.FrozenSandboxSpec
		portable.Lifecycle = spec
		if portable.Lifecycle.Bootstrap.Runtime.Image != record.FrozenSandboxSpec.Lifecycle.Bootstrap.Runtime.Image {
			if err := updateReplacementArtifact(&portable.Selection.Artifact, runtime.RunnerImage); err != nil {
				return record, nil, err
			}
		}
		if _, err := portable.Digest(); err != nil {
			return record, nil, fmt.Errorf("validate portable replacement SandboxSpec: %w", err)
		}
		prepared.SandboxSelection = &portable.Selection
		prepared.FrozenSandboxSpec = &portable
	}
	return prepared, issuedLeases, nil
}

func validateReplacementRuntime(frozen, replacement RuntimeSelection) error {
	if strings.TrimSpace(replacement.RunnerImage) == "" || !sandbox.DigestPinnedImage(replacement.RunnerImage) || replacement.Revision == 0 || replacement.CPURequestMillis <= 0 || replacement.MemoryRequestMiB <= 0 || replacement.CPULimitMillis < replacement.CPURequestMillis || replacement.MemoryLimitMiB < replacement.MemoryRequestMiB {
		return errors.New("replacement Sandbox Runtime Profile is invalid")
	}
	got, want := replacement, frozen
	got.Revision, got.RunnerImage = want.Revision, want.RunnerImage
	if !reflect.DeepEqual(got, want) {
		return errors.New("replacement Sandbox Runtime Profile changed frozen resource or retention decisions")
	}
	return nil
}

func validateReplacementModel(record persistedRecord, resolved llmgateway.ResolvedModel) error {
	if resolved.GatewayID != record.Model.GatewayID || resolved.ProviderID != record.Model.ProviderID || resolved.ModelID != record.Model.ModelID || resolved.Model != record.Model.Profile || resolved.Protocol != frozenModelProtocol(record.Model) {
		return errors.New("replacement task model identity changed")
	}
	gatewayURL, err := url.Parse(resolved.BaseURL)
	if err != nil || canonicalAuthority(gatewayURL) != record.GatewayAuthority {
		return errors.New("replacement task model gateway authority changed")
	}
	return nil
}

// prepareFrozenCapabilities 供恢复和重建共用：只续租冻结能力与当前凭据，不重新解析 Flow 引用。
func (m *Manager) prepareFrozenCapabilities(ctx context.Context, request CreateRequest, record persistedRecord) (CapabilityResolution, []byte, error) {
	if record.CapabilityLock.Empty() {
		if request.ArtifactConfiguration != nil || len(request.ArtifactConfigurationSnapshots) != 0 {
			return CapabilityResolution{}, nil, errors.New("frozen task has artifact configuration without a capability lock")
		}
		resolution := CapabilityResolution{Lock: record.CapabilityLock}
		if err := m.resolveTaskConnectors(ctx, request, &resolution, &record.CapabilityLock); err != nil {
			return CapabilityResolution{}, nil, err
		}
		return resolution, nil, nil
	}
	payload, encoded, err := m.resolveFrozenArtifactConfiguration(ctx, request, record.TaskID)
	if err != nil {
		return CapabilityResolution{}, nil, err
	}
	resolution, err := m.renewFrozenCapabilityLock(ctx, request, record, payload)
	return resolution, encoded, err
}

func (m *Manager) resolveFrozenArtifactConfiguration(ctx context.Context, request CreateRequest, taskID string) (artifactruntime.Payload, []byte, error) {
	if request.ArtifactConfiguration == nil {
		if len(request.ArtifactConfigurationSnapshots) != 0 {
			return artifactruntime.Payload{}, nil, errors.New("frozen task artifact snapshots have no selection")
		}
		return artifactruntime.Payload{}, nil, nil
	}
	if m.resolveArtifactConfiguration == nil {
		return artifactruntime.Payload{}, nil, errors.New("frozen task artifact configuration resolution is unavailable")
	}
	payload, err := m.resolveArtifactConfiguration(ctx, request, "task:"+taskID, *request.ArtifactConfiguration)
	if err != nil {
		return payload, nil, fmt.Errorf("resolve frozen artifact configuration: %w", err)
	}
	if !reflect.DeepEqual(payload.Snapshots(), request.ArtifactConfigurationSnapshots) {
		return payload, nil, errors.New("frozen artifact configuration snapshot changed")
	}
	encoded, err := artifactruntime.Encode(payload)
	return payload, encoded, err
}

func (m *Manager) renewFrozenCapabilityLock(ctx context.Context, request CreateRequest, record persistedRecord, payload artifactruntime.Payload) (CapabilityResolution, error) {
	if m.refreshCapabilities == nil {
		return CapabilityResolution{}, errors.New("frozen task capability renewal is unavailable")
	}
	raw, err := rawCapabilityLock(record.CapabilityLock, payload)
	if err != nil {
		return CapabilityResolution{}, err
	}
	resolution, err := m.refreshCapabilities(ctx, request, record.TaskID, raw)
	if err != nil {
		return CapabilityResolution{}, fmt.Errorf("renew frozen task capabilities: %w", err)
	}
	if err := m.resolveTaskConnectors(ctx, request, &resolution, &record.CapabilityLock); err != nil {
		return CapabilityResolution{}, err
	}
	if request.ArtifactConfiguration != nil {
		if err := applyArtifactMCPConfiguration(payload, &resolution); err != nil {
			return CapabilityResolution{}, fmt.Errorf("replay frozen MCP artifact configuration: %w", err)
		}
	}
	if err := sandbox.ValidateCapabilityLock(resolution.Lock); err != nil {
		return CapabilityResolution{}, fmt.Errorf("validate frozen task capability lock: %w", err)
	}
	if !reflect.DeepEqual(resolution.Lock, record.CapabilityLock) {
		return CapabilityResolution{}, errors.New("frozen task capability lock changed")
	}
	return resolution, nil
}

func rawCapabilityLock(frozen sandbox.CapabilityLock, payload artifactruntime.Payload) (sandbox.CapabilityLock, error) {
	raw := frozen
	raw.RemoteMCP = append([]sandbox.RemoteMCPLock(nil), frozen.RemoteMCP...)
	for index := range raw.RemoteMCP {
		raw.RemoteMCP[index].CredentialHeaders = cloneStringMap(raw.RemoteMCP[index].CredentialHeaders)
	}
	for _, configuration := range payload.Configurations {
		if configuration.Binding.Kind != "mcp" {
			continue
		}
		var content artifactMCPConfiguration
		if err := decodeArtifactMCPConfiguration(configuration.Content, &content); err != nil {
			return sandbox.CapabilityLock{}, fmt.Errorf("reconstruct raw frozen MCP lock: %w", err)
		}
		_, remoteIndex, name := lockedMCP(raw, configuration.Binding.ID, configuration.Binding.Version)
		if name == "" {
			return sandbox.CapabilityLock{}, errors.New("reconstruct raw frozen MCP lock: configured MCP is not frozen")
		}
		if remoteIndex < 0 {
			continue
		}
		for header := range content.MCPServers[name].Headers {
			expected := artifactMCPSecretEnvironment(configuration.Binding.ID, header)
			if raw.RemoteMCP[remoteIndex].CredentialHeaders[header] != expected {
				return sandbox.CapabilityLock{}, errors.New("reconstruct raw frozen MCP lock: persisted header binding does not match the frozen artifact snapshot")
			}
			delete(raw.RemoteMCP[remoteIndex].CredentialHeaders, header)
		}
		if len(raw.RemoteMCP[remoteIndex].CredentialHeaders) == 0 {
			raw.RemoteMCP[remoteIndex].CredentialHeaders = nil
		}
	}
	return raw, nil
}

func decodeArtifactMCPConfiguration(content []byte, target *artifactMCPConfiguration) error {
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil || len(target.MCPServers) != 1 {
		return artifactruntime.ErrPayload
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return artifactruntime.ErrPayload
	}
	return nil
}

func (m *Manager) prepareReplacementToolchain(ctx context.Context, request CreateRequest, frozen toolchain.Lock, git gitconnector.ResolvedCredential, repositoryURL string, runtime RuntimeSelection) (toolchain.Lock, error) {
	if frozen.SchemaVersion == "" {
		return frozen, nil
	}
	if m.resolveToolchain == nil {
		return toolchain.Lock{}, errors.New("replacement task toolchain resolution is unavailable")
	}
	resolved, err := m.resolveToolchain(ctx, request, git, repositoryURL, request.Git.BaseRevision, runtime)
	if err != nil {
		return toolchain.Lock{}, fmt.Errorf("resolve replacement task toolchain: %w", err)
	}
	if err := resolved.Validate(); err != nil {
		return toolchain.Lock{}, fmt.Errorf("validate replacement task toolchain: %w", err)
	}
	if !reflect.DeepEqual(toolchainWithoutRuntimeImage(resolved), toolchainWithoutRuntimeImage(frozen)) || !toolchainRuntimeMatches(resolved, runtimeImageDigest(runtime.RunnerImage)) {
		return toolchain.Lock{}, errors.New("replacement task toolchain changed frozen decisions beyond its Runner image binding")
	}
	return resolved, nil
}

func toolchainWithoutRuntimeImage(lock toolchain.Lock) toolchain.Lock {
	result := lock
	// 空字段经 JSON 持久化会被省略；不能把 nil 与空集合的差异当成决策漂移。
	if len(result.Inputs) == 0 {
		result.Inputs = nil
	}
	result.Components = append([]toolchain.Component(nil), lock.Components...)
	for index := range result.Components {
		result.Components[index].RunnerImageDigest = ""
		if len(result.Components[index].Activation) == 0 {
			result.Components[index].Activation = nil
		}
	}
	return result
}

func updateReplacementArtifact(artifact *sandboxcatalog.RuntimeArtifactRef, image string) error {
	separator := strings.LastIndex(image, "@sha256:")
	if separator <= 0 || runtimeImageDigest(image) == "" {
		return errors.New("portable replacement runtime image is not digest pinned")
	}
	artifact.Reference = image[:separator]
	artifact.Digest = image[separator+1:]
	return nil
}

func environmentValue(values []sandbox.EnvVar, name string) string {
	for _, value := range values {
		if value.Name == name {
			return value.Value
		}
	}
	return ""
}

func replacementBootstrapExpiry(leases []sandbox.SecretLeaseRef, capabilityExpiry time.Time) time.Time {
	earliest := capabilityExpiry
	for _, lease := range leases {
		if lease.ExpiresAt.IsZero() {
			continue
		}
		if earliest.IsZero() || lease.ExpiresAt.Before(earliest) {
			earliest = lease.ExpiresAt
		}
	}
	return earliest
}
