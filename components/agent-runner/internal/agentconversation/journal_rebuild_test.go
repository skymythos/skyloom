package agentconversation

import (
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	recordstest "github.com/SkyMythos-ai/fusion-harness/libraries/testkit/records"
)

func openJournalStore(t *testing.T, root string) *Store {
	t.Helper()
	s, err := Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	backend, err := recordstest.New(recordstest.Config{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	s.SetProjectMemoryBackend(backend)
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func removeSQLiteProjection(t *testing.T, root string) {
	t.Helper()
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(filepath.Join(root, "conversations.sqlite"+suffix)); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
	}
}

func journalSnapshot(t *testing.T, s *Store) map[string][]string {
	t.Helper()
	tables, err := loadJournalTables(t.Context(), s.db)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	for _, table := range tables {
		out[table.Name] = tableSnapshot(t, s.db, table)
	}
	var seq sql.NullInt64
	if err := s.db.QueryRowContext(t.Context(), `SELECT seq FROM sqlite_sequence WHERE name='events'`).Scan(&seq); err != nil && !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	out["sqlite_sequence:events"] = []string{fmt.Sprint(seq.Int64)}
	return out
}

func tableSnapshot(t *testing.T, db *sql.DB, table journalTable) []string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), `SELECT * FROM `+quoteSQLIdent(table.Name))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	columns, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for rows.Next() {
		values := make([]any, len(columns))
		ptrs := make([]any, len(columns))
		for i := range values {
			ptrs[i] = &values[i]
		}
		if err = rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		parts := make([]string, len(columns))
		for i, value := range values {
			if raw, ok := value.([]byte); ok {
				parts[i] = columns[i] + "=blob:" + hex.EncodeToString(raw)
			} else {
				parts[i] = fmt.Sprintf("%s=%v", columns[i], value)
			}
		}
		lines = append(lines, strings.Join(parts, "|"))
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	sort.Strings(lines)
	return lines
}

