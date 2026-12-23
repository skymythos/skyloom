package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

type dispatchModelFixture struct {
	selectableApplicationModels
	execution workspaceagent.ModelExecution
	err       error
}

func (f *dispatchModelFixture) SelectThreadModel(_ context.Context, ref *workspaceagent.ModelRef, runtime string) (workspaceagent.ModelRef, string, error) {
	if f.err != nil {
		return workspaceagent.ModelRef{}, "", f.err
	}
	if ref == nil {
		ref = &workspaceagent.ModelRef{GatewayID: f.execution.Model.GatewayID, Model: f.execution.Model.LogicalModel}
	}
	if runtime == "" {
		runtime = f.execution.RuntimeID
	}
	return *ref, runtime, nil
}

func TestProjectDispatchFreezesNewThreadModelAndRuntime(t *testing.T) {
	for _, runtime := range []string{"claude", "codex", "pi"} {
		t.Run(runtime, func(t *testing.T) {
			f, _, q := newDispatchFixture(t)
			q.ExistingThreadID = ""
			models := &dispatchModelFixture{execution: workspaceagent.ModelExecution{RuntimeID: runtime, Model: testModelLock}}
			(*f.app.ModelsPtrForTest()) = models
			first, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
			if err != nil || first.RuntimeID != runtime || first.ModelRef == nil || first.ModelRef.GatewayID != testModelLock.GatewayID || first.ModelRef.Model != testModelLock.LogicalModel {
				t.Fatalf("dispatch=%+v err=%v", first, err)
			}
			models.execution.RuntimeID = "deepseek"
			models.err = workspaceagent.ErrModelRuntimeUnavailable
			replay, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
			if err != nil || replay.RuntimeID != runtime || *replay.ModelRef != *first.ModelRef {
				t.Fatalf("replay=%+v err=%v", replay, err)
			}
		})
	}
}

func TestProjectDispatchSelectsRuntimeFromModelProtocols(t *testing.T) {
	for _, tc := range []struct {
		protocol runnerv1.ModelProtocol
		runtime  string
	}{
		{runnerv1.ModelProtocolAnthropicMessages, "pi"},
		{runnerv1.ModelProtocolOpenAIResponses, "codex"},
		{runnerv1.ModelProtocolOpenAIChatCompletions, "pi"},
	} {
		t.Run(tc.runtime, func(t *testing.T) {
			f, _, q := newDispatchFixture(t)
			q.ExistingThreadID = ""
			catalog := &fakePlatformAgentModels{resolved: llmgateway.ResolvedModel{
				GatewayID: "models", Model: "coding", ModelID: "coding-id", SupportedProtocols: []runnerv1.ModelProtocol{tc.protocol},
				ContextWindowTokens: 100000, MaxOutputTokens: 10000,
			}}
			catalog.available = []llmgateway.AvailableGateway{{ID: "models", Models: map[string]llmgateway.Model{"coding": {ModelID: "coding-id", SupportedProtocols: []runnerv1.ModelProtocol{tc.protocol}, ContextWindowTokens: 100000, MaxOutputTokens: 10000}}}}
			models, err := workspaceagent.NewPlatformModelResolver(catalog)
			if err != nil {
				t.Fatal(err)
			}
			(*f.app.ModelsPtrForTest()) = models
			op, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
			if err != nil || op.RuntimeID != tc.runtime || op.ModelRef == nil || op.ModelRef.Model != "coding" {
				t.Fatalf("dispatch=%+v err=%v", op, err)
			}
			if len(catalog.modelResolveRequests) != 0 {
				t.Fatal("dispatch resolved a personal credential")
			}
		})
	}
}

func TestProjectDispatchModelPreferenceAndExplicitOverride(t *testing.T) {
	for _, tc := range []struct {
		name, requested, want string
	}{
		{"model preference", "", "codex"},
		{"explicit override", "claude", "claude"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, _, q := newDispatchFixture(t)
			q.ExistingThreadID, q.RuntimeID = "", tc.requested
			catalog := &fakePlatformAgentModels{resolved: llmgateway.ResolvedModel{GatewayID: "models", Model: "coding"}}
			catalog.available = []llmgateway.AvailableGateway{{ID: "models", Models: map[string]llmgateway.Model{"coding": {
				ModelID: "coding-id", PreferredRuntimeID: "codex",
				SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolAnthropicMessages, runnerv1.ModelProtocolOpenAIResponses},
			}}}}
			models, err := workspaceagent.NewPlatformModelResolver(catalog)
			if err != nil {
				t.Fatal(err)
			}
			(*f.app.ModelsPtrForTest()) = models
			op, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
			if err != nil || op.RuntimeID != tc.want {
				t.Fatalf("dispatch=%+v err=%v", op, err)
			}
		})
	}
}

