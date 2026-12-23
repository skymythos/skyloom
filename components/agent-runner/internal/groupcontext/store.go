// Package groupcontext 保存当前 Runner 的受权聊天投影，不拥有共享群历史。
package groupcontext

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	_ "modernc.org/sqlite"
)

var ErrWaitingContext = errors.New("groupchat.waiting_context")
var ErrConflict = errors.New("groupchat.conflict")
var ErrForbidden = errors.New("groupchat.forbidden")

// Store 的本地正文可重建；FULL/WAL 事务提交后才能产生 ACK。
type Store struct {
	db    *sql.DB
	owner string
}

func Open(root, owner string) (*Store, error) {
	if owner == "" || !filepath.IsAbs(root) {
		return nil, ErrForbidden
	}
	if e := os.MkdirAll(root, 0700); e != nil {
		return nil, e
	}
	for path := root; path != filepath.Dir(path); path = filepath.Dir(path) {
		st, e := os.Lstat(path)
		if e != nil {
			return nil, e
		}
		if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			return nil, ErrForbidden
		}
	}
	file := filepath.Join(root, "projection.sqlite")
	existing := false
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if st, e := os.Lstat(file + suffix); e == nil {
			if !st.Mode().IsRegular() {
				return nil, ErrForbidden
			}
			if suffix == "" {
				existing = true
			}
		} else if !errors.Is(e, os.ErrNotExist) {
			return nil, e
		}
	}
	if existing {
		ro, e := sql.Open("sqlite", "file:"+filepath.ToSlash(file)+"?mode=ro")
		if e != nil {
			return nil, e
		}
		var saved string
		e = ro.QueryRow(`SELECT owner FROM identity`).Scan(&saved)
		_ = ro.Close()
		if e != nil || saved != owner {
			return nil, ErrForbidden
		}
	}
	db, e := sql.Open("sqlite", file)
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(1)
	for _, stmt := range []string{`PRAGMA journal_mode=WAL`, `PRAGMA synchronous=FULL`, `PRAGMA busy_timeout=5000`,
		`CREATE TABLE IF NOT EXISTS identity(owner TEXT PRIMARY KEY)`,
		`CREATE TABLE IF NOT EXISTS consumers(consumer TEXT PRIMARY KEY,runtime_generation TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS projections(consumer TEXT NOT NULL,group_id TEXT NOT NULL,topic_id TEXT NOT NULL,generation TEXT NOT NULL,revision INTEGER NOT NULL,applied_seq INTEGER NOT NULL,snapshot_id TEXT NOT NULL,PRIMARY KEY(consumer,group_id,topic_id))`,
		`CREATE TABLE IF NOT EXISTS snapshots(id TEXT PRIMARY KEY,document BLOB NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS frozen(turn_id TEXT PRIMARY KEY,consumer TEXT NOT NULL,snapshot_id TEXT NOT NULL)`} {
		if _, e = db.Exec(stmt); e != nil {
			_ = db.Close()
			return nil, e
		}
	}
	if _, e = db.Exec(`INSERT OR IGNORE INTO identity(owner) VALUES(?)`, owner); e != nil {
		_ = db.Close()
		return nil, e
	}
	if e = os.Chmod(file, 0600); e != nil {
		_ = db.Close()
		return nil, e
	}
	return &Store{db, owner}, nil
}
func (s *Store) Close() error { return s.db.Close() }

