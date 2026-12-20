package groupmaterials

import (
	"errors"
	"testing"

	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestMaterialPurgeScopeRejectsLateReclaimAndRetryAfterInputDeletion(t *testing.T) {
	s := materialService(t)
	scope := Scope{ExecutionID: "execution-a", OwnerID: "owner", WorkspaceID: "workspace", ConversationID: "conversation"}
	snapshot := materialSnapshot()
	summary, err := s.Enqueue(t.Context(), scope, snapshot, "")
	if err != nil {
		t.Fatal(err)
	}
	items, err := selected(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	stale := gc.MaterialInput{ID: summary.InputID, DiscussionSnapshotID: snapshot.SnapshotID, Materials: items}
	if err = s.DeleteGroupData(t.Context(), "group-a", []string{scope.ExecutionID}, []string{snapshot.SnapshotID}); err != nil {
		t.Fatal(err)
	}
	_, _, _, err = s.claim(t.Context(), scope, stale)
	assertPurgedMaterialScope(t, err)
	_, err = s.Enqueue(t.Context(), scope, snapshot, "late-retry")
	assertPurgedMaterialScope(t, err)
	scope.ExecutionID = "different-execution"
	_, err = s.Enqueue(t.Context(), scope, snapshot, "late-snapshot")
	assertPurgedMaterialScope(t, err)
	assertMaterialCount(t, s, summary.InputID, 0)
	snapshot.SnapshotID = "unrelated-snapshot"
	if _, err = s.Enqueue(t.Context(), scope, snapshot, ""); err != nil {
		t.Fatal("unrelated group scope rejected", err)
	}
}

func assertPurgedMaterialScope(t *testing.T, err error) {
	t.Helper()
	var database *pgconn.PgError
	if !errors.As(err, &database) || database.Code != "55000" || database.ConstraintName != "fusion_group_materials_purged" {
		t.Fatalf("purged scope accepted late input: %v", err)
	}
}
