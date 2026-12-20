package serverless

import (
	"context"
	"errors"
	"testing"
	"time"

	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestFunctionMustReferencePublishedFlowAndInvocationCreatesTask(t *testing.T) {
	repository := newMemoryRepository()
	tasks := &recordingTasks{}
	service, err := New(repository, tasks, staticFlows{})
	if err != nil {
		t.Fatal(err)
	}
	service.now = func() time.Time { return time.Date(2026, 8, 22, 1, 0, 0, 0, time.UTC) }
	principal := iam.Principal{SubjectID: "user-a", Memberships: []iam.Membership{{UserID: "user-a", WorkspaceID: "workspace-a", Role: iam.WorkspaceMember}}}
	function, err := service.SaveFunction(t.Context(), principal, SaveFunctionRequest{Function: Function{ID: "issue-triage", WorkspaceID: "workspace-a", Name: "Issue triage", FlowID: "feature-delivery", FlowVersion: "1.4.2", Repository: "SkyMythos-ai/fusion-harness", BaseBranch: "main", GatewayID: "primary", Model: "claude-sonnet", RuntimeSize: "large", Enabled: true}})
	if err != nil || function.Revision != 1 || function.CreatedBy != "user-a" {
		t.Fatalf("SaveFunction() = %#v, %v", function, err)
	}

	invocation, err := service.Invoke(t.Context(), principal, InvokeRequest{WorkspaceID: "workspace-a", FunctionID: function.ID, Inputs: map[string]string{"objective": "Fix login"}})
	if err != nil {
		t.Fatal(err)
	}
	if invocation.TaskID != "task-a" || invocation.Status != "accepted" || tasks.request.FlowID != "feature-delivery" || tasks.request.FlowVersion != "1.4.2" || tasks.request.FlowInputs["objective"] != "Fix login" || tasks.request.CreatedByUserID != "user-a" || tasks.request.RuntimeClass != "serverless" || tasks.request.RuntimeSize != "large" || tasks.request.WorkloadID != function.ID {
		t.Fatalf("invocation = %#v, task request = %#v", invocation, tasks.request)
	}
	stored := repository.invocations[invocation.ID]
	if stored.TaskID != "task-a" || stored.Status != "accepted" {
		t.Fatalf("stored invocation = %#v", stored)
	}
}

func TestFunctionRejectsDraftOrUnknownRelease(t *testing.T) {
	service, _ := New(newMemoryRepository(), &recordingTasks{}, staticFlows{})
	principal := iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}, Memberships: []iam.Membership{{WorkspaceID: "workspace-a", Role: iam.WorkspaceAdmin}}}
	_, err := service.SaveFunction(t.Context(), principal, SaveFunctionRequest{Function: Function{ID: "draft-flow", WorkspaceID: "workspace-a", Name: "Draft", FlowID: "feature-delivery", FlowVersion: "9.9.9", Repository: "repo", BaseBranch: "main", GatewayID: "gateway", Model: "model"}})
	if err != ErrInvalid {
		t.Fatalf("SaveFunction error = %v, want ErrInvalid", err)
	}
}

