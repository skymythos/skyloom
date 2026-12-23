package transcriptstore_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	"github.com/klauspost/compress/zstd"
)

func TestStreamWriterOffloadsPayloadsAbove16KiBToCASAndResolvesViaReadCASOrSegment(t *testing.T) {
	t.Parallel()

	blobs := transcriptstore.NewMemoryBlobSink()
	index := transcriptstore.NewMemoryIndexStore()
	key := transcriptstore.CorrelationKey{WorkspaceID: "ws-cas", RunID: "run-cas", NodeID: "n1", Attempt: 1, WriterEpoch: 1}

	writer, err := transcriptstore.NewStreamWriter(transcriptstore.WriterConfig{
		Key: key, BlobSink: blobs, IndexStore: index,
		Sanitize: func(rec transcriptstore.EventRecord) (transcriptstore.EventRecord, error) {
			rec.Payload = []byte(strings.ReplaceAll(string(rec.Payload), "sk-secret", "[REDACTED]"))
			return rec, nil
		},
	})
	if err != nil {
		t.Fatalf("NewStreamWriter: %v", err)
	}

	largeText := "secret=sk-secret;" + strings.Repeat("A", 20*1024)
	largeJSON, _ := json.Marshal(map[string]string{"line": largeText})
	if _, err := writer.Append(t.Context(), transcriptstore.EventRecord{Stream: "stdout", Kind: "acp.frame", Payload: largeJSON}); err != nil {
		t.Fatalf("Append large: %v", err)
	}
	smallJSON := json.RawMessage(`{"line":"tiny"}`)
	if _, err := writer.Append(t.Context(), transcriptstore.EventRecord{Stream: "stdout", Kind: "acp.frame", Payload: smallJSON}); err != nil {
		t.Fatalf("Append small: %v", err)
	}
	if err := writer.Close(t.Context()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	segs, _ := index.ListSegments(t.Context(), "ws-cas", "run-cas", "n1", 1)
	var replayed []transcriptstore.EventRecord
	if err := transcriptstore.Replay(t.Context(), blobs, segs, 1, 0, func(rec transcriptstore.EventRecord) error {
		replayed = append(replayed, rec)
		return nil
	}); err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if len(replayed) != 2 || string(replayed[1].Payload) != string(smallJSON) {
		t.Fatalf("unexpected replayed records: len=%d", len(replayed))
	}

	var ptr transcriptstore.CASPointerPayload
	if err := json.Unmarshal(replayed[0].Payload, &ptr); err != nil {
		t.Fatalf("expected CASPointerPayload in frame 1, got %s (%v)", replayed[0].Payload, err)
	}
	if !strings.HasPrefix(ptr.CASObjectKey, "cas/ws-cas/sha256/") || ptr.Encoding != "zstd" {
		t.Fatalf("unexpected CAS pointer: %#v", ptr)
	}
	if strings.Contains(ptr.Preview, "sk-secret") {
		t.Fatalf("secret leaked into CAS pointer preview: %q", ptr.Preview)
	}

	// Verify both key form and JSON pointer form resolve cleanly and reject tampered blobs.
	resolvedByKey, err := transcriptstore.ReadCASOrSegment(t.Context(), blobs, ptr.CASRef)
	if err != nil {
		t.Fatalf("ReadCASOrSegment(key): %v", err)
	}
	resolvedByJSON, err := transcriptstore.ReadCASOrSegment(t.Context(), blobs, string(replayed[0].Payload))
	if err != nil {
		t.Fatalf("ReadCASOrSegment(json): %v", err)
	}
	if string(resolvedByKey) != string(resolvedByJSON) || !strings.Contains(string(resolvedByKey), "[REDACTED]") || strings.Contains(string(resolvedByKey), "sk-secret") {
		t.Fatalf("unexpected CAS resolved content: %s", resolvedByKey)
	}
	sum := sha256.Sum256(resolvedByKey)
	if hex.EncodeToString(sum[:]) != ptr.ContentSHA256 {
		t.Fatalf("SHA mismatch: %s != %s", hex.EncodeToString(sum[:]), ptr.ContentSHA256)
	}

	if err := blobs.PutSegment(t.Context(), ptr.CASObjectKey, []byte("not-zstd")); err != nil {
		t.Fatal(err)
	}
	if _, err := transcriptstore.ReadCASOrSegment(t.Context(), blobs, string(replayed[0].Payload)); !errors.Is(err, transcriptstore.ErrCorruptSegment) {
		t.Fatalf("expected ErrCorruptSegment on corrupt CAS blob, got %v", err)
	}
}

func TestStreamWriterRejectsOversizedRecordBeforeCASUpload(t *testing.T) {
	t.Parallel()

	blobs := transcriptstore.NewMemoryBlobSink()
	index := transcriptstore.NewMemoryIndexStore()
	writer, err := transcriptstore.NewStreamWriter(transcriptstore.WriterConfig{
		Key:                     transcriptstore.CorrelationKey{WorkspaceID: "ws-limit", RunID: "run-limit", NodeID: "n1", Attempt: 1, WriterEpoch: 1},
		BlobSink:                blobs,
		IndexStore:              index,
		MaxRecordBytes:          128,
		CASInlineThresholdBytes: 32,
	})
	if err != nil {
		t.Fatalf("NewStreamWriter: %v", err)
	}
	defer func() { _ = writer.Close(t.Context()) }()

	oversized := `{"line":"` + strings.Repeat("Z", 256) + `"}`
	_, err = writer.Append(t.Context(), transcriptstore.EventRecord{Stream: "stdout", Kind: "acp.frame", Payload: []byte(oversized)})
	if !errors.Is(err, transcriptstore.ErrRecordTooLarge) {
		t.Fatalf("expected ErrRecordTooLarge, got %v", err)
	}
	if keys := blobs.Keys(); len(keys) != 0 {
		t.Fatalf("expected zero orphaned CAS objects on rejected record, got %v", keys)
	}
}

func TestReadCASOrSegmentRejectsDecompressionBomb(t *testing.T) {
	t.Parallel()

	blobs := transcriptstore.NewMemoryBlobSink()
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedFastest))
	if err != nil {
		t.Fatalf("zstd.NewWriter: %v", err)
	}
	huge := bytes.Repeat([]byte{0}, transcriptstore.MaxCASObjectBytes+4096)
	compressed := enc.EncodeAll(huge, nil)
	_ = enc.Close()

	const bombKey = "cas/ws-bomb/sha256/bomb.zst"
	if err := blobs.PutSegment(t.Context(), bombKey, compressed); err != nil {
		t.Fatalf("PutSegment: %v", err)
	}
	_, err = transcriptstore.ReadCASOrSegment(t.Context(), blobs, bombKey)
	if !errors.Is(err, transcriptstore.ErrRecordTooLarge) {
		t.Fatalf("expected ErrRecordTooLarge on decompressed CAS bomb, got %v", err)
	}
}
