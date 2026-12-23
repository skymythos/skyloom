package remotetask

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/requirement"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

type frozenStartRunner struct {
	runnerport.Client
	request runnerport.StartExecutionRequest
}

func TestStartRunnerClassifiesLocalManifestRejection(t *testing.T) {
	record := validV1PersistedRecord()
	record.Request.FlowID = ""
	runner := &frozenStartRunner{}
	_, _, err := (&Manager{}).startRunner(t.Context(), runner, record, PublishConfig{}, "")
	if !errors.Is(err, runnerport.ErrExecutionManifestInvalid) || runner.request.Spec.ManifestSchema != "" {
		t.Fatalf("local rejection must be distinguishable from an uncertain RPC result: %v", err)
	}
}

func (runner *frozenStartRunner) StartExecution(_ context.Context, request runnerport.StartExecutionRequest) (runnerport.StartExecutionResult, error) {
	runner.request = request
	manifest, err := executionmanifest.DecodeStrict(request.Spec.ManifestYAML, request.Spec.ManifestSHA256)
	if err != nil {
		return runnerport.StartExecutionResult{}, err
	}
	return runnerport.StartExecutionResult{TaskID: manifest.Metadata.TaskID, ExecutionGeneration: 1}, nil
}

func TestFrozenRunnerV1SpecMapsControlPlaneDecisionsWithoutProto(t *testing.T) {
	record := validV1PersistedRecord()
	record.Request.FrozenAt = time.Date(2026, 8, 15, 4, 5, 6, 123456789, time.UTC)
	record.Model.Pricing = llmcost.Freeze("pricing-1", llmcost.Prices{Input: 1, Output: 2})
	record.Model.ContextWindowTokens = 262144
	record.Model.MaxOutputTokens = 16384
	record.Request.ProjectID = "project-1"
	record.Request.KnowledgeSnapshotID = "knowledge-1"
	record.Request.KnowledgeSnapshotSHA256 = "sha256:" + strings.Repeat("c", 64)
	record.Request.PersonalMemory = PersonalMemorySnapshot{SnapshotID: "memory-1", SHA256: strings.Repeat("d", 64), Summary: "Prefer small changes"}
	record.Request.ProjectMemory = ProjectMemorySnapshot{SnapshotID: "project-memory:task-1", SHA256: strings.Repeat("e", 64), UserID: "user-1", WorkspaceID: record.WorkspaceID, ProjectID: "project-1", Entries: []ProjectMemoryEntrySnapshot{{MemoryID: "project-rule", Revision: 2, Title: "发布", Content: "先验证"}}}
	record.Request.Documents = []TaskDocument{{Kind: "td", Title: "Design", Source: "inline", Version: "1", Content: "# TD"}}
	record.Request.WorkItems = []WorkItem{{Provider: "Jira", Key: "DAL-1", Title: "Runner V1", URI: "https://jira.example/DAL-1", Status: "open"}}
	record.Request.RequirementSnapshot = &requirement.Snapshot{Ref: requirement.Ref{SnapshotID: "task-1-requirements-123", SHA256: "sha256:" + strings.Repeat("e", 64)}, Documents: []requirement.Document{{ID: "prd", Role: "primary", Kind: "prd", Title: "Design", Source: "inline", Version: "1", MediaType: "text/markdown", Path: "01-prd.md", SHA256: "sha256:" + strings.Repeat("f", 64), Size: 4}}}

	spec, err := frozenRunnerV1Spec(record, "https://knowledge.example")
	if err != nil {
		t.Fatal(err)
	}
	manifest := mustExecutionManifest(t, spec)
	generatedAt, err := time.Parse(time.RFC3339Nano, manifest.Metadata.GeneratedAt)
	if err != nil || !generatedAt.Equal(spec.FrozenAt) || spec.FrozenAt.Nanosecond() != 123000000 {
		t.Fatalf("Manifest/envelope frozen time mismatch: generatedAt=%q frozenAt=%s err=%v", manifest.Metadata.GeneratedAt, spec.FrozenAt, err)
	}
	if manifest.Metadata.TaskID != record.TaskID || manifest.Spec.Flow.WorkNodes[0].Agent.Model.Gateway.Address != record.ModelBaseURL || manifest.Spec.Flow.WorkNodes[0].Agent.Model.Protocol != "openai-responses" || manifest.Spec.Flow.WorkNodes[0].Agent.Model.ContextWindowTokens != 262144 || manifest.Spec.Flow.WorkNodes[0].Agent.Model.MaxOutputTokens != 16384 || manifest.Spec.Task.Repository.BaseBranch != record.Request.BaseBranch {
		t.Fatalf("incomplete frozen Manifest: %#v", manifest)
	}
	if manifest.Spec.Task.Requirement.Snapshot == nil || manifest.Spec.Task.Requirement.Snapshot.SnapshotID != record.Request.RequirementSnapshot.Ref.SnapshotID || len(manifest.Spec.Task.Requirement.Snapshot.Documents) != 1 {
		t.Fatalf("requirement snapshot was not compiled: %#v", manifest.Spec.Task.Requirement)
	}
	if manifest.Spec.Task.PersonalMemory.SnapshotID != "memory-1" || manifest.Spec.Task.PersonalMemory.SHA256 != strings.Repeat("d", 64) || manifest.Spec.Task.PersonalMemory.Summary != "Prefer small changes" {
		t.Fatalf("Personal Memory snapshot was not compiled: %#v", manifest.Spec.Task.PersonalMemory)
	}
	if manifest.Spec.Task.ProjectMemory.ProjectID != "project-1" || manifest.Spec.Task.ProjectMemory.UserID != "user-1" || len(manifest.Spec.Task.ProjectMemory.Entries) != 1 || manifest.Spec.Task.ProjectMemory.Entries[0].Content != "先验证" {
		t.Fatalf("Project Memory snapshot was not compiled: %#v", manifest.Spec.Task.ProjectMemory)
	}
	if len(manifest.Spec.Flow.WorkNodes) != 4 || !manifest.Spec.Flow.WorkNodes[1].PromoteChanges || manifest.Spec.Flow.WorkNodes[1].AttemptBudget.Timeout != "PT45M" || manifest.Spec.Flow.WorkNodes[1].Outputs[0].Path != "change.md" {
		t.Fatalf("code worknode lost execution semantics: %#v", manifest.Spec.Flow.WorkNodes)
	}
	if manifest.Spec.Task.Sandbox.Services.CodeServer.Port != 13337 || manifest.Spec.Task.Sandbox.Services.Terminal.Port != 17681 || len(manifest.Spec.Flow.WorkNodes[0].Skills) != 1 || manifest.Spec.Flow.WorkNodes[0].Skills[0].Name != "codegraph-navigator" || manifest.Spec.Flow.WorkNodes[0].Skills[0].Version != "1.5.0" {
		t.Fatalf("Sandbox services or frozen WorkNode Skills were not preserved: %#v", manifest)
	}
	if spec.SpecDigest != "" || spec.ManifestSHA256 == "" || len(spec.ManifestYAML) == 0 {
		t.Fatalf("transport-neutral builder injected Proto canonical digest: %#v", spec)
	}
	if strings.Contains(string(spec.ManifestYAML), "# TD") || strings.Contains(string(spec.ManifestYAML), record.Request.Git.BaseRevision) {
		t.Fatalf("Manifest contains inline requirement content or resolved Git commit: %s", spec.ManifestYAML)
	}
}

