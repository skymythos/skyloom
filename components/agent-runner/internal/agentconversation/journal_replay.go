package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/sessionjournal"
	"modernc.org/sqlite"
)

type baselineInfo struct {
	found      bool
	end        int64
	generation string
	owner      string
	schema     string
}

func decodeJournalPayload(raw []byte) (journalPayload, error) {
	var payload journalPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return journalPayload{}, fmt.Errorf("%w: decode journal payload: %w", ErrUnavailable, err)
	}
	if payload.Version != journalPayloadVersion {
		return journalPayload{}, fmt.Errorf("%w: unsupported journal payload version %d", ErrUnavailable, payload.Version)
	}
	return payload, nil
}

func readJournalMeta(j *sessionjournal.Journal) (journalPayload, error) {
	records, err := j.Read(0, 1)
	if err != nil {
		return journalPayload{}, err
	}
	if len(records) == 0 {
		return journalPayload{}, nil
	}
	return decodeJournalPayload(records[0].Payload)
}

type baselineScanner struct {
	info baselineInfo
	open bool
	id   string
}

func (s *baselineScanner) record(record sessionjournal.Record) error {
	payload, err := decodeJournalPayload(record.Payload)
	if err != nil {
		return err
	}
	if payload.Kind != "baseline" {
		return nil
	}
	if payload.Part == 0 {
		s.openBaseline(payload)
	} else if !s.open || payload.Baseline != s.id {
		return fmt.Errorf("%w: baseline continuity", ErrUnavailable)
	}
	if !payload.Last {
		return nil
	}
	end, err := journalApplied(record.Sequence)
	if err != nil {
		return err
	}
	s.info.found = true
	s.info.end = end
	s.open = false
	return nil
}

func (s *baselineScanner) openBaseline(payload journalPayload) {
	s.open = true
	s.id = payload.Baseline
	if payload.Owner != "" {
		s.info.owner = payload.Owner
	}
	if payload.Generation != "" {
		s.info.generation = payload.Generation
	}
	if payload.Schema != "" {
		s.info.schema = payload.Schema
	}
}

// findCompleteBaseline 找到最后一份完整 baseline；未完成分片会被重放忽略。
func findCompleteBaseline(j *sessionjournal.Journal) (baselineInfo, error) {
	var scanner baselineScanner
	if err := j.Replay(0, scanner.record); err != nil {
		return baselineInfo{}, err
	}
	return scanner.info, nil
}

type journalGroup struct {
	kind      string
	id        string
	part      int
	savepoint string
}

type journalApplier struct {
	ctx       context.Context
	tx        *sql.Tx
	tables    map[string]journalTable
	sql       map[string]string
	group     *journalGroup
	groups    int
	baselines bool
}

func newJournalApplier(ctx context.Context, tx *sql.Tx, tables []journalTable) *journalApplier {
	index := make(map[string]journalTable, len(tables))
	for _, table := range tables {
		index[table.Name] = table
	}
	return &journalApplier{ctx: ctx, tx: tx, tables: index, sql: map[string]string{}}
}

func (a *journalApplier) record(record sessionjournal.Record) error {
	payload, err := decodeJournalPayload(record.Payload)
	if err != nil {
		return err
	}
	switch payload.Kind {
	case "baseline":
		return a.recordBaseline(payload)
	case "txn":
		return a.recordTxn(payload)
	default:
		return fmt.Errorf("%w: unknown journal payload kind %q", ErrUnavailable, payload.Kind)
	}
}

func (a *journalApplier) recordBaseline(payload journalPayload) error {
	if err := a.beginOrContinue("baseline", payload.Baseline, payload.Part); err != nil {
		return err
	}
	if payload.Part == 0 && payload.Reset {
		if err := a.clearTables(); err != nil {
			return err
		}
	}
	for _, row := range payload.Rows {
		if err := a.applyUpsert(row.Table, row.PK, row.Row); err != nil {
			return err
		}
	}
	return a.finishPart(payload)
}

func (a *journalApplier) recordTxn(payload journalPayload) error {
	if err := a.beginOrContinue("txn", payload.Txn, payload.Part); err != nil {
		return err
	}
	for _, change := range payload.Changes {
		if err := a.applyChange(change); err != nil {
			return err
		}
	}
	return a.finishPart(payload)
}

func (a *journalApplier) applyChange(change journalChange) error {
	switch change.Op {
	case "upsert":
		return a.applyUpsert(change.Table, change.PK, change.Row)
	case "delete":
		return a.applyDelete(change.Table, change.PK)
	default:
		return fmt.Errorf("%w: unknown journal row operation %q", ErrUnavailable, change.Op)
	}
}

