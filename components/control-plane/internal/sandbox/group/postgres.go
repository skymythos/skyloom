package group

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/001_group_sandboxes.sql
var migration001 string

// PostgresRepository 用专用连接持有 session advisory lock；各 checkpoint 独立提交，
// 不把跨 Provider I/O 的事务留为未提交状态。相同群的不同 CP 进程也共享这把锁。
type PostgresRepository struct{ pool *pgxpool.Pool }

func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{pool: pool}
}

func (r *PostgresRepository) Migrate(ctx context.Context) error {
	_, err := r.pool.Exec(ctx, migration001)
	return err
}

func (r *PostgresRepository) WithGroup(ctx context.Context, id string, fn func(Session) error) (result error) {
	if id == "" {
		return ErrInvalid
	}
	conn, err := r.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	// 带命名空间的64位锁键避免与其他业务的 advisory lock 共用身份。
	_, err = conn.Exec(ctx, "SELECT pg_advisory_lock(hashtextextended('fusion-group-sandbox:' || $1,0))", id)
	if err != nil {
		closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		return errors.Join(err, conn.Hijack().Close(closeCtx))
	}
	defer func() { result = errors.Join(result, unlockGroup(ctx, conn, id)) }()
	session := &postgresSession{conn: conn, id: id}
	if err = session.nextVersion(ctx); err != nil {
		return err
	}
	session.active.Store(true)
	defer session.active.Store(false)
	return fn(session)
}

func unlockGroup(ctx context.Context, conn *pgxpool.Conn, id string) error {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var unlocked bool
	err := conn.QueryRow(cleanup, "SELECT pg_advisory_unlock(hashtextextended('fusion-group-sandbox:' || $1,0))", id).Scan(&unlocked)
	if err == nil && unlocked {
		return nil
	}
	if err == nil {
		err = errors.New("group advisory lock ownership lost")
	}
	return errors.Join(err, conn.Hijack().Close(cleanup))
}

func (r *PostgresRepository) List(ctx context.Context) ([]string, error) {
	rows, err := r.pool.Query(ctx, "SELECT group_chat_id FROM group_sandboxes WHERE state <> 'destroyed' ORDER BY group_chat_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

type postgresSession struct {
	conn    *pgxpool.Conn
	id      string
	version uint64
	active  atomic.Bool
}

func (s *postgresSession) Load(ctx context.Context) (Record, error) {
	return scanGroupRecord(s.conn.QueryRow(ctx, "SELECT record FROM group_sandboxes WHERE group_chat_id=$1", s.id), s.id)
}

func (s *postgresSession) Save(ctx context.Context, r Record) error {
	if r.GroupChatID != s.id || r.EnvironmentID == "" {
		return ErrInvalid
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	result, err := s.conn.Exec(ctx, `INSERT INTO group_sandboxes(group_chat_id,environment_id,state,record)
 VALUES($1,$2,$3,$4) ON CONFLICT(group_chat_id) DO UPDATE SET state=EXCLUDED.state,record=EXCLUDED.record,updated_at=now()
 WHERE group_sandboxes.environment_id=EXCLUDED.environment_id
 AND (group_sandboxes.state <> 'deleting' OR EXCLUDED.state IN ('deleting','destroyed'))
 AND (group_sandboxes.state <> 'destroyed' OR EXCLUDED.state = 'destroyed')`, s.id, r.EnvironmentID, r.State, raw)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return ErrFenced
	}
	return nil
}

// Read 返回无 advisory lock 的只读快照，供 activity 查询；变更仍必须经 WithGroup。
func (r *PostgresRepository) Read(ctx context.Context, id string) (Record, error) {
	return scanGroupRecord(r.pool.QueryRow(ctx, "SELECT record FROM group_sandboxes WHERE group_chat_id=$1", id), id)
}

func scanGroupRecord(row pgx.Row, id string) (Record, error) {
	var raw []byte
	err := row.Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return Record{}, ErrNotFound
	}
	if err != nil {
		return Record{}, err
	}
	var record Record
	if err = json.Unmarshal(raw, &record); err != nil {
		return Record{}, err
	}
	if record.GroupChatID != id {
		return Record{}, ErrInvalid
	}
	return record, nil
}

var _ Repository = (*PostgresRepository)(nil)
