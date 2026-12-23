package agentconversation

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestJournalReplayRequiresContinuousParts(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"baseline", "txn"} {
		for _, lastPart := range []int{1, 2} {
			t.Run(kind+"/"+itoa(lastPart), func(t *testing.T) {
				root := canonicalTemp(t)
				s := openJournalStore(t, root)
				seedJournalRows(t, s)
				var payloads [][]byte
				for _, part := range []int{0, lastPart} {
					raw, err := json.Marshal(journalPayload{Version: journalPayloadVersion, Kind: kind,
						Baseline: "continuity", Txn: "continuity", Part: part, Last: part == lastPart})
					if err != nil {
						t.Fatal(err)
					}
					payloads = append(payloads, raw)
				}
				if _, err := s.journalHandle.AppendBatch(payloads); err != nil {
					t.Fatal(err)
				}
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
				assertJournalPartRecovery(t, root, lastPart == 1)
			})
		}
	}
}

func assertJournalPartRecovery(t *testing.T, root string, valid bool) {
	t.Helper()
	journalPath := filepath.Join(root, journalFileName)
	before, err := os.ReadFile(journalPath)
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(root, "owner")
	if reopened != nil {
		defer func() { _ = reopened.Close() }()
	}
	if valid && err != nil {
		t.Fatalf("continuous parts rejected: %v", err)
	}
	if !valid && !errors.Is(err, ErrUnavailable) {
		t.Fatalf("skipped part accepted: %v", err)
	}
	after, err := os.ReadFile(journalPath)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("recovery changed authoritative bytes: %v", err)
	}
	if count := rawProjectionCount(t, filepath.Join(root, "conversations.sqlite"), `SELECT count(*) FROM messages`); count != 1 {
		t.Fatalf("recovery changed existing messages: %d", count)
	}
}
