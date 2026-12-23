package remotetask

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func TestManifestCompilerFreezesExecutionCapabilitiesInYAMLAndDigest(t *testing.T) {
	record := validV1PersistedRecord()
	snapshot := cloudCapabilitiesForRecord(t, record)
	record.Request.ExecutionCapabilities = snapshot
	record.Request.FrozenFlow = &flowplanner.Snapshot{ExecutionCapabilities: snapshot.Clone()}

	spec, err := frozenRunnerV1Spec(record, "")
	if err != nil {
		t.Fatal(err)
	}
	manifest := mustExecutionManifest(t, spec)
	if !reflect.DeepEqual(manifest.Spec.ExecutionCapabilities, snapshot) || !strings.Contains(string(spec.ManifestYAML), "executionCapabilities:") {
		t.Fatalf("execution capabilities missing from frozen manifest: %#v", manifest.Spec.ExecutionCapabilities)
	}
	snapshot.Profile.SupportedRuntimeIDs[0] = "tampered"
	if reflect.DeepEqual(manifest.Spec.ExecutionCapabilities, snapshot) {
		t.Fatal("manifest retained mutable capability slice")
	}

	legacy := validV1PersistedRecord()
	legacySpec, err := frozenRunnerV1Spec(legacy, "")
	if err != nil {
		t.Fatal(err)
	}
	if legacySpec.ManifestSHA256 == spec.ManifestSHA256 || mustExecutionManifest(t, legacySpec).Spec.ExecutionCapabilities != nil {
		t.Fatal("capability snapshot did not participate in YAML digest or old task compatibility failed")
	}
}

func TestManifestCompilerRejectsCapabilityDriftAndUnsupportedFeatures(t *testing.T) {
	record := validV1PersistedRecord()
	snapshot := cloudCapabilitiesForRecord(t, record)
	record.Request.ExecutionCapabilities = snapshot
	record.Request.FrozenFlow = &flowplanner.Snapshot{ExecutionCapabilities: snapshot.Clone()}

	t.Run("planner changed snapshot", func(t *testing.T) {
		changed := record
		changed.Request.FrozenFlow = &flowplanner.Snapshot{ExecutionCapabilities: snapshot.Clone()}
		changed.Request.FrozenFlow.ExecutionCapabilities.Profile.ID = "other"
		if _, err := buildExecutionManifest(changed); err == nil || !strings.Contains(err.Error(), "Flow and Task execution capabilities differ") {
			t.Fatalf("buildExecutionManifest error = %v", err)
		}
	})
	t.Run("resolved model changed", func(t *testing.T) {
		changed := record
		changed.Model.ModelID = "other"
		if _, err := buildExecutionManifest(changed); err == nil || !strings.Contains(err.Error(), "differ from resolved model") {
			t.Fatalf("buildExecutionManifest error = %v", err)
		}
	})
	t.Run("model protocol changed", func(t *testing.T) {
		changed := record
		changed.Model.Protocol = string(runnerv1.ModelProtocolAnthropicMessages)
		if _, err := buildExecutionManifest(changed); err == nil || !strings.Contains(err.Error(), "differ from resolved model") {
			t.Fatalf("buildExecutionManifest error = %v", err)
		}
	})
	t.Run("skills unavailable", func(t *testing.T) {
		changed := record
		denied := snapshot.Clone()
		denied.Features.Skills = executionmanifest.CapabilityUnsupported
		denied.Seal()
		changed.Request.ExecutionCapabilities = denied
		changed.Request.FrozenFlow = &flowplanner.Snapshot{ExecutionCapabilities: denied.Clone()}
		if _, err := buildExecutionManifest(changed); err == nil || !strings.Contains(err.Error(), "unsupported skills") {
			t.Fatalf("buildExecutionManifest error = %v", err)
		}
	})
}

func TestExecutionCapabilityRequestPersistsIndependentSnapshot(t *testing.T) {
	record := validV1PersistedRecord()
	snapshot := cloudCapabilitiesForRecord(t, record)
	record.Request.ExecutionCapabilities = snapshot
	encoded, err := json.Marshal(record.Request)
	if err != nil {
		t.Fatal(err)
	}
	var restored CreateRequest
	if err := json.Unmarshal(encoded, &restored); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(restored.ExecutionCapabilities, snapshot) {
		t.Fatalf("restored execution capabilities = %#v", restored.ExecutionCapabilities)
	}
}