// Activate 仅由受管 RPC 在核对运行 metadata 后调用，轮换实例时清除旧投影准入状态。
func (s *Store) Activate(ctx context.Context, b gc.Binding) error {
	if b.OwnerID != s.owner || b.ConsumerID == "" || b.RuntimeGeneration == "" {
		return ErrForbidden
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var prior string
	e = tx.QueryRowContext(ctx, `SELECT runtime_generation FROM consumers WHERE consumer=?`, b.ConsumerID).Scan(&prior)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return e
	}
	if prior != "" && prior != b.RuntimeGeneration {
		if _, e = tx.ExecContext(ctx, `DELETE FROM projections WHERE consumer=?`, b.ConsumerID); e != nil {
			return e
		}
	}
	_, e = tx.ExecContext(ctx, `INSERT INTO consumers(consumer,runtime_generation) VALUES(?,?) ON CONFLICT(consumer) DO UPDATE SET runtime_generation=excluded.runtime_generation`, b.ConsumerID, b.RuntimeGeneration)
	if e != nil {
		return e
	}
	return tx.Commit()
}
func (s *Store) binding(ctx context.Context, tx *sql.Tx, b gc.Binding) error {
	if b.OwnerID != s.owner {
		return ErrForbidden
	}
	var generation string
	e := tx.QueryRowContext(ctx, `SELECT runtime_generation FROM consumers WHERE consumer=?`, b.ConsumerID).Scan(&generation)
	if e != nil || generation != b.RuntimeGeneration {
		return ErrForbidden
	}
	return nil
}

// Apply 核验完整快照并原子推进投影。N=8 成功返回 ACK(8)；旧 revision、正文损坏或倒退返回错误，无 ACK。
func (s *Store) Apply(ctx context.Context, snap gc.Snapshot, b gc.Binding) (gc.Ack, error) {
	if snap.GroupChatID == "" || snap.TopicID == "" || snap.Generation == "" || snap.AudienceRevision < 1 || snap.HistoryFrom < 1 || snap.CutoffSeq < 0 || snap.ProjectionScope == "" || snap.Digest != gc.SnapshotDigest(snap) || snap.SnapshotID != snap.Digest {
		return gc.Ack{}, ErrWaitingContext
	}
	if snap.SummaryThrough == 0 {
		if snap.Summary != "" || snap.SummaryPolicy != "" || len(snap.SummaryReferences) > 0 {
			return gc.Ack{}, ErrWaitingContext
		}
	} else {
		if snap.SummaryThrough > snap.CutoffSeq || snap.SummaryPolicy != "excerpt-v1" || snap.Summary == "" || len(snap.SummaryReferences) == 0 {
			return gc.Ack{}, ErrWaitingContext
		}
		var last int64
		refs := map[string]bool{}
		for _, ref := range snap.SummaryReferences {
			if ref.MessageID == "" || ref.Revision < 1 || ref.Seq <= last || ref.Seq < snap.HistoryFrom || ref.Seq > snap.SummaryThrough || len(ref.Digest) != 64 || refs[ref.MessageID] {
				return gc.Ack{}, ErrWaitingContext
			}
			refs[ref.MessageID] = true
			last = ref.Seq
		}
		if last != snap.SummaryThrough {
			return gc.Ack{}, ErrWaitingContext
		}
	}
	var priorSeq int64 = snap.SummaryThrough
	seen := map[string]bool{}
	for _, m := range snap.Messages {
		if m.Seq <= priorSeq || m.Seq < snap.HistoryFrom || m.Seq > snap.CutoffSeq || m.Revision < 1 || m.MessageID == "" || seen[m.MessageID] || gc.Digest([]byte(m.Text)) != m.Digest {
			return gc.Ack{}, ErrWaitingContext
		}
		seen[m.MessageID] = true
		priorSeq = m.Seq
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return gc.Ack{}, e
	}
	defer tx.Rollback()
	if e = s.binding(ctx, tx, b); e != nil {
		return gc.Ack{}, e
	}
	var gen string
	var rev, seq int64
	e = tx.QueryRowContext(ctx, `SELECT generation,revision,applied_seq FROM projections WHERE consumer=? AND group_id=? AND topic_id=?`, b.ConsumerID, snap.GroupChatID, snap.TopicID).Scan(&gen, &rev, &seq)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return gc.Ack{}, e
	}
	if e == nil && (gen != snap.Generation || rev > snap.AudienceRevision || rev == snap.AudienceRevision && seq > snap.CutoffSeq) {
		return gc.Ack{}, ErrConflict
	}
	data, _ := json.Marshal(snap)
	if _, e = tx.ExecContext(ctx, `INSERT OR IGNORE INTO snapshots(id,document) VALUES(?,?)`, snap.SnapshotID, data); e != nil {
		return gc.Ack{}, e
	}
	_, e = tx.ExecContext(ctx, `INSERT INTO projections(consumer,group_id,topic_id,generation,revision,applied_seq,snapshot_id) VALUES(?,?,?,?,?,?,?) ON CONFLICT(consumer,group_id,topic_id) DO UPDATE SET generation=excluded.generation,revision=excluded.revision,applied_seq=excluded.applied_seq,snapshot_id=excluded.snapshot_id`, b.ConsumerID, snap.GroupChatID, snap.TopicID, snap.Generation, snap.AudienceRevision, snap.CutoffSeq, snap.SnapshotID)
	if e != nil {
		return gc.Ack{}, e
	}
	if e = tx.Commit(); e != nil {
		return gc.Ack{}, e
	}
	return gc.Acknowledge(snap, b), nil
}