func TestInvocationValidatesPublishedFlowInputsBeforePersistenceOrTaskCreation(t *testing.T) {
	repository := newMemoryRepository()
	tasks := &recordingTasks{}
	service, _ := New(repository, tasks, staticFlows{})
	principal := iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}, Memberships: []iam.Membership{{WorkspaceID: "workspace-a", Role: iam.WorkspaceAdmin}}}
	function, err := service.SaveFunction(t.Context(), principal, SaveFunctionRequest{Function: Function{ID: "validated", WorkspaceID: "workspace-a", Name: "Validated", FlowID: "feature-delivery", FlowVersion: "1.4.2", Repository: "repo", BaseBranch: "main", GatewayID: "gateway", Model: "model", Enabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Invoke(t.Context(), principal, InvokeRequest{WorkspaceID: function.WorkspaceID, FunctionID: function.ID, Inputs: map[string]string{"objective": "ship", "confirmed": "yes"}})
	var validationErr *flowregistry.InputValidationError
	if !errors.As(err, &validationErr) || validationErr.Input != "confirmed" || validationErr.Expected != "boolean" {
		t.Fatalf("Invoke() error = %#v, want actionable confirmed/boolean validation error", err)
	}
	if tasks.calls != 0 || len(repository.invocations) != 0 {
		t.Fatalf("invalid inputs caused side effects: task calls=%d invocations=%d", tasks.calls, len(repository.invocations))
	}
}

func TestHTTPTriggerEnforcesTypeAndEnabledState(t *testing.T) {
	repository := newMemoryRepository()
	service, _ := New(repository, &recordingTasks{}, staticFlows{})
	principal := iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}, Memberships: []iam.Membership{{WorkspaceID: "workspace-a", Role: iam.WorkspaceAdmin}}}
	function, err := service.SaveFunction(t.Context(), principal, SaveFunctionRequest{Function: Function{ID: "callable", WorkspaceID: "workspace-a", Name: "Callable", FlowID: "feature-delivery", FlowVersion: "1.4.2", Repository: "repo", BaseBranch: "main", GatewayID: "gateway", Model: "model", Enabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	manual, err := service.SaveTrigger(t.Context(), principal, SaveTriggerRequest{Trigger: Trigger{ID: "manual", WorkspaceID: "workspace-a", FunctionID: function.ID, Name: "Manual", Type: "manual", Enabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.InvokeTrigger(t.Context(), principal, "workspace-a", manual.ID, nil); err != ErrInvalid {
		t.Fatalf("InvokeTrigger(manual) error = %v", err)
	}
	httpTrigger, err := service.SaveTrigger(t.Context(), principal, SaveTriggerRequest{Trigger: Trigger{ID: "http", WorkspaceID: "workspace-a", FunctionID: function.ID, Name: "HTTP", Type: "http", Path: "/call", Enabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	if invocation, invokeErr := service.InvokeTrigger(t.Context(), principal, "workspace-a", httpTrigger.ID, map[string]string{"objective": "run"}); invokeErr != nil || invocation.TaskID == "" {
		t.Fatalf("InvokeTrigger() = %#v, %v", invocation, invokeErr)
	}
}

type staticFlows struct{}

func (staticFlows) Get(context.Context, string, string) (flowregistry.Definition, error) {
	optional := false
	return flowregistry.Definition{Name: "feature-delivery", Releases: []flowregistry.Release{{Version: "1.4.2", Spec: flowregistry.Spec{Inputs: map[string]flowregistry.InputDefinition{
		"objective": {Type: "markdown"},
		"confirmed": {Type: "boolean", Required: &optional},
	}}}}}, nil
}

type recordingTasks struct {
	request taskcontract.CreateRequest
	calls   int
}

func (tasks *recordingTasks) Create(_ context.Context, request taskcontract.CreateRequest) (string, error) {
	tasks.calls++
	tasks.request = request
	return "task-a", nil
}

type memoryRepository struct {
	functions   map[string]Function
	triggers    map[string]Trigger
	invocations map[string]Invocation
}

func newMemoryRepository() *memoryRepository {
	return &memoryRepository{functions: map[string]Function{}, triggers: map[string]Trigger{}, invocations: map[string]Invocation{}}
}
func key(workspaceID, id string) string { return workspaceID + "/" + id }
func (r *memoryRepository) ListFunctions(_ context.Context, workspaceID string) ([]Function, error) {
	result := []Function{}
	for _, value := range r.functions {
		if value.WorkspaceID == workspaceID {
			result = append(result, value)
		}
	}
	return result, nil
}
func (r *memoryRepository) GetFunction(_ context.Context, workspaceID, id string) (Function, error) {
	value, ok := r.functions[key(workspaceID, id)]
	if !ok {
		return Function{}, ErrNotFound
	}
	return value, nil
}
func (r *memoryRepository) SaveFunction(_ context.Context, value Function, expected uint64) (Function, error) {
	current, exists := r.functions[key(value.WorkspaceID, value.ID)]
	if expected == 0 && exists || expected != 0 && (!exists || current.Revision != expected) {
		return Function{}, ErrConflict
	}
	value.Revision = expected + 1
	r.functions[key(value.WorkspaceID, value.ID)] = value
	return value, nil
}
func (r *memoryRepository) DeleteFunction(_ context.Context, workspaceID, id string, expected uint64) error {
	value, ok := r.functions[key(workspaceID, id)]
	if !ok || value.Revision != expected {
		return ErrConflict
	}
	delete(r.functions, key(workspaceID, id))
	return nil
}
func (r *memoryRepository) ListTriggers(_ context.Context, workspaceID string) ([]Trigger, error) {
	result := []Trigger{}
	for _, value := range r.triggers {
		if value.WorkspaceID == workspaceID {
			result = append(result, value)
		}
	}
	return result, nil
}
func (r *memoryRepository) GetTrigger(_ context.Context, workspaceID, id string) (Trigger, error) {
	value, ok := r.triggers[key(workspaceID, id)]
	if !ok {
		return Trigger{}, ErrNotFound
	}
	return value, nil
}
func (r *memoryRepository) SaveTrigger(_ context.Context, value Trigger, expected uint64) (Trigger, error) {
	current, exists := r.triggers[key(value.WorkspaceID, value.ID)]
	if expected == 0 && exists || expected != 0 && (!exists || current.Revision != expected) {
		return Trigger{}, ErrConflict
	}
	value.Revision = expected + 1
	r.triggers[key(value.WorkspaceID, value.ID)] = value
	return value, nil
}
func (r *memoryRepository) DeleteTrigger(_ context.Context, workspaceID, id string, expected uint64) error {
	value, ok := r.triggers[key(workspaceID, id)]
	if !ok || value.Revision != expected {
		return ErrConflict
	}
	delete(r.triggers, key(workspaceID, id))
	return nil
}
func (r *memoryRepository) ListInvocations(_ context.Context, workspaceID string) ([]Invocation, error) {
	result := []Invocation{}
	for _, value := range r.invocations {
		if value.WorkspaceID == workspaceID {
			result = append(result, value)
		}
	}
	return result, nil
}
func (r *memoryRepository) SaveInvocation(_ context.Context, value Invocation) error {
	r.invocations[value.ID] = value
	return nil
}
func (r *memoryRepository) UpdateInvocation(_ context.Context, value Invocation) error {
	r.invocations[value.ID] = value
	return nil
}
