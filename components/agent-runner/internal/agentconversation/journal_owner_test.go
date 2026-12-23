package agentconversation

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"os"
	"path/filepath"
	"testing"
)

// buildJournalFrame 按 sessionjournal 的固定帧布局构造首帧；headerEdit 在头校验和
// 计算前修改字段，便于验证每个字段的 fail closed 分支。
func buildJournalFrame(payload []byte, headerEdit func([]byte)) []byte {
	header := make([]byte, journalFrameHeaderSize)
	binary.BigEndian.PutUint32(header[0:4], journalFrameMagic)
	binary.BigEndian.PutUint16(header[4:6], journalFrameVersion)
	binary.BigEndian.PutUint16(header[6:8], journalFrameHeaderSize)
	binary.BigEndian.PutUint32(header[32:36], uint32(len(payload)))
	binary.BigEndian.PutUint32(header[36:40], crc32.Checksum(payload, journalFrameCRC))
	if headerEdit != nil {
		headerEdit(header)
	}
	binary.BigEndian.PutUint32(header[40:44], crc32.Checksum(header[:40], journalFrameCRC))
	return append(header, payload...)
}

func writeJournalFrameFile(t *testing.T, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "session.journal")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func journalBaselinePayload(t *testing.T) []byte {
	t.Helper()
	raw, err := json.Marshal(journalPayload{Version: journalPayloadVersion, Kind: "baseline", Baseline: "b", Owner: "owner", Last: true})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestJournalOwnerInspectRejectsCorruptFrames(t *testing.T) {
	t.Parallel()
	payload := journalBaselinePayload(t)
	fieldCases := map[string]func([]byte){
		"magic":         func(h []byte) { binary.BigEndian.PutUint32(h[0:4], 0) },
		"version":       func(h []byte) { binary.BigEndian.PutUint16(h[4:6], 2) },
		"header-size":   func(h []byte) { binary.BigEndian.PutUint16(h[6:8], 40) },
		"sequence":      func(h []byte) { binary.BigEndian.PutUint64(h[8:16], 1) },
		"batch-index":   func(h []byte) { binary.BigEndian.PutUint32(h[28:32], 1) },
		"payload-limit": func(h []byte) { binary.BigEndian.PutUint32(h[32:36], journalFrameMaxPayload+1) },
	}
	for name, edit := range fieldCases {
		t.Run(name, func(t *testing.T) {
			_, found, err := inspectJournalFirstFrame(writeJournalFrameFile(t, buildJournalFrame(payload, edit)))
			if !errors.Is(err, ErrUnavailable) || found {
				t.Fatalf("found=%t err=%v", found, err)
			}
		})
	}

	t.Run("header-checksum", func(t *testing.T) {
		data := buildJournalFrame(payload, nil)
		data[42] ^= 0xff
		_, found, err := inspectJournalFirstFrame(writeJournalFrameFile(t, data))
		if !errors.Is(err, ErrUnavailable) || found {
			t.Fatalf("found=%t err=%v", found, err)
		}
	})
	t.Run("payload-checksum", func(t *testing.T) {
		data := buildJournalFrame(payload, nil)
		data[len(data)-1] ^= 0xff
		_, found, err := inspectJournalFirstFrame(writeJournalFrameFile(t, data))
		if !errors.Is(err, ErrUnavailable) || found {
			t.Fatalf("found=%t err=%v", found, err)
		}
	})
	t.Run("payload-not-json", func(t *testing.T) {
		_, found, err := inspectJournalFirstFrame(writeJournalFrameFile(t, buildJournalFrame([]byte("not-json"), nil)))
		if !errors.Is(err, ErrUnavailable) || found {
			t.Fatalf("found=%t err=%v", found, err)
		}
	})
}

func TestJournalOwnerInspectTruncatedInput(t *testing.T) {
	t.Parallel()
	t.Run("short-header", func(t *testing.T) {
		_, found, err := inspectJournalFirstFrame(writeJournalFrameFile(t, []byte("SJNL\x00")))
		if !errors.Is(err, ErrUnavailable) || found {
			t.Fatalf("found=%t err=%v", found, err)
		}
	})
	t.Run("short-payload", func(t *testing.T) {
		data := buildJournalFrame(journalBaselinePayload(t), nil)
		_, found, err := inspectJournalFirstFrame(writeJournalFrameFile(t, data[:len(data)-4]))
		if !errors.Is(err, ErrUnavailable) || found {
			t.Fatalf("found=%t err=%v", found, err)
		}
	})
	t.Run("open-error", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "not-a-directory")
		if err := os.WriteFile(file, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
		_, found, err := inspectJournalFirstFrame(filepath.Join(file, "session.journal"))
		if err == nil || found {
			t.Fatalf("found=%t err=%v", found, err)
		}
	})
	t.Run("empty-file", func(t *testing.T) {
		_, found, err := inspectJournalFirstFrame(writeJournalFrameFile(t, nil))
		if err != nil || found {
			t.Fatalf("found=%t err=%v", found, err)
		}
	})
}

func TestJournalOwnerPreflightRequiresBaselineFrame(t *testing.T) {
	t.Parallel()
	s := &Store{root: t.TempDir(), owner: "owner"}
	raw, err := json.Marshal(journalPayload{Version: journalPayloadVersion, Kind: "txn", Owner: "owner", Last: true})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(s.journalDataPath(), buildJournalFrame(raw, nil), 0600); err != nil {
		t.Fatal(err)
	}
	if err = s.preflightJournalOwner(); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("non-baseline first frame error = %v", err)
	}

	raw, err = json.Marshal(journalPayload{Version: journalPayloadVersion, Kind: "baseline", Owner: "owner", Last: true})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(s.journalDataPath(), buildJournalFrame(raw, nil), 0600); err != nil {
		t.Fatal(err)
	}
	if err = s.preflightJournalOwner(); err != nil {
		t.Fatalf("valid owner preflight error = %v", err)
	}
	s.owner = "intruder"
	if err = s.preflightJournalOwner(); !errors.Is(err, ErrForbidden) {
		t.Fatalf("owner mismatch error = %v", err)
	}
}
