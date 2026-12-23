package codemode

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

func awaitArtifact(t *testing.T, journal *Journal, phase string) (Record, []byte, string) {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		records, err := journal.ListRecords()
		if err != nil {
			t.Fatal(err)
		}
		for _, record := range records {
			raw, digest, readErr := journal.Artifact(record.ID, phase)
			if readErr == nil {
				return record, raw, digest
			}
			if !errors.Is(readErr, os.ErrNotExist) {
				t.Fatal(readErr)
			}
		}
		select {
		case <-ticker.C:
		case <-deadline.C:
			t.Fatal("artifact did not persist")
		}
	}
}

func TestJournalACKGatesNodeAndCollectedTerminal(t *testing.T) {
	_ = testRunner(t)
	path := t.TempDir()
	journal, err := NewJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = journal.Close() }()
	journal.RequireACK = true
	observer, err := NewJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = observer.Close() }()
	var calls atomic.Int32
	called := make(chan struct{})
	done := make(chan Result, 1)
	failures := make(chan error, 1)
	go func() {
		_, result, runErr := journal.Execute(t.Context(), "scope", Runner{}, Request{Code: `export default async (_, d) => await d.inspect({})`, Input: json.RawMessage(`{}`)}, Tools{"inspect": func(context.Context, json.RawMessage) (json.RawMessage, error) {
			calls.Add(1)
			close(called)
			return json.RawMessage(`42`), nil
		}})
		done <- result
		failures <- runErr
	}()
	accepted, raw, digest := awaitArtifact(t, observer, "accepted")
	if calls.Load() != 0 {
		t.Fatal("Node queried before durable acceptance")
	}
	if err = observer.Acknowledge(accepted.ID, "accepted", "wrong"); err == nil {
		t.Fatal("wrong digest acknowledged")
	}
	if err = observer.Acknowledge(accepted.ID, "accepted", digest); err != nil {
		t.Fatal(err)
	}
	select {
	case <-called:
	case <-time.After(5 * time.Second):
		t.Fatal("ACK did not release Node")
	}
	terminal, _, terminalDigest := awaitArtifact(t, observer, "terminal")
	select {
	case <-done:
		t.Fatal("returned collected before terminal ACK")
	default:
	}
	if err = observer.Acknowledge(terminal.ID, "terminal", terminalDigest); err != nil {
		t.Fatal(err)
	}
	result := <-done
	if err = <-failures; err != nil || result.Status != "completed" || !result.Collected {
		t.Fatalf("terminal: %#v %v", result, err)
	}
	after, afterDigest, err := observer.Artifact(accepted.ID, "accepted")
	if err != nil || string(after) != string(raw) || afterDigest != digest {
		t.Fatal("accepted snapshot changed after terminal")
	}
	if calls.Load() != 1 {
		t.Fatal("collection retry reran Node")
	}
}

func TestJournalACKSurvivesReopenAndCancellationDoesNotRunNode(t *testing.T) {
	path := t.TempDir()
	journal, err := NewJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	journal.RequireACK = true
	observer, err := NewJournal(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = observer.Close() }()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	var calls atomic.Int32
	go func() {
		_, _, err := journal.Execute(ctx, "scope", Runner{}, Request{Code: `export default async (_,d) => d.inspect({})`, Input: json.RawMessage(`{}`)}, Tools{"inspect": func(context.Context, json.RawMessage) (json.RawMessage, error) {
			calls.Add(1)
			return json.RawMessage(`42`), nil
		}})
		done <- err
	}()
	record, _, digest := awaitArtifact(t, observer, "accepted")
	cancel()
	if err = <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	if calls.Load() != 0 {
		t.Fatal("canceled pending acceptance ran query")
	}
	if err = observer.Acknowledge(record.ID, "accepted", digest); err != nil {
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
	acked, err := reopened.IsAcknowledged(record.ID, "accepted")
	if err != nil || !acked {
		t.Fatalf("ACK lost on reopen: %v", err)
	}
	records, err := reopened.ListRecords()
	if err != nil || len(records) != 1 || records[0].State != "accepted" || records[0].Execution != nil {
		t.Fatalf("invented completion: %#v %v", records, err)
	}
	if calls.Load() != 0 {
		t.Fatal("recovery reran query")
	}
}
