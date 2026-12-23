package remotetask

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestPrepareCreationReplacementRenewsBootstrapWithoutChangingFrozenInputs(t *testing.T) {
	t.Parallel()
	manager, record, runtime, _ := replacementFixture(t)
	originalRequest := record.Request
	originalResources := record.FrozenLifecycleSpec.Resources
	originalRepository := record.FrozenLifecycleSpec.Bootstrap.Repository

	prepared, issued, err := manager.prepareCreationReplacement(t.Context(), record, runtime)
	if err != nil {
		t.Fatal(err)
	}
	if prepared.SandboxID == record.SandboxID || !strings.HasPrefix(prepared.SandboxID, "sandbox-") || prepared.RuntimeGeneration != record.RuntimeGeneration+1 {
		t.Fatalf("replacement identity = sandbox %q generation %d", prepared.SandboxID, prepared.RuntimeGeneration)
	}
	if len(issued) != 3 || prepared.CreationBootstrapExpiresAt.IsZero() {
		t.Fatalf("issued leases=%#v expiry=%v", issued, prepared.CreationBootstrapExpiresAt)
	}
	if !reflect.DeepEqual(prepared.Request.FrozenFlow, originalRequest.FrozenFlow) || !reflect.DeepEqual(prepared.Request.ExecutableFlow, originalRequest.ExecutableFlow) || !prepared.Request.FrozenAt.Equal(originalRequest.FrozenAt) || prepared.Request.Git.BaseRevision != originalRequest.Git.BaseRevision || !reflect.DeepEqual(prepared.Request.PersonalMemory, originalRequest.PersonalMemory) || !reflect.DeepEqual(prepared.Request.Documents, originalRequest.Documents) {
		t.Fatalf("replacement changed frozen request: %#v", prepared.Request)
	}
	if !reflect.DeepEqual(prepared.FrozenLifecycleSpec.Resources, originalResources) || prepared.FrozenLifecycleSpec.Bootstrap.Repository.URL != originalRepository.URL || prepared.FrozenLifecycleSpec.Bootstrap.Repository.BaseBranch != originalRepository.BaseBranch || prepared.FrozenLifecycleSpec.Bootstrap.Repository.BaseRevision != originalRepository.BaseRevision {
		t.Fatalf("replacement changed resources or repository: %#v", prepared.FrozenLifecycleSpec)
	}
	if prepared.FrozenLifecycleSpec.Bootstrap.Runtime.Image != runtime.RunnerImage || prepared.FrozenLifecycleSpec.RuntimeRevision != runtime.Revision || prepared.FrozenLifecycleSpec.Bootstrap.Repository.GitLease == nil {
		t.Fatalf("replacement runtime/bootstrap = %#v", prepared.FrozenLifecycleSpec)
	}
	if err := prepared.FrozenLifecycleSpec.Validate(); err != nil {
		t.Fatalf("replacement spec: %v", err)
	}
	if prepared.Model.GatewayRevision != 2 || prepared.Model.CredentialRevision != 2 || prepared.Model.ContextWindowTokens != record.Model.ContextWindowTokens || prepared.Model.MaxOutputTokens != record.Model.MaxOutputTokens || !reflect.DeepEqual(prepared.Model.Pricing, record.Model.Pricing) {
		t.Fatalf("replacement model = %#v", prepared.Model)
	}
}

func TestPrepareCreationReplacementRejectsModelDriftBeforeIssuingLeases(t *testing.T) {
	t.Parallel()
	manager, record, runtime, broker := replacementFixture(t)
	manager.resolveModel = func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
		return llmgateway.ResolvedModel{GatewayID: "gateway", Model: "coding", ProviderID: "openai", ModelID: "different", Protocol: runnerv1.ModelProtocolOpenAIResponses, BaseURL: "https://gateway.example/v1", Secret: "new-model-secret"}, nil
	}
	if _, issued, err := manager.prepareCreationReplacement(t.Context(), record, runtime); err == nil || len(issued) != 0 {
		t.Fatalf("model drift result: issued=%#v err=%v", issued, err)
	}
	if len(broker.issued) != 0 {
		t.Fatalf("leases issued before model identity validation: %#v", broker.issued)
	}
}