func seedJournalRows(t *testing.T, s *Store) {
	t.Helper()
	blob := []byte{0x00, 0xff, 0x10, 'a', 'b'}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := s.db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO projects(id,workspace,document,archived) VALUES('project-1','workspace',?,0)`, []byte(`{"id":"project-1","workspaceId":"workspace"}`))
	exec(`INSERT INTO conversations(id,workspace,document,deleted) VALUES('conv-1','workspace',?,0)`, []byte(`{"id":"conv-1","workspaceId":"workspace","projectId":"project-1"}`))
	exec(`INSERT INTO messages(id,conversation,document,ordinal) VALUES('msg-1','conv-1',?,1)`, blob)
	exec(`INSERT INTO turns(id,conversation,document,status,ordinal) VALUES('turn-1','conv-1',?,'succeeded',1)`, []byte(`{"id":"turn-1"}`))
	exec(`INSERT INTO events(conversation,turn,sequence,document) VALUES('conv-1','turn-1',1,?)`, []byte(`{"type":"turn.succeeded","occurredAt":"2026-01-01T00:00:00Z"}`))
	exec(`INSERT INTO requests(workspace,key,digest,conversation,response) VALUES('workspace','request-1','digest','conv-1',?)`, []byte(`{"ok":true}`))
	exec(`INSERT INTO commands(workspace,key,digest,response) VALUES('workspace','command-1','digest',?)`, blob)
	exec(`INSERT INTO collaboration(id,conversation,kind,revision,document) VALUES('role-1','conv-1','role',1,?)`, []byte(`{"id":"role-1"}`))
	exec(`INSERT INTO conversations(id,workspace,document,deleted) VALUES('thread-1','workspace',?,0)`, []byte(`{"id":"thread-1","workspaceId":"workspace","projectId":"project-1","type":"thread"}`))
	exec(`INSERT INTO project_threads(id,workspace,project,parent,state,revision,document) VALUES('thread-1','workspace','project-1','conv-1','running',1,?)`, []byte(`{"id":"thread-1","projectId":"project-1"}`))
	exec(`INSERT INTO learning_outbox(turn,delivered,polled_at) VALUES('turn-1',0,0)`)
	exec(`INSERT INTO user_questions(id,conversation,turn,workspace,state,wait_state,expires_at,created_at,document) VALUES('q-1','conv-1','turn-1','workspace','open','waiting',1,2,?)`, blob)
}

func TestJournalRebuildsDeletedSQLiteWithAllBusinessState(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	s := openJournalStore(t, root)
	seedJournalRows(t, s)
	before := journalSnapshot(t, s)
	if len(before["observability_outbox"]) == 0 || len(before["local_state_versions"]) == 0 || len(before["project_source_events"]) == 0 {
		t.Fatalf("trigger-derived rows missing: outbox=%v state=%v source=%v",
			before["observability_outbox"], before["local_state_versions"], before["project_source_events"])
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	removeSQLiteProjection(t, root)
	reopened := openJournalStore(t, root)
	after := journalSnapshot(t, reopened)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("rebuilt projection differs\nbefore=%+v\nafter=%+v", before, after)
	}
}

func TestJournalRebuildPreservesAutoincrementHighWater(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	s := openJournalStore(t, root)
	seedJournalRows(t, s)
	var first, last int64
	insert := func(sequence int64) int64 {
		t.Helper()
		var cursor int64
		if err := s.db.QueryRow(`INSERT INTO events(conversation,turn,sequence,document) VALUES('conv-1','turn-1',?,? ) RETURNING cursor`,
			sequence, []byte(`{"type":"turn.running","occurredAt":"2026-01-01T00:00:00Z"}`)).Scan(&cursor); err != nil {
			t.Fatal(err)
		}
		return cursor
	}
	first = insert(2)
	last = insert(3)
	if first != 2 || last != 3 {
		t.Fatalf("cursors=%d,%d", first, last)
	}
	if _, err := s.db.Exec(`DELETE FROM events WHERE cursor=?`, last); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	removeSQLiteProjection(t, root)
	reopened := openJournalStore(t, root)
	var maxCursor int64
	if err := reopened.db.QueryRow(`SELECT COALESCE(max(cursor),0) FROM events`).Scan(&maxCursor); err != nil {
		t.Fatal(err)
	}
	if maxCursor != 2 {
		t.Fatalf("max cursor after rebuild=%d, want 2", maxCursor)
	}
	var next int64
	if err := reopened.db.QueryRow(`INSERT INTO events(conversation,turn,sequence,document) VALUES('conv-1','turn-1',4,?) RETURNING cursor`,
		[]byte(`{"type":"turn.running","occurredAt":"2026-01-02T00:00:00Z"}`)).Scan(&next); err != nil {
		t.Fatal(err)
	}
	if next <= last {
		t.Fatalf("cursor reused: next=%d deleted high water=%d", next, last)
	}
}

func TestJournalRollbackDoesNotAppendAndAutoCommitCommits(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	s := openJournalStore(t, root)
	seedJournalRows(t, s)
	before := s.journalHandle.NextSequence()
	tx, err := s.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(`INSERT INTO metadata(key,value) VALUES('rolled-back','1')`); err != nil {
		t.Fatal(err)
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if after := s.journalHandle.NextSequence(); after != before {
		t.Fatalf("rollback journaled: before=%d after=%d", before, after)
	}
	if _, err = s.db.Exec(`INSERT INTO metadata(key,value) VALUES('committed','1')`); err != nil {
		t.Fatal(err)
	}
	if after := s.journalHandle.NextSequence(); after <= before {
		t.Fatalf("auto-commit not journaled: before=%d after=%d", before, after)
	}
}

func TestJournalMigratesExistingSQLiteWithoutJournal(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	path := filepath.Join(root, "conversations.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	statements := []string{
		`CREATE TABLE metadata(key TEXT PRIMARY KEY,value TEXT NOT NULL)`,
		`CREATE TABLE conversations(id TEXT PRIMARY KEY,workspace TEXT NOT NULL,document BLOB NOT NULL,deleted INTEGER NOT NULL DEFAULT 0)`,
		`CREATE TABLE messages(id TEXT PRIMARY KEY,conversation TEXT NOT NULL REFERENCES conversations(id),document BLOB NOT NULL,ordinal INTEGER NOT NULL)`,
		`INSERT INTO metadata(key,value) VALUES('owner','owner')`,
		`INSERT INTO conversations(id,workspace,document,deleted) VALUES('legacy-conv','workspace',X'7B7D',0)`,
		`INSERT INTO messages(id,conversation,document,ordinal) VALUES('legacy-msg','legacy-conv',X'00FF41',1)`,
	}
	for _, statement := range statements {
		if _, err = db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	s := openJournalStore(t, root)
	var blob []byte
	if err = s.db.QueryRow(`SELECT document FROM messages WHERE id='legacy-msg'`).Scan(&blob); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(blob, []byte{0x00, 0xff, 0x41}) {
		t.Fatalf("legacy blob=%x", blob)
	}
	before := journalSnapshot(t, s)
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	removeSQLiteProjection(t, root)
	reopened := openJournalStore(t, root)
	after := journalSnapshot(t, reopened)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("migrated snapshot differs\nbefore=%+v\nafter=%+v", before, after)
	}
}