func TestManifestStageCapabilitiesRoutesRemoteMCPThroughLocalCredentialBoundary(t *testing.T) {
	record := persistedRecord{CapabilityLock: sandbox.CapabilityLock{
		RemoteMCP:     []sandbox.RemoteMCPLock{{ID: "public/jira", ServerName: "jira", Version: "1.0.0", URL: "https://secret.example/mcp", Transport: "streamable-http", ProxyPort: 18100, EndpointPath: "/mcp", CredentialHeaders: map[string]string{"Authorization": "JIRA_SECRET"}}},
		StageProfiles: []sandbox.StageCapabilityProfile{{WorkNodeID: "code", MCP: []string{"public/jira"}}},
	}}
	_, servers := manifestStageCapabilities(record, "code")
	if len(servers) != 1 || servers[0].Address != "http://127.0.0.1:18100/mcp" || len(servers[0].Headers) != 0 {
		t.Fatalf("remote MCP escaped localhost credential boundary: %#v", servers)
	}
}

func TestApplyKnowledgeQualityHooksAddsMissingPolicyHooksWithoutReplacingPinnedHook(t *testing.T) {
	pinned := executionmanifest.RuntimeHook{Name: "knowledge-quality", Version: "1.0.0", Phase: "worknode.complete", Enabled: true, FailurePolicy: "continue", Timeout: "PT1S"}
	flow := ExecutableFlow{WorkNodes: []ExecutableStage{{ID: "implement", Hooks: []executionmanifest.RuntimeHook{pinned}}, {ID: "review"}}}
	defaults := []executionmanifest.RuntimeHook{pinned, {Name: "knowledge-quality", Version: "1.0.0", Phase: "worknode.error", Enabled: true, FailurePolicy: "continue", Timeout: "PT1S"}}
	applyKnowledgeQualityHooks(&flow, defaults)
	if len(flow.WorkNodes[0].Hooks) != 2 || len(flow.WorkNodes[1].Hooks) != 2 || flow.WorkNodes[0].Hooks[0].Name != pinned.Name || flow.WorkNodes[0].Hooks[0].Phase != pinned.Phase {
		t.Fatalf("frozen hooks = %#v", flow.WorkNodes)
	}
}

