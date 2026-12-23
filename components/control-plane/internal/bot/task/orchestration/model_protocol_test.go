package remotetask

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func multiProtocolTaskModel() llmgateway.ResolvedModel {
	return llmgateway.ResolvedModel{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 1, Model: "coding", ProviderID: "openai", ModelID: "model", Protocol: runnerv1.ModelProtocolAnthropicMessages, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses, runnerv1.ModelProtocolAnthropicMessages}, ContextWindowTokens: 200000, MaxOutputTokens: 16000, RawBaseURL: "https://gateway.example/v1/messages", BaseURL: "https://gateway.example/v1"}
}

func protocolFlow(runtimeIDs ...string) *ExecutableFlow {
	flow := &ExecutableFlow{}
	for i, id := range runtimeIDs {
		flow.WorkNodes = append(flow.WorkNodes, ExecutableStage{ID: fmt.Sprintf("node-%d", i), Title: "Node", Outputs: []string{fmt.Sprintf("output-%d.md", i)}, AgentRuntime: executionmanifest.AgentRuntime{Name: id}})
	}
	return flow
}

// 同一模型的能力集合允许按实际 CLI 选协议；不能把多个 Stage 默默换成同一种 CLI。
func TestFreezeTaskProtocolUsesActualCLI(t *testing.T) {
	for _, tc := range []struct {
		name    string
		ids     []string
		want    runnerv1.ModelProtocol
		failure string
	}{
		{"codex", []string{"codex", "codex"}, runnerv1.ModelProtocolOpenAIResponses, ""},
		{"claude", []string{"claude"}, runnerv1.ModelProtocolAnthropicMessages, ""},
		{"deepseek", []string{"deepseek"}, runnerv1.ModelProtocolAnthropicMessages, ""},
		{"default pi", []string{""}, runnerv1.ModelProtocolAnthropicMessages, ""},
		{"heterogeneous", []string{"pi", "codex"}, runnerv1.ModelProtocolAnthropicMessages, ""},
		{"unknown", []string{"unknown"}, "", "no compatible"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model, err := freezeTaskModelProtocol(CreateRequest{ExecutableFlow: protocolFlow(tc.ids...)}, multiProtocolTaskModel())
			if tc.failure != "" {
				if err == nil || !strings.Contains(err.Error(), tc.failure) {
					t.Fatalf("error = %v", err)
				}
				return
			}
			if err != nil || model.Protocol != tc.want || model.BaseURL != llmgateway.RuntimeBaseURL(model.RawBaseURL, tc.want) {
				t.Fatalf("model=%#v error=%v", model, err)
			}
			record := validV1PersistedRecord()
			record.Model = modelSelection(model)
			record.ModelBaseURL = model.BaseURL
			record.Request.ExecutableFlow = protocolFlow(tc.ids...)
			manifest, err := buildExecutionManifest(record)
			if err != nil {
				t.Fatal(err)
			}
			for i, stage := range manifest.Spec.Flow.WorkNodes {
				wantID := tc.ids[i]
				if wantID == "" {
					wantID = "pi"
				}
				wantProtocol := runnerv1.ModelProtocolAnthropicMessages
				if wantID == "codex" {
					wantProtocol = runnerv1.ModelProtocolOpenAIResponses
				}
				if stage.Agent.Runtime.Name != wantID || stage.Agent.Model.Protocol != string(wantProtocol) {
					t.Fatalf("stage=%#v", stage.Agent)
				}
			}
		})
	}
}