func TestProjectDispatchRejectsIncompatibleExplicitRuntime(t *testing.T) {
	f, _, q := newDispatchFixture(t)
	q.ExistingThreadID = ""
	q.RuntimeID = "claude"
	catalog := &fakePlatformAgentModels{resolved: llmgateway.ResolvedModel{
		GatewayID: "models", Model: "coding", ModelID: "coding-id",
		SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses},
	}}
	catalog.available = []llmgateway.AvailableGateway{{ID: "models", Models: map[string]llmgateway.Model{"coding": {ModelID: "coding-id", SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}}}}}
	models, err := workspaceagent.NewPlatformModelResolver(catalog)
	if err != nil {
		t.Fatal(err)
	}
	(*f.app.ModelsPtrForTest()) = models
	if _, err = f.app.DispatchProjectThread(t.Context(), f.principal, q); !errors.Is(err, workspaceagent.ErrModelRuntimeUnavailable) {
		t.Fatalf("incompatible runtime accepted: %v", err)
	}
}

func TestProjectDispatchRejectsMissingModelOrCapacity(t *testing.T) {
	for _, tc := range []struct {
		name     string
		models   map[string]llmgateway.Model
		expected error
	}{
		{"missing model", map[string]llmgateway.Model{}, workspaceagent.ErrNotFound},
		{"missing pi capacity", map[string]llmgateway.Model{"coding": {ModelID: "coding-id", SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIChatCompletions}}}, workspaceagent.ErrModelRuntimeUnavailable},
		{"invalid preference", map[string]llmgateway.Model{"coding": {ModelID: "coding-id", PreferredRuntimeID: "claude", SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}}}, workspaceagent.ErrModelRuntimeUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, _, q := newDispatchFixture(t)
			q.ExistingThreadID = ""
			catalog := &fakePlatformAgentModels{resolved: llmgateway.ResolvedModel{GatewayID: "models", Model: "coding"}, available: []llmgateway.AvailableGateway{{ID: "models", Models: tc.models}}}
			models, err := workspaceagent.NewPlatformModelResolver(catalog)
			if err != nil {
				t.Fatal(err)
			}
			(*f.app.ModelsPtrForTest()) = models
			if _, err = f.app.DispatchProjectThread(t.Context(), f.principal, q); !errors.Is(err, tc.expected) {
				t.Fatalf("error=%v, want %v", err, tc.expected)
			}
		})
	}
}

func TestProjectDispatchToolReportsModelRuntimeConflict(t *testing.T) {
	f, _, _ := newDispatchFixture(t)
	(*f.app.ModelsPtrForTest()) = &dispatchModelFixture{err: workspaceagent.ErrModelRuntimeUnavailable}
	raw, err := f.call(t, "project_thread_dispatch__v1", `{"workItemId":"new-work","operationRevision":1,"objective":"修复","acceptanceCriteria":["通过"],"runtimeId":"claude"}`, "model-conflict")
	var result map[string]string
	if err != nil || json.Unmarshal(raw, &result) != nil || result["status"] != "rejected" || result["code"] != "model_runtime_unavailable" {
		t.Fatalf("result=%s err=%v", raw, err)
	}
}

func TestProjectDispatchExplicitRuntimeAndModelFailure(t *testing.T) {
	f, _, q := newDispatchFixture(t)
	q.ExistingThreadID = ""
	q.RuntimeID = "claude"
	q.ModelRef = &api.ThreadModelRef{GatewayID: "gateway", Model: "model"}
	models := &dispatchModelFixture{execution: workspaceagent.ModelExecution{RuntimeID: "codex", Model: testModelLock}}
	(*f.app.ModelsPtrForTest()) = models
	op, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil || op.RuntimeID != "claude" || *op.ModelRef != *q.ModelRef {
		t.Fatalf("dispatch=%+v err=%v", op, err)
	}
	q.WorkItemID = "incompatible"
	models.err = workspaceagent.ErrModelRuntimeUnavailable
	if _, err = f.app.DispatchProjectThread(t.Context(), f.principal, q); !errors.Is(err, workspaceagent.ErrModelRuntimeUnavailable) {
		t.Fatalf("incompatible runtime: %v", err)
	}
}
