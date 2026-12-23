package codemode

import (
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"
)

func TestJournalRestoresSnapshotFromCommittedRecordWithoutExecution(t *testing.T) {
	path := t.TempDir()
	journal, err := NewJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	record := Record{Version: 1, ID: "0123456789abcdef0123456789abcdef", Identity: "trusted", State: "accepted", AcceptedAt: time.Now(), Request: Request{Code: "export default () => 42", Input: json.RawMessage(`{}`)}}
	if err = journal.save(record); err != nil {
		t.Fatal(err)
	}
	if err = journal.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := NewJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	accepted, digest, err := reopened.Artifact(record.ID, "accepted")
	if err != nil || digest == "" || len(accepted) == 0 {
		t.Fatalf("accepted recovery: %v", err)
	}
	if _, _, err = reopened.Artifact(record.ID, "terminal"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invented terminal: %v", err)
	}
	record.State = "completed"
	record.Execution = &Result{Status: "completed", SourceCode: record.Request.Code, SourceDigest: Digest(record.Request.Code), Value: json.RawMessage(`42`)}
	if err = reopened.save(record); err != nil {
		t.Fatal(err)
	}
	terminal, _, err := reopened.Artifact(record.ID, "terminal")
	if err != nil || len(terminal) == 0 {
		t.Fatalf("terminal recovery: %v", err)
	}
	restored, restoredDigest, err := reopened.Artifact(record.ID, "accepted")
	if err != nil || string(restored) != string(accepted) || restoredDigest != digest {
		t.Fatal("accepted changed during terminal restoration")
	}
	if err = reopened.Acknowledge(record.ID, "terminal", Digest(string(terminal))); !errors.Is(err, ErrAcknowledgmentPending) {
		t.Fatalf("terminal ACK bypassed accepted: %v", err)
	}
}

func TestJournalRetentionRemovesBothPhasesAndACKs(t *testing.T) {
	journal, err := NewJournal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = journal.Close() }()
	record := Record{Version: 1, ID: "0123456789abcdef0123456789abcdef", Identity: "trusted", State: "accepted", AcceptedAt: time.Now().Add(-8 * 24 * time.Hour)}
	if err = journal.save(record); err != nil {
		t.Fatal(err)
	}
	if err = journal.savePhase(record, "accepted"); err != nil {
		t.Fatal(err)
	}
	_, digest, err := journal.Artifact(record.ID, "accepted")
	if err != nil {
		t.Fatal(err)
	}
	if err = journal.Acknowledge(record.ID, "accepted", digest); err != nil {
		t.Fatal(err)
	}
	if err = journal.Prune(time.Now().Add(-7 * 24 * time.Hour)); err != nil {
		t.Fatal(err)
	}
	records, err := journal.ListRecords()
	if err != nil || len(records) != 0 {
		t.Fatalf("retained expired source: %#v %v", records, err)
	}
	if _, _, err = journal.Artifact(record.ID, "accepted"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("retained expired snapshot: %v", err)
	}
}