func TestTaskCapabilitiesFreezeUnionAndStableRevision(t *testing.T) {
	model := multiProtocolTaskModel()
	runtime := RuntimeSelection{Revision: 1, RunnerImage: "runner:test"}
	snapshot, err := (&Manager{}).resolveExecutionCapabilities(t.Context(), CreateRequest{}, model, runtime, "task")
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Profile.RuntimeID != "pi" || !reflect.DeepEqual(snapshot.Profile.SupportedRuntimeIDs, []string{"codex", "deepseek"}) {
		t.Fatalf("profile=%#v", snapshot.Profile)
	}
	revision := CloudExecutionProfileRevision(model, runtime)
	model.Protocol = runnerv1.ModelProtocolOpenAIResponses
	model.SupportedProtocols = append(model.SupportedProtocols[1:], model.SupportedProtocols[0], model.SupportedProtocols[0])
	if CloudExecutionProfileRevision(model, runtime) != revision {
		t.Fatal("ordering, duplicates or selected protocol changed capability revision")
	}
	model.ContextWindowTokens = 0
	descriptor, _, ok := modelExecutionRuntimes(model)
	if !ok || descriptor.RuntimeID == "pi" {
		t.Fatal("missing Pi capacity blocked compatible explicit CLI")
	}
	if _, err := freezeTaskModelProtocol(CreateRequest{ExecutableFlow: protocolFlow("pi")}, model); err == nil {
		t.Fatal("Pi accepted missing capacity")
	}
	if _, err := freezeTaskModelProtocol(CreateRequest{ExecutableFlow: protocolFlow("codex")}, model); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyModelRefreshPreservesProtocolAndManifest(t *testing.T) {
	record := validV1PersistedRecord()
	before, err := frozenRunnerV1Spec(record, "")
	if err != nil {
		t.Fatal(err)
	}
	live := multiProtocolTaskModel()
	live.GatewayID = record.Model.GatewayID
	live.Model = record.Model.Profile
	live.ProviderID = record.Model.ProviderID
	live.ModelID = record.Model.ModelID
	live.GatewayRevision = record.Model.GatewayRevision
	live.CredentialRevision = record.Model.CredentialRevision
	refreshed := refreshedFrozenModel(record.Model, live)
	if refreshed.Protocol != runnerv1.ModelProtocolOpenAIResponses || refreshed.SupportedProtocols != nil {
		t.Fatalf("refreshed=%#v", refreshed)
	}
	record.Model = modelSelection(refreshed)
	after, err := frozenRunnerV1Spec(record, "")
	if err != nil || after.ManifestSHA256 != before.ManifestSHA256 {
		t.Fatalf("legacy digest changed: %v", err)
	}
}

func TestReplacementKeepsFrozenProtocolAfterCatalogChanges(t *testing.T) {
	manager, record, runtime, _ := replacementFixture(t)
	original := manager.resolveModel
	manager.resolveModel = func(ctx context.Context, user string, ref llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
		model, err := original(ctx, user, ref)
		model.Protocol = runnerv1.ModelProtocolAnthropicMessages
		model.SupportedProtocols = []runnerv1.ModelProtocol{model.Protocol}
		model.RawBaseURL = "https://gateway.example/v1/messages"
		return model, err
	}
	prepared, _, err := manager.prepareCreationReplacement(t.Context(), record, runtime)
	if err != nil {
		t.Fatal(err)
	}
	if prepared.Model.Protocol != record.Model.Protocol || prepared.Model.SupportedProtocols != nil || prepared.Model.ContextWindowTokens != record.Model.ContextWindowTokens || prepared.ModelBaseURL != llmgateway.RuntimeBaseURL("https://gateway.example/v1/messages", runnerv1.ModelProtocolOpenAIResponses) {
		t.Fatalf("prepared=%#v", prepared.Model)
	}
}

func TestModelSelectionCloneOwnsProtocolSlice(t *testing.T) {
	source := ModelSelection{SupportedProtocols: []string{"openai-responses"}}
	clone := cloneModelSelection(source)
	clone.SupportedProtocols[0] = "anthropic-messages"
	snapshot := taskcontract.Snapshot{Model: source}.Clone()
	snapshot.Model.SupportedProtocols[0] = "anthropic-messages"
	if source.SupportedProtocols[0] != "openai-responses" {
		t.Fatal("clone mutated frozen model")
	}
	legacy := newTaskModelCapabilities(llmgateway.ResolvedModel{Protocol: runnerv1.ModelProtocolAnthropicMessages})
	if !reflect.DeepEqual(legacy.SupportedProtocols, []runnerv1.ModelProtocol{runnerv1.ModelProtocolAnthropicMessages}) {
		t.Fatal(legacy.SupportedProtocols)
	}
	empty := multiProtocolTaskModel()
	empty.SupportedProtocols = []runnerv1.ModelProtocol{}
	if _, err := freezeTaskModelProtocol(CreateRequest{ExecutableFlow: protocolFlow("codex")}, empty); err == nil {
		t.Fatal("explicit empty capabilities accepted legacy protocol")
	}
}

func TestRestoreKeepsFrozenProtocolAfterCatalogChanges(t *testing.T) {
	manager, provider, _, _, _ := newRestoreTestManager(t)
	original := manager.resolveModel
	manager.resolveModel = func(ctx context.Context, user string, ref llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
		model, err := original(ctx, user, ref)
		model.Protocol = runnerv1.ModelProtocolAnthropicMessages
		model.SupportedProtocols = []runnerv1.ModelProtocol{model.Protocol}
		model.RawBaseURL = "http://gateway.example/v1/messages"
		model.ContextWindowTokens = 999999
		model.MaxOutputTokens = 99999
		return model, err
	}
	snapshot, err := manager.RestoreRuntime(t.Context(), RestoreTaskRequest{WorkspaceID: "workspace-1", TaskID: "task-restore", SnapshotID: "snapshot-ready", RequestedByUserID: "operator-1", IdempotencyKey: "legacy-protocol"})
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Model.Protocol != "openai-responses" || snapshot.Model.SupportedProtocols != nil || snapshot.Model.ContextWindowTokens != 100000 || snapshot.Model.MaxOutputTokens != 16000 {
		t.Fatalf("snapshot model=%#v", snapshot.Model)
	}
	if got := environmentValue(provider.created.Bootstrap.Runtime.Env, "FUSION_TASK_MODEL_PROTOCOL"); got != "openai-responses" {
		t.Fatalf("bootstrap protocol=%s", got)
	}
}

func TestCreateTaskRejectsIncompatibleCLIBeforeRuntimeSideEffects(t *testing.T) {
	model := multiProtocolTaskModel()
	model.SupportedProtocols = []runnerv1.ModelProtocol{runnerv1.ModelProtocolAnthropicMessages}
	manager := &Manager{now: time.Now, runnerImage: "runner:test", resolveModel: func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
		return model, nil
	}}
	request := CreateRequest{CreatedByUserID: "user", ExecutableFlow: protocolFlow("codex")}
	if _, err := manager.createTaskPipeline(t.Context(), nil, persistedRecord{TaskID: "task", Request: request}); err == nil || !strings.Contains(err.Error(), "freeze task model protocol") {
		t.Fatalf("error=%v", err)
	}
	model.SupportedProtocols = []runnerv1.ModelProtocol{}
	if _, _, ok := modelExecutionRuntimes(model); ok {
		t.Fatal("explicit empty capabilities exposed a CLI")
	}
	if _, err := freezeTaskModelProtocol(CreateRequest{}, model); err == nil {
		t.Fatal("missing Flow accepted")
	}
}
