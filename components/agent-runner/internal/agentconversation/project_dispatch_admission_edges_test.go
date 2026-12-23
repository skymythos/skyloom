package agentconversation

import (
	"errors"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestRunnerDispatchAdmissionRejectsWrongEpochAndExpiredClaim(t *testing.T) {
	t.Parallel()
	f := newDispatchRunnerFixture(t)
	record := f.record(t, "admission-fence")
	if _, err := f.call(t.Context(), api.DispatchCreate, api.ProjectDispatchCommand{Record: &record}); err != nil {
		t.Fatal(err)
	}
	if err := authorizeDispatchAdmissionFixture(t, f, record); err != nil {
		t.Fatal(err)
	}
	server := &Server{store: f.store, generation: 7}
	first := claimPreparationRPC(t, server, f)
	thread, err := f.store.Thread(t.Context(), f.authority.WorkspaceID, record.Operation.ThreadID)
	if err != nil {
		t.Fatal(err)
	}
	input := threadAcceptance(t, f.store, thread, "guarded")
	input.ThreadSourceTurnID = f.source.ID
	input.ThreadWorkItemID = first.Record.Operation.WorkItemID
	input.ThreadOperationRevision = first.Record.Operation.OperationRevision
	if _, fresh, err := f.store.Accept(t.Context(), input, record.SubmitKey); !errors.Is(err, ErrForbidden) || fresh {
		t.Fatalf("unclaimed managed send: %v %v", fresh, err)
	}
	wrong := first.Claim
	wrong.AuthorityEpoch++
	input.ProjectDispatch = &wrong
	if _, fresh, err := f.store.Accept(t.Context(), input, record.SubmitKey); !errors.Is(err, ErrConflict) || fresh {
		t.Fatalf("wrong epoch accepted: %v %v", fresh, err)
	}
	setPreparationLeaseExpired(t, f, record.Operation.WorkItemID)
	input.ProjectDispatch = &first.Claim
	if _, fresh, err := f.store.Accept(t.Context(), input, record.SubmitKey); !errors.Is(err, ErrConflict) || fresh {
		t.Fatalf("expired claim accepted: %v %v", fresh, err)
	}
	var count int
	if err = f.store.db.QueryRowContext(t.Context(), `SELECT count(*) FROM requests WHERE workspace=? AND key=?`, f.authority.WorkspaceID, record.SubmitKey).Scan(&count); err != nil || count != 0 {
		t.Fatalf("invalid claim persisted request: %d %v", count, err)
	}
	second := claimPreparationRPC(t, server, f)
	if second.Claim.Fence <= first.Claim.Fence {
		t.Fatalf("fence did not advance: %+v %+v", first.Claim, second.Claim)
	}
	input.ProjectDispatch = &second.Claim
	accepted, fresh, err := f.store.Accept(t.Context(), input, record.SubmitKey)
	if err != nil || !fresh {
		t.Fatalf("new claim rejected: %+v %v %v", accepted, fresh, err)
	}
	result, err := f.call(t.Context(), api.DispatchGet, api.ProjectDispatchCommand{WorkItemID: record.Operation.WorkItemID, OperationRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	saved := result.(api.ProjectDispatchRecord)
	if saved.Operation.Phase != "accepted" || saved.Operation.TurnID != accepted.Turn.ID {
		t.Fatalf("claim did not bind acceptance: %+v", saved.Operation)
	}
}
