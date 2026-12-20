package application

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	workflowmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/workflow"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

func TestFlowInputValidator(t *testing.T) {
	t.Parallel()
	if err := (flowInputValidator{flows: fakePublishedFlows{err: errPlanningFixture}}).validate(t.Context(), planningRequest("intelligent")); err != nil {
		t.Fatalf("intelligent Flow inputs error = %v", err)
	}
	if err := (flowInputValidator{flows: fakePublishedFlows{err: errPlanningFixture}}).validate(t.Context(), releaseRequest()); !errors.Is(err, errPlanningFixture) {
		t.Fatalf("lookup error = %v", err)
	}
	missing := releaseRequest()
	missing.FlowVersion = "9.9.9"
	definition, _ := releaseFixture()
	if err := (flowInputValidator{flows: fakePublishedFlows{definition: definition}}).validate(t.Context(), missing); !errors.Is(err, flowregistry.ErrNotFound) {
		t.Fatalf("missing release error = %v", err)
	}
	if err := (flowInputValidator{flows: fakePublishedFlows{definition: definition}}).validate(t.Context(), releaseRequest()); err != nil {
		t.Fatalf("release without inputs error = %v", err)
	}
}

type fakeWorkflowMemory struct {
	workflowmemory.Bridge
	err     error
	task    workflowmemory.FreezeTaskContextRequest
	project workflowmemory.FreezeProjectTaskContextRequest
}

func (f *fakeWorkflowMemory) FreezeTaskContext(_ context.Context, request workflowmemory.FreezeTaskContextRequest) (personalmemory.Snapshot, error) {
	f.task = request
	return personalmemory.Snapshot{ID: "personal-snapshot"}, f.err
}

func (f *fakeWorkflowMemory) FreezeProjectTaskContext(_ context.Context, request workflowmemory.FreezeProjectTaskContextRequest) (taskcontract.ProjectMemorySnapshot, error) {
	f.project = request
	return taskcontract.ProjectMemorySnapshot{SnapshotID: "project-snapshot"}, f.err
}

func TestTaskMemoryResolverFreezesCreatorMemory(t *testing.T) {
	t.Parallel()
	bridge := &fakeWorkflowMemory{}
	resolver := taskMemoryResolver{bridge: bridge}
	request := releaseRequest()
	request.Repository, request.ProjectID = "repo-a", "project-a"
	request.FlowInputs = map[string]string{"target": "prod"}
	personal, err := resolver.personal(creatorContext(t), request, "task-a")
	if err != nil || personal.SnapshotID != "personal-snapshot" {
		t.Fatalf("personal memory = %#v, error %v", personal, err)
	}
	if bridge.task.TaskID != "task-a" || bridge.task.Principal.SubjectID != "user-a" || bridge.task.Query != "Ship the feature release-flow repo-a prod" {
		t.Fatalf("personal request = %#v", bridge.task)
	}
	project, err := resolver.project(creatorContext(t), request, "task-a")
	if err != nil || project.SnapshotID != "project-snapshot" {
		t.Fatalf("project memory = %#v, error %v", project, err)
	}
	if got := bridge.project; got.WorkspaceID != "workspace-a" || got.ProjectID != "project-a" || got.TaskID != "task-a" || got.Principal.SubjectID != "user-a" {
		t.Fatalf("project request = %#v", bridge.project)
	}
}

func TestTaskMemoryResolverRejectsOtherUsers(t *testing.T) {
	t.Parallel()
	resolver := taskMemoryResolver{bridge: &fakeWorkflowMemory{err: errPlanningFixture}}
	other := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-b", WorkspaceIDs: []string{"workspace-a"}})
	if _, err := resolver.personal(other, releaseRequest(), "task-a"); !errors.Is(err, personalmemory.ErrForbidden) {
		t.Fatalf("personal error = %v", err)
	}
	if _, err := resolver.project(other, releaseRequest(), "task-a"); !errors.Is(err, personalmemory.ErrForbidden) {
		t.Fatalf("project error = %v", err)
	}
	if _, err := resolver.personal(creatorContext(t), releaseRequest(), "task-a"); !errors.Is(err, errPlanningFixture) {
		t.Fatalf("bridge error = %v", err)
	}
}

