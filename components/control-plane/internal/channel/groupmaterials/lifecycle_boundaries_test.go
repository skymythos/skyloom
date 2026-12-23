package groupmaterials

import (
	"context"
	"errors"
	"testing"

	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

type interruptedDeleteBodies struct {
	testBodies
	failed bool
	calls  int
}

func (b *interruptedDeleteBodies) Delete(ctx context.Context, key string) error {
	b.calls++
	if b.failed && b.calls == 2 {
		return errors.New("object store unavailable")
	}
	return b.testBodies.Delete(ctx, key)
}

func TestCleanupFailureRevokesReadsAndResumesDurableDeletion(t *testing.T) {
	s := materialService(t)
	q := Scope{ExecutionID: "cleanup", OwnerID: "owner", WorkspaceID: "ws", ConversationID: "conv"}
	v, err := s.Prepare(t.Context(), q, materialSnapshot(), func(context.Context, gc.Attachment) ([]byte, error) { return wordFixture(t), nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Pool.Exec(t.Context(), `UPDATE fusion_group_material_inputs SET expires_at=now()-interval '1 second' WHERE id=$1`, v.ID); err != nil {
		t.Fatal(err)
	}
	b := &interruptedDeleteBodies{testBodies: s.Bodies.(testBodies), failed: true}
	s.Bodies = b
	if err = s.Cleanup(t.Context()); err == nil {
		t.Fatal("failed deletion reported success")
	}
	if _, err = s.InputSummary(t.Context(), v.ID); !errors.Is(err, ErrExpired) {
		t.Fatal("purging input remained visible as ready", err)
	}
	if _, err = s.Input(t.Context(), v.ID); !errors.Is(err, ErrExpired) {
		t.Fatal("purging cache readable", err)
	}
	var remaining int
	if err = s.Pool.QueryRow(t.Context(), `SELECT count(*) FROM fusion_group_material_objects WHERE input_id=$1`, v.ID).Scan(&remaining); err != nil || remaining == 0 {
		t.Fatal("lost durable deletion receipt", remaining, err)
	}
	b.failed = false
	if err = s.Cleanup(t.Context()); err != nil {
		t.Fatal("cleanup retry failed", err)
	}
	if err = s.Cleanup(t.Context()); err != nil {
		t.Fatal("cleanup not idempotent", err)
	}
	if err = s.Pool.QueryRow(t.Context(), `SELECT count(*) FROM fusion_group_material_objects WHERE input_id=$1`, v.ID).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatal("objects not deleted", remaining, err)
	}
	for _, key := range []string{"knowledge/report", "org/group-materials/inputs", "org/group-materials"} {
		if err = s.journalObject(t.Context(), key); !errors.Is(err, ErrInvalid) {
			t.Fatal("unmanaged object journaled", key, err)
		}
	}
}

func TestQueuedInputRejectsDamagedRequestsAndForeignRetryOwner(t *testing.T) {
	s := materialService(t)
	q := Scope{ExecutionID: "queued", OwnerID: "owner", WorkspaceID: "ws", ConversationID: "conv"}
	v, err := s.Enqueue(t.Context(), q, materialSnapshot(), "")
	if err != nil {
		t.Fatal(err)
	}
	other := q
	other.OwnerID = "foreign"
	if _, err = s.Retry(t.Context(), other, v.InputID, "retry"); err == nil {
		t.Fatal("foreign owner retried materials")
	}
	if _, err = s.Pool.Exec(t.Context(), `UPDATE fusion_group_material_inputs SET request='"damaged"' WHERE id=$1`, v.InputID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.InputSummary(t.Context(), v.InputID); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err = s.ProcessQueued(t.Context(), v.InputID, nil); !errors.Is(err, ErrInvalid) {
		t.Fatal("damaged request parsed", err)
	}
	if _, err = s.Retry(t.Context(), q, v.InputID, "retry"); !errors.Is(err, ErrInvalid) {
		t.Fatal("damaged request expanded", err)
	}
	if _, err = s.InputSummary(t.Context(), "missing"); err == nil {
		t.Fatal("missing input hidden")
	}
	if _, err = s.ProcessQueued(t.Context(), "missing", nil); err == nil {
		t.Fatal("missing input parsed")
	}
	snap := materialSnapshot()
	snap.Messages[0].Attachments[0].ResourceKey = ""
	if _, err = s.Enqueue(t.Context(), q, snap, ""); err == nil {
		t.Fatal("unverifiable source accepted")
	}
}

func TestMaterialStorageOutageNeverReportsSuccessfulQueueOrDeletion(t *testing.T) {
	s := materialService(t)
	s.Pool.Close()
	if _, err := s.Enqueue(t.Context(), Scope{}, materialSnapshot(), ""); err == nil {
		t.Fatal("work queued without storage")
	}
	if _, err := s.Input(t.Context(), "input"); err == nil {
		t.Fatal("read succeeded without storage")
	}
	if err := s.Cleanup(t.Context()); err == nil {
		t.Fatal("deletion succeeded without storage")
	}
	if err := s.clearObjects(t.Context(), "input", func(context.Context, string) error { t.Fatal("outage deleted unknown key"); return nil }); err == nil {
		t.Fatal("journal failure ignored")
	}
	if err := s.progressStates(t.Context(), &gc.MaterialSummary{InputID: "input"}); err == nil {
		t.Fatal("progress disappeared without error")
	}
}
