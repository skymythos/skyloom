package remotetask

import (
	"testing"
	"time"

	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestListRuntimeInstancesDoesNotReadRunnerWhileTaskCreationIsProvisioning(t *testing.T) {
	record := persistedRecord{
		TaskID: "task-creating", WorkspaceID: "platform-engineering", SandboxID: "sandbox-creating",
		Request:          CreateRequest{Title: "Creating Task", CreatedByUserID: "owner-7", FrozenAt: time.Date(2026, 8, 15, 8, 0, 0, 0, time.UTC)},
		Creation:         CreationState{Status: CreationRunning, Step: CreationProvisioning, AcceptedAt: time.Date(2026, 8, 15, 7, 55, 0, 0, time.UTC)},
		SandboxSelection: &sandboxcatalog.Selection{Template: sandboxcatalog.TemplateRef{ID: "default-runner", Version: "1.4.2"}},
	}
	handle := sandbox.Handle{TaskID: record.SandboxID, PublicTaskID: record.TaskID, WorkspaceID: record.WorkspaceID}
	provider := &fakeProvider{listed: []sandbox.Handle{handle}}
	manager := &Manager{
		provider: provider, now: time.Now,
		records: map[string]persistedRecord{record.TaskID: record},
		routes: map[string]*route{
			record.TaskID: {workspaceID: record.WorkspaceID, sandbox: handle, last: initialSnapshot(record)},
		},
	}

	instances, err := manager.ListRuntimeInstances(t.Context(), record.WorkspaceID)
	if err != nil {
		t.Fatalf("ListRuntimeInstances() error = %v", err)
	}
	if len(instances) != 1 || instances[0].TaskID != record.TaskID || instances[0].TaskStatus != TaskCreating {
		t.Fatalf("ListRuntimeInstances() = %#v", instances)
	}
	if instances[0].SandboxType != "default-runner" || instances[0].SandboxTypeVersion != "1.4.2" || instances[0].OwnerUserID != "owner-7" || !instances[0].CreatedAt.Equal(record.Creation.AcceptedAt) {
		t.Fatalf("runtime ownership/type projection = %#v", instances[0])
	}
}

func TestListRuntimeInstancesIncludesUnboundProviderSandbox(t *testing.T) {
	handle := sandbox.Handle{
		TaskID: "sandbox-unbound", WorkspaceID: "platform-engineering",
		ProviderID: "agent-sandbox", ProviderInstanceID: "fusion-local",
	}
	manager := &Manager{
		provider: &fakeProvider{listed: []sandbox.Handle{handle}}, now: time.Now,
		records: map[string]persistedRecord{}, routes: map[string]*route{},
	}

	instances, err := manager.ListRuntimeInstances(t.Context(), "platform-engineering")
	if err != nil {
		t.Fatalf("ListRuntimeInstances() error = %v", err)
	}
	if len(instances) != 1 || instances[0].RuntimeID != handle.TaskID || instances[0].TaskID != "" || instances[0].State != "orphan" || instances[0].ProviderID != "agent-sandbox" {
		t.Fatalf("provider-only instances = %#v", instances)
	}
}