type fakePlanningGateway struct {
	resolved llmgateway.ResolvedModel
	err      error
}

func (f fakePlanningGateway) ResolvePlatformAgentModel(context.Context) (llmgateway.ResolvedModel, error) {
	return f.resolved, f.err
}

func (f fakePlanningGateway) ResolvePlatformCredential(context.Context, string, uint64) (string, error) {
	return "planning-secret", nil
}

func (f fakePlanningGateway) DefaultModelReference(context.Context) (llmgateway.ModelRef, error) {
	return llmgateway.ModelRef{GatewayID: f.resolved.GatewayID, Model: f.resolved.Model}, f.err
}
func (f fakePlanningGateway) ResolveForUser(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
	return f.resolved, f.err
}
func (f fakePlanningGateway) ResolveUserCredential(context.Context, string, string, uint64) (string, error) {
	return "planning-secret", f.err
}

func TestPersonalPlanningModelsLocksThenResolves(t *testing.T) {
	t.Parallel()
	resolved := llmgateway.ResolvedModel{GatewayID: "gateway-a", GatewayRevision: 3, CredentialRevision: 2, Model: "reasoning", ProviderID: "openai", ModelID: "gpt", Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}, BaseURL: "https://gateway.invalid/v1"}
	models, err := workspaceagent.NewPlatformModelResolver(fakePlanningGateway{resolved: resolved})
	if err != nil {
		t.Fatal(err)
	}
	ctx := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a"})
	frozen, err := personalPlanningModels(models)(ctx)
	if err != nil || frozen.Model != "gpt" || frozen.APIKey != "planning-secret" {
		t.Fatalf("frozen model = %#v, error %v", frozen, err)
	}
	failing, err := workspaceagent.NewPlatformModelResolver(fakePlanningGateway{err: errPlanningFixture})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = personalPlanningModels(failing).ResolvePlanningModel(ctx); !errors.Is(err, errPlanningFixture) {
		t.Fatalf("lock error = %v", err)
	}
}

type recordingTelemetry struct {
	mu     sync.Mutex
	events []observability.EventView
}

func (r *recordingTelemetry) Record(_ context.Context, _ observability.SnapshotView, event observability.EventView) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, event)
}

func TestPlanningCallObserverCapturesContentOnlyWhenEnabled(t *testing.T) {
	t.Parallel()
	call := flowplanner.PlanningModelCall{WorkspaceID: "workspace-a", TaskID: "task-a", ModelID: "gpt", Content: &agentruntime.RuntimeCallContent{
		Input:  []agentruntime.RuntimeContentItem{{Role: "prompt", Source: "user_prompt", MessageID: "m1", ContentType: "text/plain", Body: "plan"}},
		Output: []agentruntime.RuntimeContentItem{{Role: "response", Source: "assistant_history", MessageID: "m2", ContentType: "text/plain", Body: "done"}},
	}}
	enabled := &recordingTelemetry{}
	planningCallObserver{captureContent: true, otel: &observability.OTelRuntime{Recorder: enabled}}.observe(t.Context(), call)
	if len(enabled.events) != 2 {
		t.Fatalf("captured events = %#v", enabled.events)
	}
	disabled := &recordingTelemetry{}
	observer := planningCallObserver{otel: &observability.OTelRuntime{Recorder: disabled}}
	observer.observe(t.Context(), call)
	call.Content = nil
	observer.observe(t.Context(), call)
	if len(disabled.events) != 0 {
		t.Fatalf("disabled capture recorded %#v", disabled.events)
	}
}