func TestPlanningRetryKeepsPreviouslyFrozenCapabilityObservation(t *testing.T) {
	record := validV1PersistedRecord()
	planned := cloudCapabilitiesForRecord(t, record)
	current := planned.Clone()
	current.ObservedAt = current.ObservedAt.Add(time.Second)
	current.Seal()
	if err := validatePlanningCapabilities(current, planned); err != nil {
		t.Fatalf("same capability revision should reuse frozen plan: %v", err)
	}
	record.Request.FrozenFlow = &flowplanner.Snapshot{ExecutionCapabilities: planned.Clone()}
	record.Request.ExecutionCapabilities = planned.Clone()
	first, err := frozenRunnerV1Spec(record, "")
	if err != nil {
		t.Fatal(err)
	}
	record.Request.ExecutionCapabilities = current
	if _, err := buildExecutionManifest(record); err == nil {
		t.Fatal("fresh observation cannot replace the previously frozen plan")
	}
	record.Request.ExecutionCapabilities = planned.Clone()
	retry, err := frozenRunnerV1Spec(record, "")
	if err != nil || retry.ManifestSHA256 != first.ManifestSHA256 {
		t.Fatalf("retried manifest digest = %q, first = %q, error = %v", retry.ManifestSHA256, first.ManifestSHA256, err)
	}
}

func TestCreateTaskPipelineInjectsCapabilitiesAndRejectsPlannerOmission(t *testing.T) {
	var seen *executionmanifest.ExecutionCapabilitySnapshot
	manager := &Manager{
		now: time.Now, runnerImage: "runner:test", tokenKey: []byte("0123456789abcdef0123456789abcdef"),
		resolveModel: func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
			return llmgateway.ResolvedModel{GatewayID: "gateway-1", GatewayRevision: 1, CredentialRevision: 1, Model: "coding", ProviderID: "openai", ModelID: "gpt-5", Protocol: runnerv1.ModelProtocolOpenAIResponses, BaseURL: "https://gateway.example/v1"}, nil
		},
		planFlow: func(_ context.Context, request CreateRequest, _ string) (flowplanner.Snapshot, error) {
			seen = request.ExecutionCapabilities.Clone()
			return flowplanner.Snapshot{}, nil
		},
	}
	request := CreateRequest{IdempotencyKey: "planner-omits-capabilities", CreatedByUserID: "user-a", WorkspaceID: "workspace-a", Title: "Implement", Repository: "org/repo", BaseBranch: "main", FlowID: "generated", FlowVersion: "1", ModelRef: llmgateway.ModelRef{GatewayID: "gateway-1", Model: "coding"}, ExecutionCapabilities: &executionmanifest.ExecutionCapabilitySnapshot{TargetID: "untrusted"}}
	accepted := persistedRecord{TaskID: "task-capabilities", WorkspaceID: request.WorkspaceID, SandboxID: "sandbox-capabilities", Request: request}
	if _, err := manager.createTaskPipeline(t.Context(), nil, accepted); err == nil || !strings.Contains(err.Error(), "Planner changed or omitted frozen execution capabilities") {
		t.Fatalf("createTaskPipeline error = %v", err)
	}
	if seen == nil || seen.TargetID != "runner:test" || seen.Profile.ID != "coding" || seen.Profile.ModelID != "gpt-5" || seen.Profile.RuntimeID != "codex" || seen.Validate() != nil {
		t.Fatalf("Planner saw execution capabilities = %#v", seen)
	}
}

func cloudCapabilitiesForRecord(t *testing.T, record persistedRecord) *executionmanifest.ExecutionCapabilitySnapshot {
	t.Helper()
	manager := &Manager{now: time.Now}
	model := llmgateway.ResolvedModel{GatewayID: record.Model.GatewayID, GatewayRevision: record.Model.GatewayRevision, CredentialRevision: record.Model.CredentialRevision, Model: record.Model.Profile, ModelID: record.Model.ModelID, ProviderID: record.Model.ProviderID, Protocol: runnerv1.ModelProtocolOpenAIResponses}
	snapshot, err := manager.resolveExecutionCapabilities(t.Context(), record.Request, model, record.Request.Runtime, record.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}
