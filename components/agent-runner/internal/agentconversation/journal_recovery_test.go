package agentconversation

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/sessionjournal"
)

func journalFrameBoundaries(t *testing.T, path string) []int64 {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var offsets []int64
	for offset := int64(0); offset < int64(len(raw)); {
		if int64(len(raw))-offset < journalFrameHeaderSize {
			t.Fatalf("torn frame header at %d", offset)
		}
		size := int64(binary.BigEndian.Uint32(raw[offset+32 : offset+36]))
		offsets = append(offsets, offset)
		offset += journalFrameHeaderSize + size
	}
	return offsets
}

func rawProjectionCount(t *testing.T, path, query string) int {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var count int
	if err = db.QueryRow(query).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func TestJournalRejectsTruncatedTailWithoutLosingSQLite(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	s := openJournalStore(t, root)
	seedJournalRows(t, s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	journalPath := filepath.Join(root, journalFileName)
	offsets := journalFrameBoundaries(t, journalPath)
	if len(offsets) < 2 {
		t.Fatal("expected baseline plus transaction frames")
	}
	if err := os.Truncate(journalPath, offsets[1]); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(root, "conversations.sqlite")
	if _, err := Open(root, "owner"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("truncated tail error = %v", err)
	}
	if count := rawProjectionCount(t, dbPath, `SELECT count(*) FROM messages`); count != 1 {
		t.Fatalf("projection rows lost: %d", count)
	}
}

func TestJournalRejectsIncompleteBaselineAndTruncatedJournal(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	partial, err := json.Marshal(journalPayload{Version: journalPayloadVersion, Kind: "baseline",
		Baseline: "partial", Owner: "owner", Generation: "generation", Part: 0, Last: false})
	if err != nil {
		t.Fatal(err)
	}
	journalPath := filepath.Join(root, journalFileName)
	j, err := sessionjournal.Open(journalPath, sessionjournal.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = j.AppendBatch([][]byte{partial}); err != nil {
		t.Fatal(err)
	}
	if err = j.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(journalPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Open(root, "owner"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("incomplete baseline error = %v", err)
	}
	after, err := os.ReadFile(journalPath)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("journal changed: %v", err)
	}

	root = canonicalTemp(t)
	s := openJournalStore(t, root)
	seedJournalRows(t, s)
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.Truncate(filepath.Join(root, journalFileName), 0); err != nil {
		t.Fatal(err)
	}
	if _, err = Open(root, "owner"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("truncated bound journal error = %v", err)
	}
	if count := rawProjectionCount(t, filepath.Join(root, "conversations.sqlite"), `SELECT count(*) FROM messages`); count != 1 {
		t.Fatalf("projection rows lost after truncation: %d", count)
	}
}

func TestJournalOwnerPreflightPreservesTornTail(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	s := openJournalStore(t, root)
	seedJournalRows(t, s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	journalPath := filepath.Join(root, journalFileName)
	valid, err := os.ReadFile(journalPath)
	if err != nil {
		t.Fatal(err)
	}
	torn := append(append([]byte(nil), valid...), []byte("SJNL\x00\x01")...)
	if err = os.WriteFile(journalPath, torn, 0600); err != nil {
		t.Fatal(err)
	}
	removeSQLiteProjection(t, root)
	if _, err = Open(root, "intruder"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("torn owner mismatch error = %v", err)
	}
	after, err := os.ReadFile(journalPath)
	if err != nil || !bytes.Equal(torn, after) {
		t.Fatalf("owner mismatch modified journal: %v", err)
	}
	if _, err = os.Stat(filepath.Join(root, "conversations.sqlite")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("owner mismatch created database: %v", err)
	}
	reopened, err := Open(root, "owner")
	if err != nil {
		t.Fatalf("owner recovery failed: %v", err)
	}
	if err = reopened.Close(); err != nil {
		t.Fatal(err)
	}
	recovered, err := os.ReadFile(journalPath)
	if err != nil || len(recovered) > len(torn) || !bytes.Equal(recovered, valid) {
		t.Fatalf("torn tail not recovered to valid prefix: %v", err)
	}
}

func TestJournalForeignKeyFailureIsNotSkippedOnRetry(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	s := openJournalStore(t, root)
	seedJournalRows(t, s)
	payload, err := json.Marshal(journalPayload{Version: journalPayloadVersion, Kind: "txn", Txn: "bad-fk",
		Part: 0, Last: true, Changes: []journalChange{{
			Table: "messages", Op: "upsert",
			PK:  json.RawMessage(`[{"c":"id","t":"text","v":"bad-message"}]`),
			Row: json.RawMessage(`{"id":{"t":"text","v":"bad-message"},"conversation":{"t":"text","v":"missing-conversation"},"document":{"t":"blob","v":""},"ordinal":{"t":"integer","v":1}}`),
		}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.journalHandle.AppendBatch([][]byte{payload}); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	for attempt := range 2 {
		if _, err = Open(root, "owner"); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("attempt %d foreign key error = %v", attempt, err)
		}
	}
	if count := rawProjectionCount(t, filepath.Join(root, "conversations.sqlite"), `SELECT count(*) FROM messages`); count != 1 {
		t.Fatalf("projection rows reduced by failed replay: %d", count)
	}
}

func TestJournalCancellationBeforeAppendDoesNotPoison(t *testing.T) {
	t.Parallel()
	s := openJournalStore(t, canonicalTemp(t))
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.db.ExecContext(canceled, `INSERT INTO metadata(key,value) VALUES('cancelled','1')`); err == nil {
		t.Fatal("cancelled write succeeded")
	}
	if failure := s.journal.failure(); failure != nil {
		t.Fatalf("cancellation poisoned store: %v", failure)
	}
	if _, err := s.db.Exec(`INSERT INTO metadata(key,value) VALUES('after-cancel','1')`); err != nil {
		t.Fatalf("store unusable after cancellation: %v", err)
	}
}

func TestJournalReturningWakesAndBoundedDrain(t *testing.T) {
	t.Parallel()
	s := openJournalStore(t, canonicalTemp(t))
	seedJournalRows(t, s)
	wake := s.stateChanges.subscribe()
	var cursor int64
	if err := s.db.QueryRow(`INSERT INTO events(conversation,turn,sequence,document) VALUES('conv-1','turn-1',2,?) RETURNING cursor`,
		[]byte(`{"type":"turn.running","occurredAt":"2026-01-01T00:00:00Z"}`)).Scan(&cursor); err != nil {
		t.Fatal(err)
	}
	select {
	case <-wake:
	default:
		t.Fatal("RETURNING commit did not signal state change wake")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rows, err := s.db.QueryContext(ctx, `INSERT INTO events(conversation,turn,sequence,document) VALUES('conv-1','turn-1',3,?) RETURNING cursor`,
		[]byte(`{"type":"turn.running","occurredAt":"2026-01-01T00:00:00Z"}`))
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	done := make(chan error, 1)
	go func() { done <- rows.Close() }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("RETURNING Close blocked after cancellation")
	}
	if err = rows.Err(); err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("returning rows error: %v", err)
	}
	if s.journal.failure() != nil {
		t.Fatal("returning cancellation poisoned store")
	}
	if _, err = s.db.Exec(`INSERT INTO metadata(key,value) VALUES('after-returning-cancel','1')`); err != nil {
		t.Fatalf("store unusable after returning cancellation: %v", err)
	}
}

func TestJournalCancellationBeforeProjectionCommitStillCommits(t *testing.T) {
	t.Parallel()
	s := openJournalStore(t, canonicalTemp(t))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.journal.mu.Lock()
	s.journal.beforeProjectionCommit = func() error {
		cancel()
		return nil
	}
	s.journal.mu.Unlock()
	if _, err := s.db.ExecContext(ctx, `INSERT INTO metadata(key,value) VALUES('hook-cancel','1')`); err != nil {
		t.Fatalf("committed write reported failure: %v", err)
	}
	var value string
	if err := s.db.QueryRow(`SELECT value FROM metadata WHERE key='hook-cancel'`).Scan(&value); err != nil || value != "1" {
		t.Fatalf("row=%q err=%v", value, err)
	}
	if s.journal.failure() != nil {
		t.Fatal("successful commit poisoned store after client cancellation")
	}
}

func TestJournalCompactBoundedWithConcurrentWriters(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	s := openJournalStore(t, root)
	seedJournalRows(t, s)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	compact := make(chan error, 2)
	for range 2 {
		go func() { compact <- s.CompactJournal(ctx) }()
	}
	var wg sync.WaitGroup
	errs := make(chan error, 40)
	for i := range 40 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := s.db.Exec(`INSERT INTO metadata(key,value) VALUES(?, '1')`, "compact-"+time.Duration(i).String())
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent write: %v", err)
		}
	}
	for range 2 {
		select {
		case err := <-compact:
			if err != nil {
				t.Fatalf("compact: %v", err)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("compact blocked")
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openJournalStore(t, root)
	if count := rawProjectionCount(t, filepath.Join(root, "conversations.sqlite"), `SELECT count(*) FROM metadata WHERE value='1'`); count < 40 {
		t.Fatalf("concurrent writes lost after compact: %d", count)
	}
	_ = reopened
}
