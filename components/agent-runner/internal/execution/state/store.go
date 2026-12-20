package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	run "github.com/SkyMythos-ai/fusion-harness/contracts/execution/run/v1"
	_ "modernc.org/sqlite"
)

const databaseFilename = "execution.db"

var ErrExecutionNotFound = errors.New("execution state not found")

type Store struct {
	db          *sql.DB
	path        string
	inboxMu     sync.Mutex
	inboxLock   *os.File
	inboxOwned  map[string]bool
	inboxClosed bool
}

type Execution struct {
	RequestJSON       []byte
	Snapshot          dagrun.Snapshot
	RuntimeGeneration int
	Running           bool
	Events            []dagrun.Event
}

type InboxResult int

const (
	InboxStarted InboxResult = iota
	InboxCompleted
	InboxInProgress
	InboxConflict
	InboxNotFound
)

type InboxEntry struct {
	Result            InboxResult
	ResponseJSON      []byte
	AppliedSnapshot   []byte
	AppliedGeneration uint64
	OutcomeUnknown    bool
}

func Open(rootDir string) (*Store, error) {
	return OpenContext(context.Background(), rootDir)
}

// OpenContext opens the execution database and initializes its schema with the caller's lifecycle.
func OpenContext(ctx context.Context, rootDir string) (*Store, error) {
	if !filepath.IsAbs(rootDir) {
		return nil, errors.New("execution state root must be absolute")
	}
	if err := os.MkdirAll(rootDir, 0o700); err != nil {
		return nil, fmt.Errorf("create execution state root: %w", err)
	}
	path := filepath.Join(rootDir, databaseFilename)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open execution state: %w", err)
	}
	db.SetMaxOpenConns(1)
	store := &Store{db: db, path: path}
	if err := store.initialize(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

func (s *Store) Path() string { return s.path }

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	s.inboxMu.Lock()
	defer s.inboxMu.Unlock()
	s.inboxClosed = true
	err := s.db.Close()
	if s.inboxLock != nil {
		err = errors.Join(err, s.inboxLock.Close())
		s.inboxLock = nil
	}
	return err
}