func (a *journalApplier) beginOrContinue(kind, id string, part int) error {
	if part == 0 {
		if err := a.closeOpenGroup(); err != nil {
			return err
		}
		return a.beginGroup(kind, id)
	}
	return a.requireGroup(kind, id, part)
}

func (a *journalApplier) finishPart(payload journalPayload) error {
	if err := a.applySequences(payload.Sequences); err != nil {
		return err
	}
	a.group.part = payload.Part
	if payload.Last {
		return a.finishGroup()
	}
	return nil
}

func (a *journalApplier) beginGroup(kind, id string) error {
	a.groups++
	savepoint := fmt.Sprintf("session_journal_group_%d", a.groups)
	if _, err := a.tx.ExecContext(a.ctx, `SAVEPOINT `+quoteSQLIdent(savepoint)); err != nil {
		return err
	}
	a.group = &journalGroup{kind: kind, id: id, part: 0, savepoint: savepoint}
	return nil
}

func (a *journalApplier) requireGroup(kind, id string, part int) error {
	if a.group == nil || a.group.kind != kind || a.group.id != id || part != a.group.part+1 {
		return fmt.Errorf("%w: journal group continuity at part %d", ErrUnavailable, part)
	}
	return nil
}

func (a *journalApplier) finishGroup() error {
	if a.group == nil {
		return fmt.Errorf("%w: no open journal group", ErrUnavailable)
	}
	if a.group.kind == "baseline" {
		a.baselines = true
	}
	if _, err := a.tx.ExecContext(a.ctx, `RELEASE `+quoteSQLIdent(a.group.savepoint)); err != nil {
		return err
	}
	a.group = nil
	return nil
}

// closeOpenGroup 丢弃未完成 baseline；未完成事务批不应出现，直接 fail closed。
func (a *journalApplier) closeOpenGroup() error {
	if a.group == nil {
		return nil
	}
	if a.group.kind == "txn" {
		return fmt.Errorf("%w: incomplete journal transaction at part %d", ErrUnavailable, a.group.part)
	}
	if _, err := a.tx.ExecContext(a.ctx, `ROLLBACK TO `+quoteSQLIdent(a.group.savepoint)); err != nil {
		return err
	}
	if _, err := a.tx.ExecContext(a.ctx, `RELEASE `+quoteSQLIdent(a.group.savepoint)); err != nil {
		return err
	}
	a.group = nil
	return nil
}

func (a *journalApplier) finish() error {
	return a.closeOpenGroup()
}

// openJournalReplayDB 打开独立的投影连接；重放期间禁用外键，提交前再统一检查。
func openJournalReplayDB(ctx context.Context, path string) (*sql.DB, error) {
	connector, err := sqlite.NewConnector(path)
	if err != nil {
		return nil, err
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(1)
	for _, pragma := range []string{
		`PRAGMA busy_timeout=5000`, `PRAGMA foreign_keys=OFF`, `PRAGMA journal_mode=WAL`, `PRAGMA synchronous=NORMAL`,
	} {
		if _, err = db.ExecContext(ctx, pragma); err != nil {
			_ = db.Close()
			return nil, err
		}
	}
	return db, nil
}

func (s *Store) replayJournal(ctx context.Context, j *sessionjournal.Journal, from uint64, generation string, baseline int64) error {
	db, err := openJournalReplayDB(ctx, s.databasePath())
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	tables, err := loadJournalTables(ctx, tx)
	if err != nil {
		return err
	}
	applier := newJournalApplier(ctx, tx, tables)
	if err = j.Replay(from, applier.record); err != nil {
		return errors.Join(ErrUnavailable, err)
	}
	if err = applier.finish(); err != nil {
		return err
	}
	if !applier.baselines && from == 0 {
		return fmt.Errorf("%w: journal has no complete baseline", ErrUnavailable)
	}
	applied := int64(-1)
	if next := j.NextSequence(); next > 0 {
		if applied, err = journalApplied(next); err != nil {
			return err
		}
		applied--
	}
	return commitJournalReplay(ctx, tx, journalCheckpoint{generation: generation, applied: applied, baseline: baseline})
}

// commitJournalReplay 在同一事务内推进水位并校验外键；失败回滚保留旧水位，
// 下一次 Open 仍会重试而不是跳过校验。
func commitJournalReplay(ctx context.Context, tx *sql.Tx, cp journalCheckpoint) error {
	if err := updateJournalCheckpoint(ctx, tx, cp); err != nil {
		return err
	}
	if err := verifyJournalForeignKeys(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

func verifyJournalForeignKeys(ctx context.Context, q queryer) error {
	rows, err := q.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	if rows.Next() {
		return fmt.Errorf("%w: journal replay violates foreign keys", ErrUnavailable)
	}
	return rows.Err()
}