func TestManifestStageCapabilitiesUsesOnlyFrozenStageSkillReferences(t *testing.T) {
	record := persistedRecord{CapabilityLock: sandbox.CapabilityLock{
		Skills: []sandbox.SkillBundleLock{
			{ID: "workspace/recall", SkillName: "recall", Version: "2.4.1"},
			{ID: "public/architecture", SkillName: "architecture", Version: "3.0.0"},
			{ID: "self/unselected", SkillName: "unselected", Version: "1.0.0"},
		},
		StageProfiles: []sandbox.StageCapabilityProfile{{WorkNodeID: "design", Skills: []string{"workspace/recall", "public/architecture"}}},
	}}

	skills, servers := manifestStageCapabilities(record, "design")
	if len(servers) != 0 {
		t.Fatalf("MCP Servers = %#v, want none", servers)
	}
	want := []executionmanifest.VersionReference{{Name: "recall", Version: "2.4.1"}, {Name: "architecture", Version: "3.0.0"}}
	if len(skills) != len(want) {
		t.Fatalf("Skills = %#v, want %#v", skills, want)
	}
	for index := range want {
		if skills[index] != want[index] {
			t.Fatalf("Skills[%d] = %#v, want %#v", index, skills[index], want[index])
		}
	}
}

func TestFrozenRequirementSnapshotDigestUsesManifestDocumentCanonicalForm(t *testing.T) {
	store, err := requirement.NewFilesystemStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := requirement.NewResolver(store, nil).Freeze(t.Context(), requirement.Request{TaskID: "task-digest", Sources: []requirement.SourceIntent{{ID: "prd", Role: requirement.RolePrimary, Kind: "prd", Title: "PRD", Source: "inline", Version: "v1", Content: "# Requirement"}}})
	if err != nil {
		t.Fatal(err)
	}
	record := validV1PersistedRecord()
	record.Request.RequirementSnapshot = &snapshot
	spec, err := frozenRunnerV1Spec(record, "")
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := executionmanifest.DecodeStrict(spec.ManifestYAML, spec.ManifestSHA256)
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := json.Marshal(manifest.Spec.Task.Requirement.Snapshot.Documents)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(canonical)
	if got := "sha256:" + hex.EncodeToString(sum[:]); got != snapshot.Ref.SHA256 || manifest.Spec.Task.Requirement.Snapshot.SHA256 != snapshot.Ref.SHA256 {
		t.Fatalf("manifest requirement digest = %q, snapshot digest = %q", got, snapshot.Ref.SHA256)
	}
}

