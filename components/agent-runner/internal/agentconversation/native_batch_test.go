package agentconversation

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestNativeWriterBurstPreservesOrderAndCommitsFinalReply(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := fixture("burst")
	if _, _, err := s.Accept(t.Context(), q, "burst-key"); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID); err != nil {
		t.Fatal(err)
	}
	var batches atomic.Int64
	writer := newNativeEventWriter(t.Context(), func(events []native.Event) error {
		batches.Add(1)
		return s.AppendNativeBatch(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID, events)
	})
	const count = 3072
	for i := 1; i <= count; i++ {
		if err := writer.emit(native.Event{Sequence: uint64(i), Kind: "message", Text: "中"}); err != nil {
			t.Fatal(err)
		}
	}
	final := strings.Repeat("中", count)
	if err := writer.emit(native.Event{Sequence: count + 1, Kind: "completed", Text: final}); err != nil {
		t.Fatal(err)
	}
	if err := writer.close(); err != nil {
		t.Fatal(err)
	}
	events, err := s.NativeTurnEvents(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID)
	if err != nil || len(events) != count+1 {
		t.Fatalf("events=%d err=%v", len(events), err)
	}
	for i, event := range events {
		if event.Sequence != uint64(i+1) {
			t.Fatalf("out of order at %d: %+v", i, event)
		}
	}
	detail, err := s.Detail(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID)
	if err != nil || detail.Turns[0].Status != "succeeded" || len(detail.Messages) != 2 || detail.Messages[1].Text != final {
		t.Fatalf("final projection: %+v %v", detail, err)
	}
	if batches.Load() >= count/2 {
		t.Fatalf("did not batch burst: %d commits", batches.Load())
	}
	t.Logf("%d frames committed in %d transactions", count+1, batches.Load())
}

func TestNativeBatchGapRollsBackAndRetriesAreIdempotent(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := fixture("atomic-native")
	if _, _, err := s.Accept(t.Context(), q, "native-key"); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID); err != nil {
		t.Fatal(err)
	}
	appendFrames := func(events ...native.Event) error {
		return s.AppendNativeBatch(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID, events)
	}
	first := native.Event{Sequence: 1, Kind: "message", Text: "first"}
	if err := appendFrames(first, native.Event{Sequence: 3, Kind: "message", Text: "gap"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("gap: %v", err)
	}
	events, err := s.NativeTurnEvents(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID)
	if err != nil || len(events) != 0 {
		t.Fatalf("partial batch committed: %+v %v", events, err)
	}
	if err := appendFrames(first, first, native.Event{Sequence: 2, Kind: "completed", Text: "first"}); err != nil {
		t.Fatal(err)
	}
	if err := appendFrames(first, native.Event{Sequence: 2, Kind: "completed", Text: "first"}); err != nil {
		t.Fatal(err)
	}
	if err := appendFrames(native.Event{Sequence: 1, Kind: "message", Text: "changed"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("conflicting duplicate: %v", err)
	}
	events, err = s.NativeTurnEvents(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID)
	if err != nil || len(events) != 2 {
		t.Fatalf("duplicate persisted: %+v %v", events, err)
	}
}

func TestNativeWriterFailureAndCancellationAreNotSuccess(t *testing.T) {
	t.Parallel()
	fault := errors.New("storage failed")
	writer := newNativeEventWriter(t.Context(), func([]native.Event) error { return fault })
	if err := writer.emit(native.Event{Sequence: 1, Kind: "completed"}); !errors.Is(err, fault) {
		t.Fatalf("terminal lost failure: %v", err)
	}
	if err := writer.emit(native.Event{Sequence: 2, Kind: "message"}); !errors.Is(err, fault) {
		t.Fatalf("writer recovered after failure: %v", err)
	}
	if err := writer.close(); !errors.Is(err, fault) {
		t.Fatalf("close: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	canceled := newNativeEventWriter(ctx, func([]native.Event) error { return nil })
	// 取消后可能与队列就绪同时可选；入口必须先检查取消。
	if err := canceled.emit(native.Event{Sequence: 1, Kind: "message"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled emit: %v", err)
	}
	if err := canceled.close(); err != nil {
		t.Fatal(fmt.Errorf("close canceled writer: %w", err))
	}
}