func TestPrepareCreationReplacementRevokesIssuedLeasesOnLateValidationFailure(t *testing.T) {
	t.Parallel()
	manager, record, runtime, broker := replacementFixture(t)
	record.FrozenLifecycleSpec.Bootstrap.Repository.BaseRevision = "invalid"
	if _, issued, err := manager.prepareCreationReplacement(t.Context(), record, runtime); err == nil || len(issued) != 0 {
		t.Fatalf("invalid frozen spec result: issued=%#v err=%v", issued, err)
	}
	if len(broker.issued) == 0 {
		t.Fatal("late validation failure did not exercise lease compensation")
	}
	for _, reference := range broker.issued {
		if _, err := broker.MemorySecretLeaseBroker.Exchange(t.Context(), reference, reference.Audience); !errors.Is(err, sandbox.ErrSecretLeaseRevoked) {
			t.Fatalf("lease %q exchange error = %v, want revoked", reference.LeaseID, err)
		}
	}
}

func TestPrepareCreationReplacementRevokesRunnerLeaseWhenModelLeaseFails(t *testing.T) {
	t.Parallel()
	manager, record, runtime, broker := replacementFixture(t)
	broker.failAt = 2
	if _, issued, err := manager.prepareCreationReplacement(t.Context(), record, runtime); err == nil || len(issued) != 0 {
		t.Fatalf("model lease failure: issued=%#v err=%v", issued, err)
	}
	if len(broker.issued) != 1 {
		t.Fatalf("successful lease issues = %#v, want runner only", broker.issued)
	}
	reference := broker.issued[0]
	if _, err := broker.MemorySecretLeaseBroker.Exchange(t.Context(), reference, reference.Audience); !errors.Is(err, sandbox.ErrSecretLeaseRevoked) {
		t.Fatalf("runner lease exchange error = %v, want revoked", err)
	}
}

func TestPrepareReplacementToolchainAllowsOnlyRunnerImageBindingChange(t *testing.T) {
	t.Parallel()
	newDigest := "sha256:" + strings.Repeat("b", 64)
	frozen := testToolchainLock()
	resolved := frozen
	resolved.Components = append([]toolchain.Component(nil), frozen.Components...)
	for index := range resolved.Components {
		resolved.Components[index].RunnerImageDigest = newDigest
	}
	manager := &Manager{resolveToolchain: func(context.Context, CreateRequest, gitconnector.ResolvedCredential, string, string, RuntimeSelection) (toolchain.Lock, error) {
		return resolved, nil
	}}
	runtime := RuntimeSelection{RunnerImage: "registry.example/runner@" + newDigest}
	got, err := manager.prepareReplacementToolchain(t.Context(), CreateRequest{Git: GitSelection{BaseRevision: frozen.RepositoryRevision}}, frozen, gitconnector.ResolvedCredential{}, "https://github.com/example/repo.git", runtime)
	if err != nil || !reflect.DeepEqual(got, resolved) {
		t.Fatalf("replacement toolchain = %#v, %v", got, err)
	}

	drifted := resolved
	drifted.PolicyRevision++
	manager.resolveToolchain = func(context.Context, CreateRequest, gitconnector.ResolvedCredential, string, string, RuntimeSelection) (toolchain.Lock, error) {
		return drifted, nil
	}
	if _, err := manager.prepareReplacementToolchain(t.Context(), CreateRequest{Git: GitSelection{BaseRevision: frozen.RepositoryRevision}}, frozen, gitconnector.ResolvedCredential{}, "https://github.com/example/repo.git", runtime); err == nil {
		t.Fatal("toolchain policy drift was accepted")
	}
}

func TestReplacementToolchainAcceptsPersistedEmptyFieldsButRejectsActivationDrift(t *testing.T) {
	t.Parallel()
	frozen := testToolchainLock()
	resolved := testToolchainLock()
	resolved.Inputs = []toolchain.Input{}
	for index := range resolved.Components {
		resolved.Components[index].Activation = map[string]string{}
	}
	manager := &Manager{resolveToolchain: func(context.Context, CreateRequest, gitconnector.ResolvedCredential, string, string, RuntimeSelection) (toolchain.Lock, error) {
		return resolved, nil
	}}
	runtime := RuntimeSelection{RunnerImage: "registry.example/runner@" + frozen.Components[0].RunnerImageDigest}
	if _, err := manager.prepareReplacementToolchain(t.Context(), CreateRequest{}, frozen, gitconnector.ResolvedCredential{}, "https://github.com/example/repo.git", runtime); err != nil {
		t.Fatalf("JSON-omitted empty fields changed frozen decisions: %v", err)
	}
	resolved.Components[0].Activation["JAVA_HOME"] = "/unapproved/jdk"
	if _, err := manager.prepareReplacementToolchain(t.Context(), CreateRequest{}, frozen, gitconnector.ResolvedCredential{}, "https://github.com/example/repo.git", runtime); err == nil {
		t.Fatal("real activation drift was accepted")
	}
	resolved.Components[0].Activation = nil
	resolved.Inputs = []toolchain.Input{{Path: "go.mod", SHA256: "sha256:" + strings.Repeat("c", 64)}}
	if _, err := manager.prepareReplacementToolchain(t.Context(), CreateRequest{}, frozen, gitconnector.ResolvedCredential{}, "https://github.com/example/repo.git", runtime); err == nil {
		t.Fatal("real repository input drift was accepted")
	}
}

