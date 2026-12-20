package groupcontext

import (
	"errors"
	"path/filepath"
	"testing"

	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

func snapshot(n, revision int64) gc.Snapshot {
	s := gc.Snapshot{GroupChatID: "group", TopicID: "topic", Generation: "log-opaque", AudienceRevision: revision, ProjectionScope: "group:group:history:1", CutoffSeq: n, HistoryFrom: 1, Messages: []gc.Event{}}
	for i := int64(1); i <= n; i++ {
		text := "shared"
		s.Messages = append(s.Messages, gc.Event{MessageID: string(rune('a' + i)), Seq: i, Revision: 1, Text: text, Digest: gc.Digest([]byte(text))})
	}
	s.Digest = gc.SnapshotDigest(s)
	s.SnapshotID = s.Digest
	return s
}
func TestDurableProjectionFreezeAndFences(t *testing.T) {
	path, pathErr := filepath.EvalSymlinks(t.TempDir())
	if pathErr != nil {
		t.Fatal(pathErr)
	}
	s, e := Open(path, "alice")
	if e != nil {
		t.Fatal(e)
	}
	b := gc.Binding{OwnerID: "alice", ConsumerID: "conversation", RuntimeGeneration: "instance-1"}
	ctx := t.Context()
	if e = s.Activate(ctx, b); e != nil {
		t.Fatal(e)
	}
	one := snapshot(1, 1)
	ack, e := s.Apply(ctx, one, b)
	if e != nil || ack.AppliedSeq != 1 {
		t.Fatalf("apply: %+v %v", ack, e)
	}
	if _, e = s.Freeze(ctx, "turn-1", b, one.SnapshotID); e != nil {
		t.Fatal(e)
	}
	two := snapshot(2, 1)
	if _, e = s.Apply(ctx, two, b); e != nil {
		t.Fatal(e)
	}
	old, e := s.Freeze(ctx, "turn-1", b, one.SnapshotID)
	if e != nil || old.CutoffSeq != 1 {
		t.Fatalf("in-flight changed: %+v %v", old, e)
	}
	if _, e = s.Freeze(ctx, "turn-1", b, two.SnapshotID); !errors.Is(e, ErrConflict) {
		t.Fatalf("turn can change snapshot: %v", e)
	}
	if _, e = s.Apply(ctx, one, b); !errors.Is(e, ErrConflict) {
		t.Fatalf("out-of-order rollback: %v", e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	s, e = Open(path, "alice")
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if _, e = s.Freeze(ctx, "turn-1", b, one.SnapshotID); e != nil {
		t.Fatalf("restart lost freeze: %v", e)
	}
	if _, e = Open(path, "bob"); !errors.Is(e, ErrForbidden) {
		t.Fatalf("wrong owner read: %v", e)
	}
	bad := two
	bad.Messages = append([]gc.Event(nil), two.Messages...)
	bad.Messages[0].Text = "tampered"
	if _, e = s.Apply(ctx, bad, b); !errors.Is(e, ErrWaitingContext) {
		t.Fatalf("corrupted snapshot: %v", e)
	}
	fresh := b
	fresh.RuntimeGeneration = "instance-2"
	if e = s.Activate(ctx, fresh); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Apply(ctx, two, b); !errors.Is(e, ErrForbidden) {
		t.Fatalf("old instance: %v", e)
	}
	newer := snapshot(2, 2)
	if _, e = s.Apply(ctx, newer, fresh); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Apply(ctx, two, fresh); !errors.Is(e, ErrConflict) {
		t.Fatalf("old authorization: %v", e)
	}
	if _, e = s.Freeze(ctx, "turn-1", fresh, one.SnapshotID); !errors.Is(e, ErrWaitingContext) {
		t.Fatalf("revoked historical freeze leaked: %v", e)
	}
	if e = s.Invalidate(ctx, fresh, "group"); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Freeze(ctx, "turn-2", fresh, newer.SnapshotID); !errors.Is(e, ErrWaitingContext) {
		t.Fatalf("invalidate leaves admission: %v", e)
	}
}

func TestSummaryReferencesMustMatchCoverage(t *testing.T) {
	path, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	s, e := Open(path, "owner")
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	b := gc.Binding{OwnerID: "owner", ConsumerID: "consumer", RuntimeGeneration: "opaque"}
	if e = s.Activate(t.Context(), b); e != nil {
		t.Fatal(e)
	}
	snap := snapshot(2, 1)
	first := snap.Messages[0]
	snap.Messages = snap.Messages[1:]
	snap.Summary = "旧消息摘录"
	snap.SummaryPolicy = "excerpt-v1"
	snap.SummaryThrough = 1
	snap.SummaryReferences = []gc.MessageReference{{MessageID: first.MessageID, Revision: 1, Seq: 1, Digest: first.Digest}}
	snap.Digest = gc.SnapshotDigest(snap)
	snap.SnapshotID = snap.Digest
	if _, e = s.Apply(t.Context(), snap, b); e != nil {
		t.Fatal(e)
	}
	snap.SummaryThrough = 2
	snap.Digest = gc.SnapshotDigest(snap)
	snap.SnapshotID = snap.Digest
	if _, e = s.Apply(t.Context(), snap, b); !errors.Is(e, ErrWaitingContext) {
		t.Fatalf("unsupported summary coverage: %v", e)
	}
}