func TestManifestCompilerPreservesFlowPolicyAndStageAdvancedProfile(t *testing.T) {
	record := validV1PersistedRecord()
	record.Request.FrozenFlow = &flowplanner.Snapshot{Policy: executionmanifest.FlowPolicy{Recovery: executionmanifest.RecoveryPolicy{MaxAttemptsPerStage: 7, MaxRetriesPerAttempt: 3, MaxReworksPerTarget: 2, MaxTotalReworks: 4, MaxGateRepairsPerAttempt: 1}, Failure: executionmanifest.FailurePolicy{BlockDependentStages: true, ContinueIndependentBranches: true}}}
	record.Request.ExecutableFlow = &ExecutableFlow{WorkNodes: []ExecutableStage{{
		ID: "code", Title: "Code", Prompt: "Implement", Outputs: []string{"change.md"}, OutputContracts: map[string]flowspec.ArtifactContract{"change.md": {MediaType: "application/json", SchemaRef: "fusion.backend-tdd/change-set/v1", SchemaDigest: strings.Repeat("a", 64), GateKind: "change-set", Required: true}}, Timeout: time.Hour,
		CompletionApproval: &flowspec.CompletionApproval{Artifact: "change.md", Timeout: "PT24H", OnTimeout: "fail-task"},
		AgentRuntime:       executionmanifest.AgentRuntime{Name: "codex", Version: "1.0.0", Profile: executionmanifest.VersionReference{Name: "coding", Version: "2.0.0"}, Adapter: executionmanifest.VersionReference{Name: "codex-adapter", Version: "1.0.0"}, Resolution: executionmanifest.RuntimeResolution{ResolvedBy: "control-plane", Mapping: "codex", MappingRevision: "4", ModelKey: "openai/gpt-5-codex"}, Settings: executionmanifest.RuntimeSettings{SessionMode: "persistent-per-task", SubagentsEnabled: true}},
		Hooks:              []executionmanifest.RuntimeHook{{Name: "knowledge-quality", Version: "1.0.0", Phase: "worknode.complete", Enabled: true, FailurePolicy: "continue", Timeout: "PT1S"}},
		Subagents:          []executionmanifest.Subagent{{Name: "reviewer", Model: executionmanifest.Inheritance{InheritFrom: "stage"}, Runtime: executionmanifest.Inheritance{InheritFrom: "stage"}, Prompt: "Review", Skills: []executionmanifest.VersionReference{{Name: "code-review", Version: "1.0.0"}}}},
		AttemptBudget:      executionmanifest.AttemptBudget{Timeout: "PT1H", MaxTurns: 50, MaxTokens: 100000},
		Interaction:        executionmanifest.Interaction{Questions: executionmanifest.InteractionPolicy{Enabled: true, Timeout: "PT1H", OnTimeout: "fail-worknode"}, Approval: executionmanifest.InteractionPolicy{Enabled: true, Timeout: "PT2H", OnTimeout: "fail-task"}},
		Environment:        []executionmanifest.EnvironmentVariable{{Name: "CI", Value: "true"}}, Caches: []executionmanifest.VersionReference{{Name: "maven", Version: "v1"}},
	}}}

	spec, err := frozenRunnerV1Spec(record, "")
	if err != nil {
		t.Fatal(err)
	}
	manifest := mustExecutionManifest(t, spec)
	worknode := manifest.Spec.Flow.WorkNodes[0]
	if manifest.Spec.Flow.Policy.Recovery.MaxAttemptsPerStage != 7 || worknode.Agent.Runtime.Name != "codex" || len(worknode.Agent.Hooks) != 1 || len(worknode.Subagents) != 1 || worknode.AttemptBudget.MaxTurns != 50 || len(worknode.Environment) != 1 || len(worknode.Caches) != 1 || worknode.Outputs[0].MediaType != "application/json" || worknode.Outputs[0].SchemaRef != "fusion.backend-tdd/change-set/v1" || worknode.Outputs[0].SchemaDigest != strings.Repeat("a", 64) || worknode.Outputs[0].GateKind != "change-set" || worknode.CompletionApproval == nil || worknode.CompletionApproval.Artifact != "change.md" {
		t.Fatalf("advanced Flow/WorkNode profile was not frozen exactly: %#v / %#v", manifest.Spec.Flow.Policy, worknode)
	}
}

func TestStageAgentSnapshotProjectsPromptAndNonSecretSubagents(t *testing.T) {
	worknode := executionmanifest.Stage{
		Prompt:    "Implement the approved design.",
		Agent:     executionmanifest.Agent{Model: executionmanifest.Model{Provider: "openai", Name: "gpt-5.3-codex"}, Runtime: executionmanifest.AgentRuntime{Name: "codex", Version: "0.147.0", Adapter: executionmanifest.VersionReference{Name: "codex-acp", Version: "1.2.0"}}},
		Subagents: []executionmanifest.Subagent{{Name: "reviewer", Description: "Independent review", Prompt: "Review the patch.", Model: executionmanifest.Inheritance{InheritFrom: "stage"}, Runtime: executionmanifest.Inheritance{InheritFrom: "stage"}, Skills: []executionmanifest.VersionReference{{Name: "code-review", Version: "2.0.0"}}, MCPServers: []string{"github"}}},
	}

	snapshot := stageAgentSnapshot(worknode)
	if snapshot.Prompt != worknode.Prompt || len(snapshot.Subagents) != 1 {
		t.Fatalf("agent prompt/subagents = %#v", snapshot)
	}
	subagent := snapshot.Subagents[0]
	if subagent.Name != "reviewer" || subagent.ModelInheritFrom != "stage" || subagent.RuntimeInheritFrom != "stage" || len(subagent.Skills) != 1 || subagent.Skills[0].Name != "code-review" || len(subagent.MCP) != 1 || subagent.MCP[0] != "github" {
		t.Fatalf("subagent projection = %#v", subagent)
	}
}

