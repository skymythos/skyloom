package sessionjournal

import (
	"errors"
	"os"
	"testing"
)

func closeJournal(t *testing.T, j *Journal) {
	t.Helper()
	if err := j.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func buildFrame(seq, batchID uint64, count, index uint32, payload []byte) []byte {
	var header [headerSize]byte
	fillHeader(header[:], seq, batchID, count, index, payload)
	return append(header[:], payload...)
}

func writeFrames(t *testing.T, path string, frames ...[]byte) {
	t.Helper()
	var out []byte
	for _, frame := range frames {
		out = append(out, frame...)
	}
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatalf("write frames: %v", err)
	}
}

func TestRecoveryTruncatesIncompleteTail(t *testing.T) {
	payloadA := []byte(`{"batch":"a"}`)
	payloadsB := [][]byte{[]byte(`{"batch":"b","i":0}`), []byte(`{"batch":"b","i":1}`), []byte(`{"batch":"b","i":2}`)}
	for _, tc := range tailDamageCases(payloadsB) {
		t.Run(tc.name, func(t *testing.T) {
			runTailDamageCase(t, tc, payloadA, payloadsB)
		})
	}
}

type tailDamageCase struct {
	name   string
	withB  bool
	damage func(path string, batchAEnd int64, batchB []RecordPosition) error
}

func tailDamageCases(payloadsB [][]byte) []tailDamageCase {
	return []tailDamageCase{
		{
			name:  "partial header",
			withB: false,
			damage: func(path string, _ int64, _ []RecordPosition) error {
				f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
				if err != nil {
					return err
				}
				if _, err := f.Write([]byte("torn-head")); err != nil {
					_ = f.Close()
					return err
				}
				return f.Close()
			},
		},
		{
			name:  "partial payload",
			withB: true,
			damage: func(path string, _ int64, batchB []RecordPosition) error {
				cut := batchB[0].Offset + headerSize + int64(len(payloadsB[0]))/2
				return os.Truncate(path, cut)
			},
		},
		{
			name:  "record boundary mid batch",
			withB: true,
			damage: func(path string, _ int64, batchB []RecordPosition) error {
				return os.Truncate(path, batchB[1].Offset)
			},
		},
	}
}

func runTailDamageCase(t *testing.T, tc tailDamageCase, payloadA []byte, payloadsB [][]byte) {
	t.Helper()
	path := testPath(t)
	j := openTest(t, path, Options{})
	mustAppendBatch(t, j, payloadA)
	batchAEnd, batchB := appendOptionalBatchB(t, j, tc.withB, payloadsB, payloadA)
	closeJournal(t, j)
	if err := tc.damage(path, batchAEnd, batchB); err != nil {
		t.Fatalf("damage: %v", err)
	}
	assertRecoveredPrefix(t, path, batchAEnd, payloadA)
}

func appendOptionalBatchB(t *testing.T, j *Journal, withB bool, payloadsB [][]byte, payloadA []byte) (int64, []RecordPosition) {
	t.Helper()
	if !withB {
		return int64(headerSize) + int64(len(payloadA)), nil
	}
	positions := mustAppendBatch(t, j, payloadsB...)
	return positions[0].Offset, positions
}

