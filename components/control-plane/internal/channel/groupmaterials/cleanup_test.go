package groupmaterials

import (
	"context"
	"errors"
	"testing"

	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

func seedGroupMaterial(t *testing.T, s *Service, id, execution, snapshot string) []string {
	t.Helper()
	keys := []string{"org/group-materials/" + id + "/raw/body", "org/group-materials/" + id + "/results/parsed", "org/group-materials/inputs/" + id + "/manifest"}
	_, err := s.Pool.Exec(t.Context(), `INSERT INTO fusion_group_material_inputs(id,execution_id,owner_id,workspace_id,conversation_id,snapshot_id,request_digest,state,manifest_key) VALUES($1,$2,'shared-owner','shared-workspace','shared-conversation',$3,'request','ready',$4)`, id, execution, snapshot, keys[2])
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Pool.Exec(t.Context(), `INSERT INTO fusion_group_material_files(input_id,attachment_id,raw_key,result_key) VALUES($1,'attachment',$2,$3)`, id, keys[0], keys[1])
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range keys {
		if _, err = s.Bodies.Put(t.Context(), key, []byte("group-private-body"), ""); err != nil {
			t.Fatal(err)
		}
		if _, err = s.Pool.Exec(t.Context(), `INSERT INTO fusion_group_material_objects(input_id,object_key) VALUES($1,$2)`, id, key); err != nil {
			t.Fatal(err)
		}
	}
	return keys
}

func assertMaterialCount(t *testing.T, s *Service, id string, want int) {
	t.Helper()
	var count int
	err := s.Pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM fusion_group_material_inputs WHERE id=$1)+(SELECT count(*) FROM fusion_group_material_files WHERE input_id=$1)+(SELECT count(*) FROM fusion_group_material_objects WHERE input_id=$1)`, id).Scan(&count)
	if err != nil || count != want {
		t.Fatalf("material %s rows=%d want=%d err=%v", id, count, want, err)
	}
}

func TestDeleteGroupDataUsesExactExecutionAndSnapshotScopes(t *testing.T) {
	s := materialService(t)
	target := seedGroupMaterial(t, s, "target-input", "execution-a", "snapshot-a")
	target = append(target, seedGroupMaterial(t, s, "alias-input", "execution-alias", "snapshot-alias")...)
	other := seedGroupMaterial(t, s, "other-input", "execution-a-extra", "snapshot-a-extra")
	personal := seedGroupMaterial(t, s, "personal-input", "personal-execution", "personal-snapshot")
	for range 2 {
		if err := s.DeleteGroupData(t.Context(), "group-a", []string{"execution-a"}, []string{"snapshot-alias"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"target-input", "alias-input"} {
		assertMaterialCount(t, s, id, 0)
	}
	for _, key := range target {
		if _, err := s.Bodies.Get(t.Context(), key, 1024); err == nil {
			t.Fatal("group body retained", key)
		}
	}
	for _, id := range []string{"other-input", "personal-input"} {
		assertMaterialCount(t, s, id, 5)
	}
	for _, key := range append(other, personal...) {
		if _, err := s.Bodies.Get(t.Context(), key, 1024); err != nil {
			t.Fatal("unrelated body removed", key, err)
		}
	}
}

func TestDeleteGroupDataPreservesJournalUntilBodyDeletionSucceeds(t *testing.T) {
	s := materialService(t)
	keys := seedGroupMaterial(t, s, "target-input", "execution-a", "snapshot-a")
	bodies := &interruptedDeleteBodies{testBodies: s.Bodies.(testBodies), failed: true}
	s.Bodies = bodies
	if err := s.DeleteGroupData(t.Context(), "group-a", []string{"execution-a"}, nil); err == nil {
		t.Fatal("deletion failure reported success")
	}
	if _, err := s.InputSummary(t.Context(), "target-input"); !errors.Is(err, ErrExpired) {
		t.Fatal("purging data readable", err)
	}
	var remaining int
	if err := s.Pool.QueryRow(t.Context(), `SELECT count(*) FROM fusion_group_material_objects WHERE input_id='target-input'`).Scan(&remaining); err != nil || remaining == 0 {
		t.Fatal("lost durable journal", remaining, err)
	}
	if err := s.put(t.Context(), keys[0], []byte("late private body")); !errors.Is(err, ErrExpired) {
		t.Fatalf("purging input accepted late Put: %v", err)
	}
	bodies.failed = false
	if err := s.DeleteGroupData(t.Context(), "group-a", []string{"execution-a"}, nil); err != nil {
		t.Fatal(err)
	}
	assertMaterialCount(t, s, "target-input", 0)
	for _, key := range keys {
		if _, err := s.Bodies.Get(t.Context(), key, 1024); err == nil {
			t.Fatal("body survived retry", key)
		}
	}
}

func TestMaterialObjectKeyAndPurgeScopeValidation(t *testing.T) {
	for _, key := range []string{"org/group-materials/id/raw/hash", "org/group-materials/id/results/hash", "org/group-materials/inputs/id/hash"} {
		id, err := materialObjectInputID(key)
		if err != nil || id != "id" {
			t.Fatalf("key %s owner=%s err=%v", key, id, err)
		}
	}
	for _, key := range []string{"org/other/id/raw/hash", "org/group-materials/inputs", "org/group-materials/id/arbitrary/hash", "org/group-materials/../raw/hash"} {
		if _, err := materialObjectInputID(key); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid key %s accepted: %v", key, err)
		}
	}
	s := &Service{}
	for _, ids := range [][]string{{""}, {"valid", " "}} {
		if err := s.DeleteGroupData(t.Context(), "group", ids, nil); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
	}
	if err := s.DeleteGroupData(t.Context(), "", nil, nil); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if err := s.DeleteGroupData(t.Context(), "group", nil, nil); err != nil {
		t.Fatal(err)
	}
}

type uncertainPutBodies struct{ testBodies }

func (b uncertainPutBodies) Put(ctx context.Context, key string, raw []byte, kind string) (string, error) {
	digest, err := b.testBodies.Put(ctx, key, raw, kind)
	if err != nil {
		return digest, err
	}
	return digest, errors.New("object Put response lost")
}

func TestUncertainMaterialPutRetainsDurableJournalForDissolution(t *testing.T) {
	s := materialService(t)
	summary, err := s.Enqueue(t.Context(), Scope{ExecutionID: "execution-a", OwnerID: "owner", WorkspaceID: "workspace", ConversationID: "conversation"}, materialSnapshot(), "")
	if err != nil {
		t.Fatal(err)
	}
	s.Bodies = uncertainPutBodies{s.Bodies.(testBodies)}
	key := "org/group-materials/" + summary.InputID + "/raw/" + gc.Digest([]byte("private"))
	if err = s.put(t.Context(), key, []byte("private")); err == nil {
		t.Fatal("uncertain Put reported success")
	}
	var count int
	if err = s.Pool.QueryRow(t.Context(), `SELECT count(*) FROM fusion_group_material_objects WHERE input_id=$1`, summary.InputID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("journal count=%d err=%v", count, err)
	}
	if err = s.DeleteGroupData(t.Context(), "group", []string{"execution-a"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Bodies.Get(t.Context(), key, 1024); err == nil {
		t.Fatal("uncertain Put body leaked")
	}
}