func TestRawCapabilityLockReplaysFrozenArtifactMCPHeaders(t *testing.T) {
	t.Parallel()
	id := "public/jira"
	headerEnv := artifactMCPSecretEnvironment(id, "Authorization")
	frozen := sandbox.CapabilityLock{Version: sandbox.CapabilityLockVersion, RemoteMCP: []sandbox.RemoteMCPLock{{ID: id, ServerName: "jira", Version: "1.0.0", URL: "https://mcp.example", Transport: "streamable-http", ProxyPort: 18100, EndpointPath: "/mcp", HealthPath: "/healthz", Required: true, CredentialHeaders: map[string]string{"Authorization": headerEnv}, EgressProxyURL: "http://control-plane.internal:8082", EgressProxyTaskID: "task", EgressProxyTokenEnv: "FUSION_MCP_EGRESS_TOKEN"}}}
	binding := artifactruntime.Binding{Kind: "mcp", ID: id, Version: "1.0.0", TemplateVersion: "1.0.0"}
	payload := artifactruntime.Payload{EnvironmentID: "environment", Configurations: []artifactruntime.Configuration{{Binding: binding, SnapshotID: "snapshot", Digest: strings.Repeat("d", 64), Content: []byte(`{"mcpServers":{"jira":{"url":"https://mcp.example","headers":{"Authorization":"Bearer private"}}}}`)}}}
	raw, err := rawCapabilityLock(frozen, payload)
	if err != nil || len(raw.RemoteMCP[0].CredentialHeaders) != 0 {
		t.Fatalf("raw lock = %#v, %v", raw, err)
	}
	resolution := CapabilityResolution{Lock: raw, MCPSecrets: map[string]sandbox.SecretMaterial{id: {}}}
	if err := applyArtifactMCPConfiguration(payload, &resolution); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(resolution.Lock, frozen) || string(resolution.MCPSecrets[id][headerEnv]) != "Bearer private" {
		t.Fatalf("replayed MCP = %#v secrets=%#v", resolution.Lock, resolution.MCPSecrets)
	}
}

func TestUpdateReplacementArtifactChangesOnlyImageBinding(t *testing.T) {
	t.Parallel()
	artifact := sandboxcatalog.RuntimeArtifactRef{Kind: sandboxcatalog.ArtifactOCIImage, Reference: "registry.example/old", Digest: "sha256:" + strings.Repeat("a", 64), Platform: "linux/arm64"}
	if err := updateReplacementArtifact(&artifact, "registry.example/new@sha256:"+strings.Repeat("b", 64)); err != nil {
		t.Fatal(err)
	}
	if artifact.Reference != "registry.example/new" || artifact.Digest != "sha256:"+strings.Repeat("b", 64) || artifact.Kind != sandboxcatalog.ArtifactOCIImage || artifact.Platform != "linux/arm64" {
		t.Fatalf("updated artifact = %#v", artifact)
	}
}

type recordingReplacementBroker struct {
	*sandbox.MemorySecretLeaseBroker
	issued []sandbox.SecretLeaseRef
	calls  int
	failAt int
}

func (b *recordingReplacementBroker) Issue(ctx context.Context, audience string, ttl time.Duration, oneTime bool, material sandbox.SecretMaterial) (sandbox.SecretLeaseRef, error) {
	b.calls++
	if b.failAt > 0 && b.calls == b.failAt {
		return sandbox.SecretLeaseRef{}, errors.New("injected lease failure")
	}
	reference, err := b.MemorySecretLeaseBroker.Issue(ctx, audience, ttl, oneTime, material)
	if err == nil {
		b.issued = append(b.issued, reference)
	}
	return reference, err
}