func TestManifestCompilerResolvesOptionalCompletionApprovalFromFrozenInput(t *testing.T) {
	record := validV1PersistedRecord()
	record.Request.ExecutableFlow = &ExecutableFlow{WorkNodes: []ExecutableStage{{
		ID: "design", Title: "Design", Prompt: "Design", Outputs: []string{"design.json"},
		CompletionApproval: &flowspec.CompletionApproval{Artifact: "design.json", Timeout: "PT24H", OnTimeout: "fail-task", EnabledWhenInput: "design_approval"},
	}}}

	spec, err := frozenRunnerV1Spec(record, "")
	if err != nil {
		t.Fatal(err)
	}
	if approval := mustExecutionManifest(t, spec).Spec.Flow.WorkNodes[0].CompletionApproval; approval != nil {
		t.Fatalf("default completion approval = %#v, want nil", approval)
	}

	record.Request.FlowInputs = map[string]string{"design_approval": "true"}
	spec, err = frozenRunnerV1Spec(record, "")
	if err != nil {
		t.Fatal(err)
	}
	approval := mustExecutionManifest(t, spec).Spec.Flow.WorkNodes[0].CompletionApproval
	if approval == nil || approval.Artifact != "design.json" || approval.Timeout != "PT24H" || approval.OnTimeout != "fail-task" {
		t.Fatalf("enabled completion approval = %#v", approval)
	}
}

func TestManifestCompilerRejectsExplicitRuntimeModelProtocolMismatch(t *testing.T) {
	record := validV1PersistedRecord()
	record.Request.ExecutableFlow = &ExecutableFlow{WorkNodes: []ExecutableStage{{
		ID: "conversation", Title: "Conversation", Outputs: []string{"result.md"},
		AgentRuntime: executionmanifest.AgentRuntime{Name: "claude"},
	}}}

	_, err := frozenRunnerV1Spec(record, "")
	if err == nil || !strings.Contains(err.Error(), `Agent Runtime "claude" is incompatible with model protocol "openai-responses"`) {
		t.Fatalf("error = %v", err)
	}
}

func TestManifestCompilerPreservesExplicitClaudeRuntimeWithAnthropicProtocol(t *testing.T) {
	record := validV1PersistedRecord()
	record.Model.ProviderID = "deepseek"
	record.Model.Protocol = "anthropic-messages"
	record.Request.ExecutableFlow = &ExecutableFlow{WorkNodes: []ExecutableStage{{
		ID: "conversation", Title: "Conversation", Outputs: []string{"result.md"},
		AgentRuntime: executionmanifest.AgentRuntime{Name: "claude"},
	}}}

	spec, err := frozenRunnerV1Spec(record, "")
	if err != nil {
		t.Fatal(err)
	}
	worknode := mustExecutionManifest(t, spec).Spec.Flow.WorkNodes[0]
	if worknode.Agent.Runtime.Name != "claude" || worknode.Agent.Model.Protocol != "anthropic-messages" {
		t.Fatalf("worknode = %#v", worknode)
	}
}

func TestManifestCompilerPreservesPiRuntimeWithChatProtocol(t *testing.T) {
	record := validV1PersistedRecord()
	record.Model.Protocol = "openai-chat-completions"
	record.Request.ExecutableFlow = &ExecutableFlow{WorkNodes: []ExecutableStage{{
		ID: "conversation", Title: "Conversation", Outputs: []string{"result.md"},
		AgentRuntime: executionmanifest.AgentRuntime{Name: "pi"},
	}}}
	spec, err := frozenRunnerV1Spec(record, "")
	if err != nil {
		t.Fatal(err)
	}
	worknode := mustExecutionManifest(t, spec).Spec.Flow.WorkNodes[0]
	if worknode.Agent.Runtime.Name != "pi" || worknode.Agent.Model.Protocol != "openai-chat-completions" {
		t.Fatalf("worknode = %#v", worknode)
	}
}