// Freeze 固定原 Turn 对应的已提交投影；新消息只能推进下轮投影，不能改写此记录。
func (s *Store) Freeze(ctx context.Context, turnID string, b gc.Binding, snapshotID string) (gc.Snapshot, error) {
	if turnID == "" || snapshotID == "" {
		return gc.Snapshot{}, ErrWaitingContext
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return gc.Snapshot{}, e
	}
	defer tx.Rollback()
	if e = s.binding(ctx, tx, b); e != nil {
		return gc.Snapshot{}, e
	}
	var prior, consumer string
	e = tx.QueryRowContext(ctx, `SELECT snapshot_id,consumer FROM frozen WHERE turn_id=?`, turnID).Scan(&prior, &consumer)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return gc.Snapshot{}, e
	}
	if e == nil && (prior != snapshotID || consumer != b.ConsumerID) {
		return gc.Snapshot{}, ErrConflict
	}
	var data []byte
	e = tx.QueryRowContext(ctx, `SELECT document FROM snapshots WHERE id=?`, snapshotID).Scan(&data)
	if e != nil {
		return gc.Snapshot{}, ErrWaitingContext
	}
	var snap gc.Snapshot
	if json.Unmarshal(data, &snap) != nil || gc.SnapshotDigest(snap) != snap.Digest {
		return snap, ErrWaitingContext
	}
	var current, generation string
	var revision int64
	e = tx.QueryRowContext(ctx, `SELECT snapshot_id,generation,revision FROM projections WHERE consumer=? AND group_id=? AND topic_id=?`, b.ConsumerID, snap.GroupChatID, snap.TopicID).Scan(&current, &generation, &revision)
	if e != nil || generation != snap.Generation || revision != snap.AudienceRevision || (prior == "" && current != snapshotID) {
		return gc.Snapshot{}, ErrWaitingContext
	}
	_, e = tx.ExecContext(ctx, `INSERT OR IGNORE INTO frozen(turn_id,consumer,snapshot_id) VALUES(?,?,?)`, turnID, b.ConsumerID, snapshotID)
	if e != nil {
		return snap, e
	}
	return snap, tx.Commit()
}

// Invalidate 阻止新准入，不承诺从正在运行的模型中擦除原文；调用方须停止原生 Session 复用。
func (s *Store) Invalidate(ctx context.Context, b gc.Binding, groupID string) error {
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = s.binding(ctx, tx, b); e != nil {
		return e
	}
	_, e = tx.ExecContext(ctx, `DELETE FROM projections WHERE consumer=? AND group_id=?`, b.ConsumerID, groupID)
	if e != nil {
		return e
	}
	return tx.Commit()
}
