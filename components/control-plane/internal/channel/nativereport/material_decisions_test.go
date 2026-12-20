package nativereport

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupmaterials"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

func TestMaterialDecisionReceiptAndFixedVersionCannotBeChanged(t *testing.T) {
	f := newReportFixture(t)
	v := &gc.MaterialSummary{InputID: "input", Digest: "fixed", State: "waiting_input", Failed: 1}
	if err := f.store.BindMaterials(t.Context(), f.scope, v); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Pool.Exec(t.Context(), `INSERT INTO fusion_work_intakes(execution_id,invocation_id,root_id,owner_id,workspace_id,conversation_id,scope,material_input_id,phase) VALUES('exec','invocation',$1,'owner','ws','conv','{}','input','waiting_input')`, f.scope.RootID); err != nil {
		t.Fatal(err)
	}
	q := MaterialDecision{WorkspaceID: "ws", WorkID: f.scope.RootID, CommandID: "receipt", InputID: "input", ExpectedRevision: 1, Action: "accept_partial"}
	if err := f.store.DecideMaterials(t.Context(), f.scope, q, v); err != nil || !v.AcceptedPartial {
		t.Fatal(v, err)
	}
	if err := f.store.DecideMaterials(t.Context(), f.scope, q, v); err != nil {
		t.Fatal("decision replay failed", err)
	}
	q.Action = "retry"
	if err := f.store.DecideMaterials(t.Context(), f.scope, q, v); !errors.Is(err, ErrConflict) {
		t.Fatal("receipt payload mutated", err)
	}
	if _, err := f.store.MaterialDecisionReplay(t.Context(), q); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	q.CommandID = "late-receipt"
	if err := f.store.DecideMaterials(t.Context(), f.scope, q, v); !errors.Is(err, ErrConflict) {
		t.Fatal("completed version changed", err)
	}
	changed := *v
	changed.AcceptedPartial = false
	if err := f.store.BindMaterials(t.Context(), f.scope, &changed); !errors.Is(err, ErrConflict) {
		t.Fatal("fixed owner decision erased", err)
	}
	changed = *v
	changed.Digest = "replacement"
	if err := f.store.BindMaterials(t.Context(), f.scope, &changed); !errors.Is(err, ErrConflict) {
		t.Fatal("fixed content replaced", err)
	}
	if _, err := f.store.MaterialByInput(t.Context(), f.scope.RootID, "missing"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Pool.Exec(t.Context(), `UPDATE fusion_work_material_versions SET summary='"damaged"' WHERE root_id=$1`, f.scope.RootID); err != nil {
		t.Fatal(err)
	}
	if err := f.store.BindMaterials(t.Context(), f.scope, v); !errors.Is(err, ErrInvalid) {
		t.Fatal("damaged version overwritten", err)
	}
	if _, err := f.store.Materials(t.Context(), f.scope.RootID, 1); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

func TestMaterialProgressRejectsForeignCheckpointAndRetainsPartialCounts(t *testing.T) {
	f := newReportFixture(t)
	s := groupmaterials.Service{Pool: f.store.Pool, Bodies: diskBodies{t.TempDir()}}
	if err := s.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Pool.Exec(t.Context(), `INSERT INTO fusion_group_material_inputs(id,execution_id,owner_id,workspace_id,conversation_id,snapshot_id,request_digest) VALUES('input','exec','owner','ws','conv','snapshot','digest')`); err != nil {
		t.Fatal(err)
	}
	v := &gc.MaterialSummary{InputID: "input", State: "processing", Total: 3, Sources: []gc.MaterialSource{{ID: "ready"}, {ID: "partial"}, {ID: "failed"}}}
	if err := f.store.BindMaterials(t.Context(), f.scope, v); err != nil {
		t.Fatal(err)
	}
	for _, source := range []gc.MaterialSource{{ID: "ready", State: "ready"}, {ID: "partial", State: "partial"}, {ID: "failed", State: "failed"}} {
		raw, _ := json.Marshal(source)
		if _, err := f.store.Pool.Exec(t.Context(), `INSERT INTO fusion_group_material_files(input_id,attachment_id,state,source) VALUES('input',$1,$2,$3)`, source.ID, source.State, raw); err != nil {
			t.Fatal(err)
		}
	}
	current, err := f.store.Materials(t.Context(), f.scope.RootID, 1)
	if err != nil || current.Ready != 1 || current.Partial != 1 || current.Failed != 1 {
		t.Fatal(current, err)
	}
	for _, raw := range []string{`"damaged"`, `{"id":"foreign","state":"ready"}`} {
		if _, err := f.store.Pool.Exec(t.Context(), `UPDATE fusion_group_material_files SET source=$1 WHERE attachment_id='ready'`, raw); err != nil {
			t.Fatal(err)
		}
		if _, err := f.store.Materials(t.Context(), f.scope.RootID, 1); !errors.Is(err, ErrInvalid) {
			t.Fatal("foreign checkpoint used", err)
		}
	}
}

func TestMaterialDecisionAndVersionQueriesFailClosedOnStorageOutage(t *testing.T) {
	f := newReportFixture(t)
	f.store.Pool.Close()
	q := MaterialDecision{WorkspaceID: "ws", WorkID: f.scope.RootID, CommandID: "c", InputID: "input", ExpectedRevision: 1, Action: "accept_partial"}
	if err := f.store.DecideMaterials(t.Context(), f.scope, q, &gc.MaterialSummary{}); err == nil {
		t.Fatal("decision succeeded without storage")
	}
	if _, err := f.store.MaterialDecisionReplay(t.Context(), q); err == nil {
		t.Fatal("receipt succeeded without storage")
	}
	if _, err := f.store.MaterialByInput(t.Context(), f.scope.RootID, "input"); err == nil {
		t.Fatal("version read succeeded without storage")
	}
	if _, err := f.store.Materials(t.Context(), f.scope.RootID, 1); err == nil {
		t.Fatal("materials disappeared without a storage error")
	}
	if err := f.store.DecideMaterials(t.Context(), f.scope, MaterialDecision{}, nil); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := decisionPhase(q, &gc.MaterialSummary{InputID: "other"}); !errors.Is(err, ErrInvalid) {
		t.Fatal("partial decision substituted its input", err)
	}
}