func TestStartRunnerUsesRunnerPortWithoutLeakingBootstrapIntoSpec(t *testing.T) {
	record := validV1PersistedRecord()
	runner := &frozenStartRunner{}
	publish := PublishConfig{GitToken: "git-secret", ProxyToken: "proxy-secret"}
	manager := &Manager{knowledgeBaseURL: "https://knowledge.example"}

	taskID, generation, err := manager.startRunner(t.Context(), runner, record, publish, "task-model-secret")
	if err != nil {
		t.Fatal(err)
	}
	if taskID != record.TaskID || generation != 1 || runner.request.IdempotencyKey != "start:"+record.TaskID || runner.request.Publish.GitToken != publish.GitToken {
		t.Fatalf("start result = %q/%d request=%#v", taskID, generation, runner.request)
	}
	if strings.Contains(string(runner.request.Spec.ManifestYAML), publish.GitToken) || strings.Contains(string(runner.request.Spec.ManifestYAML), publish.ProxyToken) {
		t.Fatalf("frozen spec contains bootstrap credentials: %#v", runner.request.Spec)
	}
	if runner.request.ModelAPIKey != "" {
		t.Fatal("model key must not be passed to a remote runner")
	}
}

func TestManagedTaskRunnerUsesOwnerModelCredential(t *testing.T) {
	record := validV1PersistedRecord()
	record.Request.CreatedByUserID = "task-owner"
	record.GatewayAuthority = "gateway.example:443"
	runner := &frozenStartRunner{}
	manager := &Manager{
		usesInProcessRunner: func(sandbox.Handle, sandbox.RunnerAccess) bool { return true },
		resolveModel: func(_ context.Context, owner string, ref llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
			if owner != record.Request.CreatedByUserID || ref != record.Request.ModelRef {
				t.Fatalf("unexpected credential scope %q: %+v", owner, ref)
			}
			return llmgateway.ResolvedModel{
				GatewayID: record.Model.GatewayID, ProviderID: record.Model.ProviderID, ModelID: record.Model.ModelID,
				Model: record.Model.Profile, BaseURL: record.ModelBaseURL, Secret: "owner-secret",
			}, nil
		},
	}
	for _, key := range []string{"task-model-secret", ""} {
		if _, _, err := manager.startRunner(t.Context(), runner, record, PublishConfig{}, key); err != nil {
			t.Fatal(err)
		}
		expected := key
		if expected == "" {
			expected = "owner-secret"
		}
		encoded, err := json.Marshal(runner.request)
		if err != nil || runner.request.ModelAPIKey != expected || strings.Contains(string(encoded), expected) || bytes.Contains(runner.request.Spec.ManifestYAML, []byte(expected)) {
			t.Fatalf("managed invocation failed to isolate the model credential, err=%v", err)
		}
	}
}

func mustExecutionManifest(t *testing.T, spec runnerport.FrozenExecutionSpec) executionmanifest.Manifest {
	t.Helper()
	manifest, err := executionmanifest.DecodeStrict(spec.ManifestYAML, spec.ManifestSHA256)
	if err != nil {
		t.Fatal(err)
	}
	return manifest
}

