package transcriptstore

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"testing"
	"time"
)

func TestFrameCodecRoundTripAndCorruptionDetection(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 11, 18, 1, 0, 0, 123456000, time.UTC)
	rec := EventRecord{
		Seq:        7,
		ObservedAt: now,
		Stream:     "stdout",
		Kind:       "acp.message",
		Payload:    json.RawMessage(`{"text":"hello"}`),
	}
	var buf bytes.Buffer
	n, err := encodeFrame(&buf, rec, DefaultMaxRecordBytes)
	if err != nil || n != buf.Len() {
		t.Fatalf("encodeFrame: n=%d buf=%d err=%v", n, buf.Len(), err)
	}

	got, err := decodeNextFrame(bytes.NewReader(buf.Bytes()), DefaultMaxRecordBytes)
	if err != nil {
		t.Fatalf("decodeNextFrame: %v", err)
	}
	if got.Seq != 7 || !got.ObservedAt.Equal(now) || got.Stream != "stdout" || got.Kind != "acp.message" || string(got.Payload) != `{"text":"hello"}` {
		t.Fatalf("decoded mismatch: %+v", got)
	}

	// Clean EOF after last record.
	_, err = decodeNextFrame(bytes.NewReader(nil), DefaultMaxRecordBytes)
	if !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF on empty reader, got %v", err)
	}

	// Flip a payload bit -> must fail CRC32C check.
	corrupted := bytes.Clone(buf.Bytes())
	corrupted[len(corrupted)-6] ^= 0x01
	if _, err := decodeNextFrame(bytes.NewReader(corrupted), DefaultMaxRecordBytes); !errors.Is(err, ErrCorruptSegment) {
		t.Fatalf("expected ErrCorruptSegment on bit flip, got %v", err)
	}

	// Corrupt magic header.
	badMagic := bytes.Clone(buf.Bytes())
	badMagic[0] = 'X'
	if _, err := decodeNextFrame(bytes.NewReader(badMagic), DefaultMaxRecordBytes); !errors.Is(err, ErrCorruptSegment) {
		t.Fatalf("expected ErrCorruptSegment on bad magic, got %v", err)
	}

	// Exceed MaxRecordBytes on encode.
	if _, err := encodeFrame(&buf, EventRecord{Seq: 8, Payload: make([]byte, 32)}, 16); !errors.Is(err, ErrRecordTooLarge) {
		t.Fatalf("expected ErrRecordTooLarge, got %v", err)
	}
}