func replacementFixture(t *testing.T) (*Manager, persistedRecord, RuntimeSelection, *recordingReplacementBroker) {
	t.Helper()
	now := time.Date(2026, 9, 13, 12, 0, 0, 0, time.UTC)
	broker := &recordingReplacementBroker{MemorySecretLeaseBroker: sandbox.NewMemorySecretLeaseBroker(func() time.Time { return now })}
	oldImage := "registry.example/runner@sha256:" + strings.Repeat("a", 64)
	newImage := "registry.example/runner@sha256:" + strings.Repeat("b", 64)
	runtime := RuntimeSelection{Revision: 2, RunnerImage: newImage, CPURequestMillis: 250, MemoryRequestMiB: 512, CPULimitMillis: 1000, MemoryLimitMiB: 1024, MaxRetentionSeconds: 3600}
	frozenRuntime := runtime
	frozenRuntime.Revision = 1
	frozenRuntime.RunnerImage = oldImage
	gitSelection := GitSelection{ConnectorID: "github", ConnectorRevision: 1, CredentialRevision: 1, Provider: string(gitconnector.ProviderGitHub), RepositoryAuthority: "github.com:443", BaseRevision: strings.Repeat("c", 40)}
	request := CreateRequest{TaskID: "task-replacement", WorkspaceID: "workspace-1", CreatedByUserID: "user-1", Repository: "SkyMythos-ai/fusion-harness", BaseBranch: "main", ModelRef: llmgateway.ModelRef{GatewayID: "gateway", Model: "coding"}, Runtime: frozenRuntime, Git: gitSelection, FrozenAt: now.Add(-time.Hour), Documents: []TaskDocument{{Kind: "markdown", Title: "Requirement", Source: "inline", Version: "1", Content: "frozen"}}}
	spec := sandbox.SandboxSpec{
		InstallationID: "fusion-local", SandboxID: "sandbox-old", TaskID: request.TaskID, WorkspaceID: request.WorkspaceID, RuntimeRevision: frozenRuntime.Revision, TemplateRef: "runner@1.0.0",
		Resources:        sandbox.ResourceRequirements{Requests: map[string]string{"cpu": "250m", "memory": "512Mi"}, Limits: map[string]string{"cpu": "1000m", "memory": "1024Mi"}},
		Bootstrap:        sandbox.BootstrapPlan{Runtime: sandbox.RuntimePlan{Image: oldImage}, Repository: sandbox.RepositoryPlan{URL: "https://github.com/SkyMythos-ai/fusion-harness.git", BaseBranch: request.BaseBranch, BaseRevision: gitSelection.BaseRevision}, Network: taskNetworkIntent(), Readiness: sandbox.Readiness{HTTPPath: "/healthz", Port: 8081, Timeout: time.Minute}},
		RequiredFeatures: []sandbox.Feature{sandbox.FeatureLifecycle, sandbox.FeatureBootstrap, sandbox.FeatureRunnerAccess, sandbox.FeatureSecretLease},
	}
	model := ModelSelection{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 1, Profile: "coding", ProviderID: "openai", ModelID: "gpt-5", Protocol: string(runnerv1.ModelProtocolOpenAIResponses), ContextWindowTokens: 100000, MaxOutputTokens: 16000}
	record := persistedRecord{TaskID: request.TaskID, WorkspaceID: request.WorkspaceID, SandboxID: spec.SandboxID, Request: request, Model: model, ModelBaseURL: "https://gateway.example/v1", GatewayAuthority: "gateway.example:443", FrozenLifecycleSpec: &spec, RuntimeGeneration: 1}
	manager := &Manager{
		resolveModel: func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
			return llmgateway.ResolvedModel{GatewayID: "gateway", GatewayRevision: 2, CredentialRevision: 2, Model: "coding", ProviderID: "openai", ModelID: "gpt-5", Protocol: runnerv1.ModelProtocolOpenAIResponses, ContextWindowTokens: 200000, MaxOutputTokens: 32000, BaseURL: "https://gateway.example/v1", Secret: "new-model-secret"}, nil
		},
		resolveGit: func(_ context.Context, _ string, _ string, frozen *gitconnector.Selection) (gitconnector.ResolvedCredential, error) {
			return gitconnector.ResolvedCredential{Selection: *frozen, Secret: "new-git-secret"}, nil
		},
		tokenKey: []byte("0123456789abcdef0123456789abcdef"), installationID: "fusion-local", templateRef: "runner@1.0.0", secretLeases: broker, secretLeaseTTL: 10 * time.Minute, readyTimeout: time.Minute, now: func() time.Time { return now },
	}
	return manager, record, runtime, broker
}
