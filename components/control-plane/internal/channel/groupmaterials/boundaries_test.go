package groupmaterials

import (
	"context"
	"errors"
	"strings"
	"testing"

	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

type rejectedBodies struct {
	Bodies
	read bool
}

func (b rejectedBodies) Put(context.Context, string, []byte, string) (string, error) {
	return "", errors.New("object unavailable")
}
func (b rejectedBodies) Get(ctx context.Context, key string, n int64) ([]byte, error) {
	if b.read {
		return nil, errors.New("object unavailable")
	}
	return b.Bodies.Get(ctx, key, n)
}

func TestMaterialStoreFailuresAndRawIntegrityCannotBecomeSuccessfulInput(t *testing.T) {
	s := materialService(t)
	q := Scope{ExecutionID: "e", OwnerID: "owner", WorkspaceID: "ws", ConversationID: "conv"}
	snap := materialSnapshot()
	original := s.Bodies
	s.Bodies = rejectedBodies{Bodies: original}
	if _, err := s.Prepare(t.Context(), q, snap, func(context.Context, gc.Attachment) ([]byte, error) { return wordFixture(t), nil }); err == nil {
		t.Fatal("uncommitted object accepted")
	}
	s.Bodies = original
	if _, err := s.raw(t.Context(), "input", "token", gc.Material{}, nil, checkpoint{RawKey: "missing", RawDigest: "expected"}); err == nil {
		t.Fatal("missing raw accepted")
	}
	if _, err := s.Bodies.Put(t.Context(), "tampered", []byte("changed"), ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.raw(t.Context(), "input", "token", gc.Material{}, nil, checkpoint{RawKey: "tampered", RawDigest: "expected"}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := s.readResult(t.Context(), checkpoint{ResultKey: "tampered", ResultDigest: "expected"}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := s.readResult(t.Context(), checkpoint{ResultKey: "missing"}); err == nil {
		t.Fatal("missing parse result accepted")
	}
	s.Bodies = rejectedBodies{Bodies: original, read: true}
	if _, err := s.readInput(t.Context(), "existing", "digest"); err == nil {
		t.Fatal("read failure accepted")
	}
	s.Bodies = original
	s.Pool.Close()
	if err := s.Migrate(t.Context()); err == nil {
		t.Fatal("closed database accepted")
	}
	if _, err := s.Prepare(t.Context(), q, snap, func(context.Context, gc.Attachment) ([]byte, error) { return nil, nil }); err == nil {
		t.Fatal("missing metadata accepted")
	}
	if _, err := s.process(t.Context(), "input", "token", gc.Material{}, nil); err == nil {
		t.Fatal("closed metadata accepted")
	}
	if _, err := s.downloadRaw(t.Context(), "input", "token", gc.Material{}, nil); err == nil {
		t.Fatal("closed checkpoint accepted")
	}
	if _, err := s.Summary(t.Context(), "input"); err == nil {
		t.Fatal("missing summary accepted")
	}
}

func TestMaterialSelectionUsesActualVisibleSnapshotAndRespectsCountBudget(t *testing.T) {
	snap := materialSnapshot()
	snap.Messages = append(snap.Messages, snap.Messages[0], gc.Event{Deleted: true, Attachments: []gc.Attachment{{ID: "deleted"}}})
	items, err := selected(snap)
	if err != nil || len(items) != 2 {
		t.Fatalf("%+v %v", items, err)
	}
	for i := range 21 {
		snap.Messages = append(snap.Messages, gc.Event{Attachments: []gc.Attachment{{ID: strings.Repeat("x", i+1)}}})
	}
	if _, err = selected(snap); !errors.Is(err, ErrLimit) {
		t.Fatal(err)
	}
	if Prompt(gc.MaterialInput{}) != "" {
		t.Fatal("empty materials changed original turn")
	}
	if got := runtimePath("input", gc.Material{Attachment: gc.Attachment{ID: "id"}, MediaType: "application/pdf"}); !strings.HasSuffix(got, ".pdf") {
		t.Fatal(got)
	}
	if got := runtimePath("input", gc.Material{Attachment: gc.Attachment{ID: "id"}, MediaType: "image/jpeg"}); !strings.HasSuffix(got, ".jpg") {
		t.Fatal(got)
	}
	if got := runtimePath("input", gc.Material{Attachment: gc.Attachment{ID: "id"}, MediaType: "image/webp"}); !strings.HasSuffix(got, ".webp") {
		t.Fatal(got)
	}
}