func validV1PersistedRecord() persistedRecord {
	commit := strings.Repeat("a", 40)
	return persistedRecord{
		TaskID: "task-1", WorkspaceID: "workspace-1", ModelBaseURL: "https://gateway.example/v1",
		CapabilityLock: sandbox.CapabilityLock{Version: sandbox.CapabilityLockVersion, Skills: []sandbox.SkillBundleLock{{ID: "public/codegraph-navigator", SkillName: "codegraph-navigator", Version: "1.5.0"}}, StageProfiles: []sandbox.StageCapabilityProfile{{WorkNodeID: "understand", Skills: []string{"public/codegraph-navigator"}}, {WorkNodeID: "code", Skills: []string{"public/codegraph-navigator"}}, {WorkNodeID: "review", Skills: []string{"public/codegraph-navigator"}}, {WorkNodeID: "deliver", Skills: []string{"public/codegraph-navigator"}}}},
		Model:          ModelSelection{GatewayID: "gateway-1", GatewayRevision: 2, CredentialRevision: 3, Profile: "coding", ProviderID: "openai", ModelID: "gpt-5-codex"},
		Request: CreateRequest{
			TaskID: "task-1", WorkspaceID: "workspace-1", CreatedByUserID: "user-1", Title: "Implement V1",
			FlowID: "feature-delivery", FlowVersion: "1.4.2", Repository: "https://github.com/SkyMythos-ai/fusion-harness.git", BaseBranch: "main", FrozenAt: time.Now().UTC(),
			ExecutableFlow: testExecutableFlow(),
			ModelRef:       llmgateway.ModelRef{GatewayID: "gateway-1", Model: "coding"},
			Git:            GitSelection{ConnectorID: "git-1", ConnectorRevision: 4, CredentialRevision: 5, Provider: "github", RepositoryAuthority: "github.com:443", BaseRevision: commit},
			Runtime:        RuntimeSelection{Revision: 1, RunnerImage: "runner:test", CPURequestMillis: 100, MemoryRequestMiB: 128, CPULimitMillis: 200, MemoryLimitMiB: 256},
		},
	}
}

func testExecutableFlow() *ExecutableFlow {
	return &ExecutableFlow{WorkNodes: []ExecutableStage{
		{ID: "understand", Title: "理解需求", Inputs: []string{"task.objective", "task.documents", "task.workItems"}, Outputs: []string{"requirements.md"}, Timeout: 45 * time.Minute},
		{ID: "code", Title: "实现代码", DependsOn: []string{"understand"}, Inputs: []string{"requirements.md"}, Outputs: []string{"change.md"}, PromoteChanges: true, Timeout: 45 * time.Minute},
		{ID: "review", Title: "独立审查", DependsOn: []string{"code"}, Inputs: []string{"requirements.md", "change.md"}, Outputs: []string{"review.md"}, Timeout: 45 * time.Minute},
		{ID: "deliver", Title: "整理交付", DependsOn: []string{"code", "review"}, Inputs: []string{"change.md", "review.md"}, Outputs: []string{"delivery.md"}, Timeout: 45 * time.Minute},
	}}
}