func assertRecoveredPrefix(t *testing.T, path string, wantEnd int64, payloadA []byte) {
	t.Helper()
	reopened, err := Open(path, Options{})
	if err != nil {
		t.Fatalf("Open recovered log: %v", err)
	}
	defer func() { _ = reopened.Close() }()
	if got := reopened.NextSequence(); got != 1 {
		t.Fatalf("NextSequence = %d, want 1", got)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Size() != wantEnd {
		t.Fatalf("file size = %d, want %d", info.Size(), wantEnd)
	}
	records := mustReadAll(t, reopened)
	if len(records) != 1 || string(records[0].Payload) != string(payloadA) {
		t.Fatalf("records after recovery = %+v", records)
	}
	if _, err := reopened.Append([]byte(`{"after":"recovery"}`)); err != nil {
		t.Fatalf("append after recovery: %v", err)
	}
	if got := reopened.NextSequence(); got != 2 {
		t.Fatalf("NextSequence after append = %d", got)
	}
}

func TestRecoveryRejectsCorruption(t *testing.T) {
	cases := []struct {
		name   string
		offset func(positions []RecordPosition) int64
	}{
		{
			name: "payload checksum",
			offset: func(positions []RecordPosition) int64 {
				return positions[0].Offset + headerSize
			},
		},
		{
			name: "header checksum",
			offset: func(positions []RecordPosition) int64 {
				return positions[0].Offset + 8
			},
		},
		{
			name: "middle record",
			offset: func(positions []RecordPosition) int64 {
				return positions[3].Offset + headerSize
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := testPath(t)
			j := openTest(t, path, Options{})
			first := mustAppendBatch(t, j, []byte(`{"batch":1,"i":0}`), []byte(`{"batch":1,"i":1}`))
			second := mustAppendBatch(t, j, []byte(`{"batch":2,"i":0}`), []byte(`{"batch":2,"i":1}`))
			positions := append(first, second...)
			closeJournal(t, j)

			f, err := os.OpenFile(path, os.O_RDWR, 0)
			if err != nil {
				t.Fatalf("open for damage: %v", err)
			}
			at := tc.offset(positions)
			if _, err := f.WriteAt([]byte{0xFF}, at); err != nil {
				_ = f.Close()
				t.Fatalf("damage at %d: %v", at, err)
			}
			if err := f.Close(); err != nil {
				t.Fatalf("close damaged file: %v", err)
			}
			if _, err := Open(path, Options{}); !errors.Is(err, ErrCorrupt) {
				t.Fatalf("Open corrupt log error = %v", err)
			}
		})
	}
}

func TestRecoveryRejectsSequenceGap(t *testing.T) {
	cases := []struct {
		name   string
		frames [][]byte
	}{
		{
			name: "first sequence not zero",
			frames: [][]byte{
				buildFrame(1, 1, 1, 0, []byte(`{}`)),
			},
		},
		{
			name: "gap between records",
			frames: [][]byte{
				buildFrame(0, 0, 1, 0, []byte(`{}`)),
				buildFrame(2, 2, 1, 0, []byte(`{}`)),
			},
		},
		{
			name: "gap inside batch",
			frames: [][]byte{
				buildFrame(0, 0, 2, 0, []byte(`{}`)),
				buildFrame(2, 0, 2, 1, []byte(`{}`)),
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := testPath(t)
			writeFrames(t, path, tc.frames...)
			if _, err := Open(path, Options{}); !errors.Is(err, ErrSequenceGap) {
				t.Fatalf("Open sequence gap error = %v", err)
			}
		})
	}
}

func TestRecoveryRejectsUnsupportedVersion(t *testing.T) {
	frame := buildFrame(0, 0, 1, 0, []byte(`{}`))
	frame[4], frame[5] = 0, 2
	path := testPath(t)
	writeFrames(t, path, frame)
	if _, err := Open(path, Options{}); !errors.Is(err, ErrUnsupportedVersion) {
		t.Fatalf("Open version error = %v", err)
	}
}

func TestRecoveryRejectsInvalidBatchMetadata(t *testing.T) {
	frames := [][]byte{
		buildFrame(0, 0, 2, 0, []byte(`{}`)),
		buildFrame(1, 99, 2, 1, []byte(`{}`)),
	}
	path := testPath(t)
	writeFrames(t, path, frames...)
	if _, err := Open(path, Options{}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Open batch metadata error = %v", err)
	}
}

func TestRecoveryRejectsUnfinishedBatchFollowedByNewBatch(t *testing.T) {
	frames := [][]byte{
		buildFrame(0, 0, 2, 0, []byte(`{}`)),
		buildFrame(1, 1, 1, 0, []byte(`{}`)),
	}
	path := testPath(t)
	writeFrames(t, path, frames...)
	if _, err := Open(path, Options{}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Open unfinished batch error = %v", err)
	}
}

func TestRecoveryEnforcesLimits(t *testing.T) {
	t.Run("record", func(t *testing.T) {
		path := testPath(t)
		writeFrames(t, path, buildFrame(0, 0, 1, 0, []byte("12345")))
		opts := Options{MaxRecordBytes: 4, MaxBatchBytes: 4}
		if _, err := Open(path, opts); !errors.Is(err, ErrRecordTooLarge) {
			t.Fatalf("Open oversized record error = %v", err)
		}
	})
	t.Run("batch records", func(t *testing.T) {
		path := testPath(t)
		writeFrames(t, path,
			buildFrame(0, 0, 2, 0, []byte("a")),
			buildFrame(1, 0, 2, 1, []byte("b")),
		)
		opts := Options{MaxRecordBytes: 4, MaxBatchBytes: 8, MaxBatchRecords: 1}
		if _, err := Open(path, opts); !errors.Is(err, ErrBatchTooLarge) {
			t.Fatalf("Open oversized batch count error = %v", err)
		}
	})
	t.Run("batch bytes", func(t *testing.T) {
		path := testPath(t)
		writeFrames(t, path,
			buildFrame(0, 0, 2, 0, []byte("aaaaa")),
			buildFrame(1, 0, 2, 1, []byte("bbbbb")),
		)
		opts := Options{MaxRecordBytes: 8, MaxBatchBytes: 8, MaxBatchRecords: 4}
		if _, err := Open(path, opts); !errors.Is(err, ErrBatchTooLarge) {
			t.Fatalf("Open oversized batch bytes error = %v", err)
		}
	})
}
