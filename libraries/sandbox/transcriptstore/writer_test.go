package transcriptstore_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

func TestStreamWriterMultiSegmentTwoPhaseAndReplay(t *testing.T) {
	t.Parallel()

	sink := transcriptstore.NewMemoryBlobSink()
	index := transcriptstore.NewMemoryIndexStore()
	fixedTime := time.Date(2026, 11, 18, 2, 0, 0, 0, time.UTC)

	key := transcriptstore.CorrelationKey{
		WorkspaceID:        "ws-1",
		RunID:              "run-1",
		NodeID:             "node-code",
		Attempt:            1,
		WriterEpoch:        1,
		SandboxIncarnation: 1,
	}

	writer, err := transcriptstore.NewStreamWriter(transcriptstore.WriterConfig{
		Key:                         key,
		BlobSink:                    sink,
		IndexStore:                  index,
		MaxCompressedSegmentBytes:   1 << 20,
		MaxUncompressedSegmentBytes: 256, // force frequent segment splits
		Sanitize: func(r transcriptstore.EventRecord) (transcriptstore.EventRecord, error) {
			r.Payload = json.RawMessage(strings.ReplaceAll(string(r.Payload), "sk-secret", "[REDACTED]"))
			return r, nil
		},
		Clock: func() time.Time { return fixedTime },
	})
	if err != nil {
		t.Fatalf("NewStreamWriter: %v", err)
	}

	for i := range 12 {
		seq, err := writer.Append(t.Context(), transcriptstore.EventRecord{
			Stream:  "acp",
			Kind:    "delta",
			Payload: json.RawMessage(fmt.Sprintf(`{"i":%d,"tok":"sk-secret"}`, i)),
		})
		if err != nil {
			t.Fatalf("Append %d: %v", i, err)
		}
		if seq != uint64(i+1) {
			t.Fatalf("unexpected seq %d want %d", seq, i+1)
		}
	}
	if err := writer.Close(t.Context()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Second Close is idempotent.
	if err := writer.Close(t.Context()); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, err := writer.Append(t.Context(), transcriptstore.EventRecord{}); !errors.Is(err, transcriptstore.ErrWriterClosed) {
		t.Fatalf("expected ErrWriterClosed after Close, got %v", err)
	}

	segments, err := index.ListSegments(t.Context(), "ws-1", "run-1", "node-code", 1)
	if err != nil {
		t.Fatalf("ListSegments: %v", err)
	}
	if len(segments) < 2 {
		t.Fatalf("expected multiple segments for replay test, got %d", len(segments))
	}

	// Replay from seq 8 onward should skip early segments and resume strictly at seq=8.
	var replayed []transcriptstore.EventRecord
	err = transcriptstore.Replay(t.Context(), sink, segments, 8, 0, func(rec transcriptstore.EventRecord) error {
		replayed = append(replayed, rec)
		return nil
	})
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if len(replayed) != 5 || replayed[0].Seq != 8 || replayed[len(replayed)-1].Seq != 12 {
		t.Fatalf("unexpected replayed slice len=%d first=%+v", len(replayed), replayed)
	}
	for _, rec := range replayed {
		if strings.Contains(string(rec.Payload), "sk-secret") {
			t.Fatalf("sanitizer failed to redact payload: %s", string(rec.Payload))
		}
	}
}

func TestTwoPhaseCommitAndEpochFencing(t *testing.T) {
	t.Parallel()

	t.Run("PutSegmentFailureLeavesZeroIndexRows", func(t *testing.T) {
		t.Parallel()
		sink := transcriptstore.NewMemoryBlobSink()
		index := transcriptstore.NewMemoryIndexStore()
		putBoom := errors.New("s3 unavailable")
		sink.SetPutError(putBoom)

		key := transcriptstore.CorrelationKey{WorkspaceID: "ws", RunID: "r1", NodeID: "n1", Attempt: 0, WriterEpoch: 1}
		writer, err := transcriptstore.NewStreamWriter(transcriptstore.WriterConfig{
			Key: key, BlobSink: sink, IndexStore: index,
		})
		if err != nil {
			t.Fatalf("NewStreamWriter: %v", err)
		}
		if _, err := writer.Append(t.Context(), transcriptstore.EventRecord{Payload: []byte(`{"k":1}`)}); err != nil {
			t.Fatalf("Append: %v", err)
		}
		if err := writer.Flush(t.Context()); !errors.Is(err, putBoom) {
			t.Fatalf("expected put error, got %v", err)
		}
		if err := writer.Flush(t.Context()); !errors.Is(err, transcriptstore.ErrWriterPoisoned) {
			t.Fatalf("expected ErrWriterPoisoned on subsequent Flush, got %v", err)
		}
		segs, err := index.ListSegments(t.Context(), "ws", "r1", "n1", 0)
		if err != nil || len(segs) != 0 {
			t.Fatalf("expected 0 committed segments after S3 failure, got %d (err=%v)", len(segs), err)
		}
	})

	t.Run("StaleZombieWriterIsFencedOnIndexCommit", func(t *testing.T) {
		t.Parallel()
		sink := transcriptstore.NewMemoryBlobSink()
		index := transcriptstore.NewMemoryIndexStore()
		oldKey := transcriptstore.CorrelationKey{WorkspaceID: "ws", RunID: "r2", NodeID: "n1", Attempt: 1, WriterEpoch: 1}
		newKey := transcriptstore.CorrelationKey{WorkspaceID: "ws", RunID: "r2", NodeID: "n1", Attempt: 1, WriterEpoch: 2}

		zombie, err := transcriptstore.NewStreamWriter(transcriptstore.WriterConfig{
			Key: oldKey, BlobSink: sink, IndexStore: index,
		})
		if err != nil {
			t.Fatalf("NewStreamWriter zombie: %v", err)
		}
		_, _ = zombie.Append(t.Context(), transcriptstore.EventRecord{Payload: []byte(`{"stale":true}`)})

		// New worker takes lease with epoch 2.
		index.FenceRun("ws", "r2", 2)
		active, err := transcriptstore.NewStreamWriter(transcriptstore.WriterConfig{
			Key: newKey, BlobSink: sink, IndexStore: index,
		})
		if err != nil {
			t.Fatalf("NewStreamWriter active: %v", err)
		}
		if _, err := active.Append(t.Context(), transcriptstore.EventRecord{Payload: []byte(`{"fresh":true}`)}); err != nil {
			t.Fatalf("active Append: %v", err)
		}
		if err := active.Close(t.Context()); err != nil {
			t.Fatalf("active Close: %v", err)
		}

		// Zombie flush hits ErrStaleEpoch and leaves index clean.
		if err := zombie.Flush(t.Context()); !errors.Is(err, transcriptstore.ErrStaleEpoch) {
			t.Fatalf("expected ErrStaleEpoch for zombie writer, got %v", err)
		}
		segs, _ := index.ListSegments(t.Context(), "ws", "r2", "n1", 1)
		if len(segs) != 1 || segs[0].Key.WriterEpoch != 2 {
			t.Fatalf("expected only epoch 2 segment in index, got %+v", segs)
		}
	})
}

func TestSequenceOrderAndSHA256TamperChecks(t *testing.T) {
	t.Parallel()

	sink := transcriptstore.NewMemoryBlobSink()
	index := transcriptstore.NewMemoryIndexStore()
	key := transcriptstore.CorrelationKey{WorkspaceID: "ws", RunID: "r3", NodeID: "n1", Attempt: 1, WriterEpoch: 1}
	writer, err := transcriptstore.NewStreamWriter(transcriptstore.WriterConfig{
		Key: key, BlobSink: sink, IndexStore: index,
	})
	if err != nil {
		t.Fatalf("NewStreamWriter: %v", err)
	}
	if _, err := writer.Append(t.Context(), transcriptstore.EventRecord{Seq: 99, Payload: []byte(`{}`)}); !errors.Is(err, transcriptstore.ErrSequenceOutOfOrder) {
		t.Fatalf("expected ErrSequenceOutOfOrder, got %v", err)
	}
	if _, err := writer.Append(t.Context(), transcriptstore.EventRecord{Payload: []byte(`{"ok":1}`)}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if err := writer.Close(t.Context()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	segs, _ := index.ListSegments(t.Context(), "ws", "r3", "n1", 1)
	if len(segs) != 1 {
		t.Fatalf("expected 1 segment, got %d", len(segs))
	}
	// Replace SHA256 expectation to trigger digest mismatch even if zstd stream is valid.
	segs[0].SHA256 = strings.Repeat("0", 64)
	err = transcriptstore.Replay(t.Context(), sink, segs, 0, 0, func(_ transcriptstore.EventRecord) error { return nil })
	if !errors.Is(err, transcriptstore.ErrCorruptSegment) {
		t.Fatalf("expected ErrCorruptSegment on SHA256 mismatch, got %v", err)
	}

	// Verify invalid keys are rejected.
	badKey := key
	badKey.RunID = "../escape"
	if err := badKey.Validate(); !errors.Is(err, transcriptstore.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument on path traversal key, got %v", err)
	}
	// Ensure MemoryBlobSink Get on missing object returns ErrObjectNotFound.
	if _, err := sink.GetSegment(t.Context(), "missing-key"); !errors.Is(err, transcriptstore.ErrObjectNotFound) {
		t.Fatalf("expected ErrObjectNotFound, got %v", err)
	}
	if len(sink.Keys()) != 1 || !bytes.Contains([]byte(sink.Keys()[0]), []byte("epoch-1-seg-000000.journal.zst")) {
		t.Fatalf("unexpected keys in sink: %v", sink.Keys())
	}
}

func TestStreamWriterAllowMonotonicSeq(t *testing.T) {
	t.Parallel()

	sink := transcriptstore.NewMemoryBlobSink()
	index := transcriptstore.NewMemoryIndexStore()
	key := transcriptstore.CorrelationKey{WorkspaceID: "ws", RunID: "r-mono", NodeID: "n1", Attempt: 1, WriterEpoch: 1}
	writer, err := transcriptstore.NewStreamWriter(transcriptstore.WriterConfig{
		Key:               key,
		BlobSink:          sink,
		IndexStore:        index,
		StartSeq:          1,
		AllowMonotonicSeq: true,
	})
	if err != nil {
		t.Fatalf("NewStreamWriter: %v", err)
	}
	for _, seq := range []uint64{2, 5, 9} {
		if _, err := writer.Append(t.Context(), transcriptstore.EventRecord{
			Seq:     seq,
			Stream:  "stdout",
			Kind:    "acp.frame",
			Payload: []byte(`{"ok":true}`),
		}); err != nil {
			t.Fatalf("Append(%d): %v", seq, err)
		}
	}
	for _, bad := range []uint64{9, 7} {
		if _, err := writer.Append(t.Context(), transcriptstore.EventRecord{
			Seq:     bad,
			Payload: []byte(`{}`),
		}); !errors.Is(err, transcriptstore.ErrSequenceOutOfOrder) {
			t.Fatalf("Append(%d) expected ErrSequenceOutOfOrder, got %v", bad, err)
		}
	}
	if err := writer.Close(t.Context()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	segs, err := index.ListSegments(t.Context(), "ws", "r-mono", "n1", 1)
	if err != nil || len(segs) != 1 {
		t.Fatalf("ListSegments segs=%+v err=%v", segs, err)
	}
	var got []uint64
	if err := transcriptstore.Replay(t.Context(), sink, segs, 0, 0, func(r transcriptstore.EventRecord) error {
		got = append(got, r.Seq)
		return nil
	}); err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if len(got) != 3 || got[0] != 2 || got[1] != 5 || got[2] != 9 {
		t.Fatalf("replayed seqs = %v, want [2 5 9]", got)
	}
}