func TestDefaultRunnerAccessDialerUsesNativeRunnerPort(t *testing.T) {
	manager, err := New(t.Context(), Config{AuthorizeCreation: allowTaskCreationForTest, ModelPolicies: allowTaskModelsForTest{},
		Provider: &fakeProvider{}, ResolveModel: func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
			return llmgateway.ResolvedModel{}, nil
		},
		ResolveGit: testGitResolver, RunnerTokenKey: []byte("0123456789abcdef0123456789abcdef"), Repository: newMemoryRecordRepository(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	for _, access := range []sandbox.RunnerAccess{
		{Mode: sandbox.RunnerAccessDirect, Endpoint: "http://127.0.0.1:65535", Generation: 1},
		{Mode: sandbox.RunnerAccessRelay, Endpoint: "https://relay.example", RouteID: "route-1", Generation: 1},
	} {
		runner, dialErr := manager.dialRunnerAccess(access, "runner-token")
		if dialErr != nil || runner == nil {
			t.Fatalf("dial %s = %T, %v", access.Mode, runner, dialErr)
		}
		closeRunner(runner)
	}
}

func TestHydrateRunnerSnapshotJoinsControlPlaneIdentityWithExecutionProjection(t *testing.T) {
	record := validV1PersistedRecord()
	base := initialSnapshot(record)
	if len(base.WorkNodes) == 0 || base.WorkNodes[0].Agent.Runtime.ID != "codex" || base.WorkNodes[0].Agent.Runtime.Driver != "acp" || base.WorkNodes[0].Agent.Model.ProviderID != "openai" || base.WorkNodes[0].Agent.Model.ModelID != "gpt-5-codex" {
		t.Fatalf("frozen WorkNode Agent configuration was not projected: %#v", base.WorkNodes)
	}
	if base.WorkNodes[0].Agent.Runtime.Adapter != "@agentclientprotocol/codex-acp" || base.WorkNodes[0].Agent.Runtime.ProtocolVersion != 1 {
		t.Fatalf("frozen Codex adapter identity = %#v", base.WorkNodes[0].Agent.Runtime)
	}
	if len(base.WorkNodes[0].Agent.Skills) != 1 || base.WorkNodes[0].Agent.Skills[0].Name != "codegraph-navigator" || base.WorkNodes[0].Agent.Skills[0].Version != "1.5.0" {
		t.Fatalf("frozen WorkNode capabilities = %#v", base.WorkNodes[0].Agent.Skills)
	}
	execution := TaskSnapshot{
		TaskID: record.TaskID, WorkspaceID: record.WorkspaceID, Status: TaskCompleted,
		RuntimeAvailable: true, RuntimeGeneration: 2, ExecutionGeneration: 3,
		WorkNodes: []StageSnapshot{{ID: "code", Status: StageCompleted, Attempt: 2, CodeRevision: "revision-2", Result: "Published PR", Artifacts: []ArtifactSnapshot{{Name: "change", Path: "change.md"}}}},
	}
	got := hydrateRunnerSnapshot(base, execution)
	if got.Title != record.Request.Title || got.Repository != record.Request.Repository || got.Model.GatewayID != record.Model.GatewayID || got.Context.FrozenAt != record.Request.FrozenAt {
		t.Fatalf("control-plane identity was not retained: %#v", got)
	}
	if got.Status != TaskCompleted || got.RuntimeGeneration != 2 || got.ExecutionGeneration != 3 || len(got.WorkNodes) != 1 || got.WorkNodes[0].Status != StageCompleted {
		t.Fatalf("execution projection was not applied: %#v", got)
	}
	if got.WorkNodes[0].CodeRevision != "revision-2" || got.WorkNodes[0].Result != "Published PR" {
		t.Fatalf("change identity was not retained: %#v", got.WorkNodes[0])
	}
	if got.WorkNodes[0].Agent.Runtime.ID != "codex" || got.WorkNodes[0].Agent.Model.ModelID != "gpt-5-codex" || len(got.WorkNodes[0].Agent.Skills) != 1 {
		t.Fatalf("frozen WorkNode Agent configuration was not retained: %#v", got.WorkNodes[0].Agent)
	}
}

func TestExecutionSnapshotPreservesAutomaticWorkNodePublication(t *testing.T) {
	got := executionSnapshot(runnerport.Execution{
		TaskID: "task-1", WorkspaceID: "workspace-1", Status: runnerport.ExecutionCompleted,
		MergeRequest: &runnerport.MergeRequest{Provider: "github", Branch: "fusion/task-1", URL: "https://github.example/acme/repo/pull/42", Number: 42},
		WorkNodes:    []runnerport.WorkNode{{ID: "code", Status: runnerport.StageCompleted, CodeRevision: "revision-2", Result: "Published PR"}},
	})
	if got.WorkNodes[0].CodeRevision != "revision-2" || got.WorkNodes[0].Result != "Published PR" {
		t.Fatalf("change identity was not converted: %#v", got.WorkNodes[0])
	}
	if got.MergeRequest == nil || got.MergeRequest.Provider != "github" || got.MergeRequest.Branch != "fusion/task-1" || got.MergeRequest.URL != "https://github.example/acme/repo/pull/42" || got.MergeRequest.Number != 42 {
		t.Fatalf("automatic WorkNode publication = %#v", got.MergeRequest)
	}
}

func TestFrozenRunnerSpecRepairsLegacyPlatformHookWithoutChangingCheckpoint(t *testing.T) {
	for _, timeout := range []string{"PT500MS", DefaultKnowledgeQualityHookTimeout, "PT2S"} {
		t.Run(timeout, func(t *testing.T) {
			record := validV1PersistedRecord()
			hook := executionmanifest.RuntimeHook{Name: "knowledge-quality", Version: "1.0.0", Phase: "worknode.complete", Enabled: true, FailurePolicy: "continue", Timeout: timeout}
			record.Request.ExecutableFlow.WorkNodes[0].Hooks = []executionmanifest.RuntimeHook{hook}
			spec, err := frozenRunnerV1Spec(record, "")
			if err != nil {
				t.Fatal(err)
			}
			manifest := mustExecutionManifest(t, spec)
			want := timeout
			if timeout == "PT500MS" {
				want = DefaultKnowledgeQualityHookTimeout
			}
			if got := manifest.Spec.Flow.WorkNodes[0].Agent.Hooks[0].Timeout; got != want {
				t.Fatalf("timeout = %q, want %q", got, want)
			}
			if got := record.Request.ExecutableFlow.WorkNodes[0].Hooks[0].Timeout; got != timeout {
				t.Fatalf("mutated checkpoint: %q", got)
			}
		})
	}
}
