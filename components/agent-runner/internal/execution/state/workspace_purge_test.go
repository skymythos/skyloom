package state

import (
	"testing"
)

func TestPurgeWorkspaceRecordsKeepsOtherResourcesAndRollsBack(t *testing.T) {
	s, _ := openWorkspaceEditStore(t)
	target := registerEditResource(t, s, "target")
	other := registerEditResource(t, s, "other")
	for _, resource := range []WorkspaceResource{target, other} {
		if _, err := s.db.Exec(`INSERT INTO workspace_file_receipts(resource,request,digest,phase,document) VALUES(?,'request','digest','applied','{}')`, resource.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(`CREATE TRIGGER deny_resource_purge BEFORE DELETE ON workspace_edit_resources WHEN OLD.id='target' BEGIN SELECT RAISE(ABORT,'injected cleanup failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.PurgeWorkspaceRecords(t.Context(), []string{target.Path}); err == nil {
		t.Fatal("cleanup fault ignored")
	}
	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM workspace_file_receipts WHERE resource=?`, target.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("partial transaction committed %d %v", count, err)
	}
	if _, err := s.db.Exec(`DROP TRIGGER deny_resource_purge`); err != nil {
		t.Fatal(err)
	}
	if err := s.PurgeWorkspaceRecords(t.Context(), []string{target.Path}); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM workspace_edit_resources WHERE id=?`, target.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("target retained %d %v", count, err)
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM workspace_file_receipts WHERE resource=?`, other.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("other touched %d %v", count, err)
	}
	if _, err := s.db.Exec(`CREATE TRIGGER deny_receipt_purge BEFORE DELETE ON workspace_file_receipts BEGIN SELECT RAISE(ABORT,'injected receipt failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.PurgeWorkspaceRecords(t.Context(), []string{other.Path}); err == nil {
		t.Fatal("receipt failure ignored")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.PurgeWorkspaceRecords(t.Context(), []string{other.Path}); err == nil {
		t.Fatal("closed database accepted purge")
	}
}
