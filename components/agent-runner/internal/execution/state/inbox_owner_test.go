package state

import (
	"database/sql"
	"errors"
	"testing"
)

func TestInboxOwnerCannotBeReclaimedWhileAlive(t *testing.T) {
	root := t.TempDir()
	first, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if entry, err := first.BeginInbox(t.Context(), "scope", "key", "fingerprint"); err != nil || entry.Result != InboxStarted {
		t.Fatalf("first=%+v %v", entry, err)
	}
	if _, err := second.BeginInbox(t.Context(), "scope", "key", "fingerprint"); err == nil {
		t.Fatal("live owner's reservation reclaimed")
	}
	if entry, err := first.BeginInbox(t.Context(), "scope", "key", "fingerprint"); err != nil || entry.Result != InboxInProgress || entry.OutcomeUnknown {
		t.Fatalf("live duplicate=%+v %v", entry, err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if entry, err := second.BeginInbox(t.Context(), "scope", "key", "fingerprint"); err != nil || entry.Result != InboxStarted {
		t.Fatalf("released reservation=%+v %v", entry, err)
	}
	if err := first.MarkInboxDispatch(t.Context(), "scope", "key", "fingerprint"); !errors.Is(err, sql.ErrConnDone) {
		t.Fatalf("closed owner resumed: %v", err)
	}
	if err := second.MarkInboxDispatch(t.Context(), "scope", "key", "fingerprint"); err != nil {
		t.Fatal(err)
	}
}