func (s *Store) initialize(ctx context.Context) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS command_dispatch (scope TEXT NOT NULL, idempotency_key TEXT NOT NULL, phase TEXT NOT NULL, PRIMARY KEY(scope,idempotency_key))`,
		"PRAGMA journal_mode=WAL",
		"PRAGMA synchronous=FULL",
		"PRAGMA foreign_keys=ON",
		"PRAGMA busy_timeout=5000",
		`CREATE TABLE IF NOT EXISTS executions (
			task_id TEXT PRIMARY KEY,
			workspace_id TEXT NOT NULL,
			request_json BLOB NOT NULL DEFAULT x'',
			snapshot_json BLOB NOT NULL,
			runtime_generation INTEGER NOT NULL,
			running INTEGER NOT NULL,
			next_sequence INTEGER NOT NULL DEFAULT 0,
			updated_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS event_outbox (
			task_id TEXT NOT NULL,
			sequence INTEGER NOT NULL,
			event_json BLOB NOT NULL,
			created_at TEXT NOT NULL,
			PRIMARY KEY (task_id, sequence),
			FOREIGN KEY (task_id) REFERENCES executions(task_id) ON DELETE CASCADE
		)`,
		`CREATE TABLE IF NOT EXISTS task_questions (
			task_id TEXT NOT NULL,
			workspace_id TEXT NOT NULL,
			id TEXT NOT NULL,
			question_json BLOB NOT NULL,
			response_key TEXT NOT NULL DEFAULT '',
			response_hash TEXT NOT NULL DEFAULT '',
			PRIMARY KEY (task_id, id),
			FOREIGN KEY (task_id) REFERENCES executions(task_id) ON DELETE CASCADE
		)`,
		`CREATE TABLE IF NOT EXISTS command_inbox (
			scope TEXT NOT NULL,
			idempotency_key TEXT NOT NULL,
			fingerprint TEXT NOT NULL,
			status TEXT NOT NULL CHECK (status IN ('processing', 'completed')),
			response_json BLOB NOT NULL DEFAULT x'',
			updated_at TEXT NOT NULL,
			PRIMARY KEY (scope, idempotency_key)
		)`,
	}
	for _, statement := range statements {
		if _, err := s.db.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("initialize execution state: %w", err)
		}
	}
	if err := s.initializeWorkspaceEdits(ctx); err != nil {
		return err
	}
	return s.initializeJournal(ctx)
}

// RecordSnapshot stores the authoritative projection and its outbox events in
// one SQLite transaction. Sequence allocation also happens in that transaction.
func (s *Store) RecordSnapshot(ctx context.Context, snapshot dagrun.Snapshot, requestJSON []byte, runtimeGeneration int, running bool, events []dagrun.Event) ([]dagrun.Event, error) {
	events, _, err := s.recordSnapshot(ctx, snapshot, requestJSON, runtimeGeneration, running, events, nil)
	return events, err
}
func (s *Store) recordSnapshot(ctx context.Context, snapshot dagrun.Snapshot, requestJSON []byte, runtimeGeneration int, running bool, events []dagrun.Event, fence *run.Fence) ([]dagrun.Event, run.Fence, error) {
	if requestJSON == nil {
		requestJSON = []byte{}
	}
	snapshotJSON, err := json.Marshal(snapshot)
	if err != nil {
		return nil, run.Fence{}, fmt.Errorf("encode execution snapshot: %w", err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, run.Fence{}, fmt.Errorf("begin execution snapshot transaction: %w", err)
	}
	defer tx.Rollback()
	var nextFence run.Fence
	if fence != nil {
		nextFence, err = workflowJournalCheckpoint(ctx, tx, *fence, snapshot, snapshotJSON)
		if err != nil {
			return nil, run.Fence{}, err
		}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx, `INSERT INTO executions (
		task_id, workspace_id, request_json, snapshot_json, runtime_generation, running, updated_at
	) VALUES (?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(task_id) DO UPDATE SET
		workspace_id = excluded.workspace_id,
		request_json = CASE WHEN length(excluded.request_json) > 0 THEN excluded.request_json ELSE executions.request_json END,
		snapshot_json = excluded.snapshot_json,
		runtime_generation = excluded.runtime_generation,
		running = excluded.running,
		updated_at = excluded.updated_at`, snapshot.TaskID, snapshot.WorkspaceID, requestJSON, snapshotJSON, runtimeGeneration, boolInt(running), now); err != nil {
		return nil, run.Fence{}, fmt.Errorf("store execution snapshot: %w", err)
	}
	stored, err := appendEvents(ctx, tx, snapshot.TaskID, events)
	if err != nil {
		return nil, run.Fence{}, err
	}
	if err := tx.Commit(); err != nil {
		return nil, run.Fence{}, fmt.Errorf("commit execution snapshot: %w", err)
	}
	return stored, nextFence, nil
}

func (s *Store) AppendEvent(ctx context.Context, event dagrun.Event) (dagrun.Event, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return dagrun.Event{}, fmt.Errorf("begin event transaction: %w", err)
	}
	defer tx.Rollback()
	stored, err := appendEvents(ctx, tx, event.TaskID, []dagrun.Event{event})
	if err != nil {
		return dagrun.Event{}, err
	}
	if err := tx.Commit(); err != nil {
		return dagrun.Event{}, fmt.Errorf("commit event: %w", err)
	}
	return stored[0], nil
}

func appendEvents(ctx context.Context, tx *sql.Tx, taskID string, events []dagrun.Event) ([]dagrun.Event, error) {
	if len(events) == 0 {
		return nil, nil
	}
	var sequence uint64
	if err := tx.QueryRowContext(ctx, "SELECT next_sequence FROM executions WHERE task_id = ?", taskID).Scan(&sequence); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrExecutionNotFound
		}
		return nil, fmt.Errorf("read event sequence: %w", err)
	}
	stored := make([]dagrun.Event, len(events))
	for index, event := range events {
		sequence++
		event.Seq = sequence
		if event.At.IsZero() {
			event.At = time.Now().UTC()
		}
		encoded, err := json.Marshal(event)
		if err != nil {
			return nil, fmt.Errorf("encode event: %w", err)
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO event_outbox (task_id, sequence, event_json, created_at) VALUES (?, ?, ?, ?)", taskID, sequence, encoded, event.At.Format(time.RFC3339Nano)); err != nil {
			return nil, fmt.Errorf("append event outbox: %w", err)
		}
		stored[index] = event
	}
	if _, err := tx.ExecContext(ctx, "UPDATE executions SET next_sequence = ?, updated_at = ? WHERE task_id = ?", sequence, time.Now().UTC().Format(time.RFC3339Nano), taskID); err != nil {
		return nil, fmt.Errorf("advance event sequence: %w", err)
	}
	return stored, nil
}

func (s *Store) LoadExecutions(ctx context.Context) ([]Execution, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT task_id, request_json, snapshot_json, runtime_generation, running
		FROM executions ORDER BY updated_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("list executions: %w", err)
	}
	var executions []Execution
	for rows.Next() {
		var taskID string
		var requestJSON, snapshotJSON []byte
		var runtimeGeneration, running int
		if err := rows.Scan(&taskID, &requestJSON, &snapshotJSON, &runtimeGeneration, &running); err != nil {
			return nil, fmt.Errorf("scan execution: %w", err)
		}
		var snapshot dagrun.Snapshot
		if err := json.Unmarshal(snapshotJSON, &snapshot); err != nil {
			return nil, fmt.Errorf("decode execution %s snapshot: %w", taskID, err)
		}
		executions = append(executions, Execution{RequestJSON: append([]byte(nil), requestJSON...), Snapshot: snapshot, RuntimeGeneration: runtimeGeneration, Running: running != 0})
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, fmt.Errorf("iterate executions: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("close execution rows: %w", err)
	}
	for index := range executions {
		events, err := s.loadEvents(ctx, executions[index].Snapshot.TaskID)
		if err != nil {
			return nil, err
		}
		executions[index].Events = events
	}
	return executions, nil
}

func (s *Store) loadEvents(ctx context.Context, taskID string) ([]dagrun.Event, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT event_json FROM event_outbox WHERE task_id = ? ORDER BY sequence", taskID)
	if err != nil {
		return nil, fmt.Errorf("list task events: %w", err)
	}
	defer rows.Close()
	var events []dagrun.Event
	for rows.Next() {
		var encoded []byte
		if err := rows.Scan(&encoded); err != nil {
			return nil, fmt.Errorf("scan task event: %w", err)
		}
		var event dagrun.Event
		if err := json.Unmarshal(encoded, &event); err != nil {
			return nil, fmt.Errorf("decode task event: %w", err)
		}
		events = append(events, event)
	}
	return events, rows.Err()
}

// BeginInbox atomically reserves a command. Completed commands return their
// stored response, while conflicting key reuse is rejected without execution.
func (s *Store) BeginInbox(ctx context.Context, scope, key, fingerprint string) (InboxEntry, error) {
	s.inboxMu.Lock()
	defer s.inboxMu.Unlock()
	if err := s.lockInboxOwner(); err != nil {
		return InboxEntry{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return InboxEntry{}, fmt.Errorf("begin command inbox transaction: %w", err)
	}
	defer tx.Rollback()
	var priorFingerprint, status string
	var response []byte
	err = tx.QueryRowContext(ctx, "SELECT fingerprint, status, response_json FROM command_inbox WHERE scope = ? AND idempotency_key = ?", scope, key).Scan(&priorFingerprint, &status, &response)
	if err == nil {
		if priorFingerprint != fingerprint {
			return InboxEntry{Result: InboxConflict}, nil
		}
		if status == "completed" {
			return InboxEntry{Result: InboxCompleted, ResponseJSON: append([]byte(nil), response...)}, nil
		}
		var applied []byte
		var generation uint64
		receiptErr := tx.QueryRowContext(ctx, "SELECT snapshot_json,generation FROM command_receipts WHERE scope=? AND idempotency_key=? AND fingerprint=?", scope, key, fingerprint).Scan(&applied, &generation)
		if receiptErr != nil && !errors.Is(receiptErr, sql.ErrNoRows) {
			return InboxEntry{}, receiptErr
		}
		var phase string
		phaseErr := tx.QueryRowContext(ctx, "SELECT phase FROM command_dispatch WHERE scope=? AND idempotency_key=?", scope, key).Scan(&phase)
		if phaseErr != nil && !errors.Is(phaseErr, sql.ErrNoRows) {
			return InboxEntry{}, phaseErr
		}
		owned := s.inboxOwned[scope+"\x00"+key]
		if len(applied) == 0 && !owned && phase == "reserved" {
			s.inboxOwned[scope+"\x00"+key] = true
			return InboxEntry{Result: InboxStarted}, nil
		}
		return InboxEntry{Result: InboxInProgress, AppliedSnapshot: applied, AppliedGeneration: generation, OutcomeUnknown: len(applied) == 0 && !owned}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return InboxEntry{}, fmt.Errorf("read command inbox: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO command_inbox (scope, idempotency_key, fingerprint, status, updated_at) VALUES (?, ?, ?, 'processing', ?)", scope, key, fingerprint, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return InboxEntry{}, fmt.Errorf("reserve command inbox: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO command_dispatch(scope,idempotency_key,phase) VALUES(?,?,'reserved') ON CONFLICT(scope,idempotency_key) DO UPDATE SET phase='reserved'", scope, key); err != nil {
		return InboxEntry{}, err
	}
	if err := tx.Commit(); err != nil {
		return InboxEntry{}, fmt.Errorf("commit command reservation: %w", err)
	}
	s.inboxOwned[scope+"\x00"+key] = true
	return InboxEntry{Result: InboxStarted}, nil
}

func (s *Store) CompleteInbox(ctx context.Context, scope, key, fingerprint string, responseJSON []byte) error {
	s.inboxMu.Lock()
	defer s.inboxMu.Unlock()
	if err := s.lockInboxOwner(); err != nil {
		return err
	}
	result, err := s.db.ExecContext(ctx, `UPDATE command_inbox SET status = 'completed', response_json = ?, updated_at = ?
		WHERE scope = ? AND idempotency_key = ? AND fingerprint = ? AND status = 'processing'`, responseJSON, time.Now().UTC().Format(time.RFC3339Nano), scope, key, fingerprint)
	if err != nil {
		return fmt.Errorf("complete command inbox: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("inspect command completion: %w", err)
	}
	if rows != 1 {
		return errors.New("command inbox reservation is missing")
	}
	return nil
}

func (s *Store) AbortInbox(ctx context.Context, scope, key, fingerprint string) error {
	s.inboxMu.Lock()
	defer s.inboxMu.Unlock()
	if err := s.lockInboxOwner(); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM command_inbox
		WHERE scope = ? AND idempotency_key = ? AND fingerprint = ? AND status = 'processing' AND NOT EXISTS (SELECT 1 FROM command_receipts r WHERE r.scope=command_inbox.scope AND r.idempotency_key=command_inbox.idempotency_key)`, scope, key, fingerprint)
	if err != nil {
		return fmt.Errorf("abort command inbox reservation: %w", err)
	}
	return nil
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
