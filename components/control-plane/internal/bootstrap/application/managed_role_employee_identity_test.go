package application

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/managedruntime"
	capabilityprovisioner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/capabilityprovisioner"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
)

func TestEmployeeExecutionUsesEmployeeExperienceWithoutRoleMemoryIdentity(t *testing.T) {
	t.Parallel()
	calls, identities := 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var wire managedrole.StartRequest
		if err := json.NewDecoder(r.Body).Decode(&wire); err != nil {
			t.Error(err)
		}
		if wire.AgentID != "" || wire.MemoryContext != nil || !strings.Contains(wire.InstructionContext, "employee experience") {
			t.Error("employee execution entered legacy role memory or lost employee experience")
		}
		_ = json.NewEncoder(w).Encode(managedrole.Execution{ExecutionID: "exec", State: managedrole.StateWorking})
	}))
	defer server.Close()
	preparer := managedRoleRuntimePreparer{
		models: &managedRoleModelFixture{},
		capabilities: func(context.Context, identity.Principal, managedruntime.StartRequest) (capabilityprovisioner.Result, error) {
			return capabilityprovisioner.Result{}, nil
		},
		employeeInstructions: func(_ context.Context, _ identity.Principal, in managedruntime.StartRequest) ([]workspaceagent.InstructionSource, bool, error) {
			identities++
			if in.Definition.AgentID != "employee" {
				t.Error("control-plane employee identity was lost")
			}
			return []workspaceagent.InstructionSource{
				{Kind: "employee_identity", ID: "employee", Enabled: true, Content: "employee identity"},
				{Kind: "employee_experience", Enabled: true, Content: "employee experience"},
			}, false, nil
		},
	}
	client := managedRoleExecutionClient{endpoint: testManagedEndpoint(server.URL, func() uint64 { return 3 }), prepare: preparer.Prepare}
	p := identity.Principal{SubjectID: "user", WorkspaceIDs: []string{"workspace"}}
	in := managedruntime.StartRequest{
		Target: &collaboration.ExecutionTarget{OwnerID: "user", EnvironmentID: "env", Generation: 3},
		UserID: "user", InvocationID: "invoke", SessionID: "member", TurnID: "turn",
		Workspace:   managedruntime.WorkspaceBinding{WorkspaceID: "workspace", ConversationID: "conversation", EnvironmentGeneration: 3},
		Definition:  managedruntime.Definition{IdentitySource: "employee", AgentID: "employee", ReleaseID: "snapshot-release", ReleaseDigest: "sha256:release", RolePrompt: "Review"},
		Instruction: "Check",
	}
	result, err := client.Start(t.Context(), p, in)
	if err != nil || result.State != managedruntime.StateWorking || calls != 1 || identities != 1 {
		t.Fatalf("employee start state=%s calls=%d identities=%d err=%v", result.State, calls, identities, err)
	}
	client.prepare = func(ctx context.Context, p identity.Principal, in managedruntime.StartRequest) (managedrole.StartRequest, error) {
		wire, err := preparer.Prepare(ctx, p, in)
		wire.AgentID = "employee"
		return wire, err
	}
	if _, err := client.Start(t.Context(), p, in); !errors.Is(err, managedruntime.ErrInvalid) || calls != 1 {
		t.Fatalf("unexpected role identity reached Runner: calls=%d err=%v", calls, err)
	}
}
