package agentsservice

import (
	"errors"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func TestResolveRunResourcesRequiresAdminTerminalAndIsIdempotent(t *testing.T) {
	store := coworkTestStore(t)
	now := time.Now().UTC()
	run := automation.Run{
		ID: "resolve-run", WorkspaceID: "w", DefinitionID: "d", Revision: 1, Digest: "digest",
		Status: "running", CreatedBy: "member", RunAs: "member", ExecutionGeneration: 1,
		Inputs: map[string]any{}, Nodes: []automation.NodeResult{}, CreatedAt: now, UpdatedAt: now,
	}
	if _, err := store.CreateRun(t.Context(), run, run.ID, "request"); err != nil {
		t.Fatal(err)
	}
	svc := Service{Store: store}
	admin := principal(iam.WorkspaceAdmin)
	if _, err := svc.ResolveRunResources(t.Context(), principal(iam.WorkspaceMember), "w", run.ID, 1); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member resolved resources: %v", err)
	}
	if _, err := svc.ResolveRunResources(t.Context(), admin, "w", run.ID, 1); !errors.Is(err, ErrConflict) {
		t.Fatalf("non-terminal run resolved: %v", err)
	}
	run.Status = "failed"
	if err := store.UpdateRun(t.Context(), run, "running", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ResolveRunResources(t.Context(), admin, "w", run.ID, 2); !errors.Is(err, ErrConflict) {
		t.Fatalf("wrong generation accepted: %v", err)
	}
	resolved, err := svc.ResolveRunResources(t.Context(), admin, "w", run.ID, 1)
	if err != nil || len(resolved.ResourceResolutions) != 1 || resolved.ResourceResolutions[0].Generation != 1 {
		t.Fatalf("resolved=%+v err=%v", resolved, err)
	}
	replay, err := svc.ResolveRunResources(t.Context(), admin, "w", run.ID, 1)
	if err != nil || len(replay.ResourceResolutions) != 1 {
		t.Fatalf("replay=%+v err=%v", replay, err)
	}
}
