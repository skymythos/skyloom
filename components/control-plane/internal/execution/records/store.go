// Package records 保存执行输入、培养作业和配置；不参与记忆提取或召回。
package records

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type database interface {
	Begin(context.Context) (pgx.Tx, error)
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}
type Store struct{ pool database }

// WithLock 将业务交付串行化；Mem0 写入失败后由原业务 Outbox 重试。
func (s *Store) WithLock(ctx context.Context, key string, operation func(*Store) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, key); err != nil {
		return err
	}
	if err = operation(&Store{pool: tx}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) Get(ctx context.Context, scope projectmemory.Scope, id string) (api.ProjectMemory, error) {
	var value api.ProjectMemory
	err := s.pool.QueryRow(ctx, `SELECT document FROM fusion_operation_records WHERE owner=$1 AND namespace=$2 AND id=$3`, scope.UserID, namespace(scope), id).Scan(&value)
	if errors.Is(err, pgx.ErrNoRows) {
		return value, projectmemory.ErrNotFound
	}
	return value, err
}

func New(ctx context.Context, pool *pgxpool.Pool) (*Store, error) {
	if pool == nil {
		return nil, projectmemory.ErrInvalid
	}
	_, err := pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS fusion_operation_records (
		owner text NOT NULL, namespace text NOT NULL, id text NOT NULL,
		revision bigint NOT NULL, document jsonb NOT NULL,
		PRIMARY KEY(owner, namespace, id));
		CREATE TABLE IF NOT EXISTS fusion_operation_receipts (
		owner text NOT NULL, namespace text NOT NULL, command text NOT NULL,
		digest text NOT NULL, document jsonb NOT NULL,
		PRIMARY KEY(owner, namespace, command));
		CREATE TABLE IF NOT EXISTS fusion_memory_embedding_binding (
		id boolean PRIMARY KEY CHECK(id),
		model_id text NOT NULL,
		dimensions integer NOT NULL CHECK(dimensions > 0),
		bound_at timestamptz NOT NULL)`)
	if err != nil {
		return nil, err
	}
	return &Store{pool: pool}, nil
}

func namespace(scope projectmemory.Scope) string {
	raw, _ := json.Marshal([]string{scope.WorkspaceID, scope.ProjectID, scope.AgentID, scope.AudienceID, scope.Kind})
	return string(raw)
}

func (s *Store) ListProjectMemories(ctx context.Context, scope projectmemory.Scope, disabled bool) ([]api.ProjectMemory, error) {
	rows, err := s.pool.Query(ctx, `SELECT document FROM fusion_operation_records WHERE owner=$1 AND namespace=$2 ORDER BY id`, scope.UserID, namespace(scope))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.ProjectMemory{}
	for rows.Next() {
		var value api.ProjectMemory
		if err = rows.Scan(&value); err != nil {
			return nil, err
		}
		if value.DeletedAt == nil && (disabled || !value.Disabled) {
			out = append(out, value)
		}
	}
	return out, rows.Err()
}

func (s *Store) ApplyProjectMemory(ctx context.Context, command projectmemory.Command) (api.ProjectMemory, error) {
	if !validRecordCommand(command) {
		return api.ProjectMemory{}, projectmemory.ErrInvalid
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return api.ProjectMemory{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	key := namespace(command.Scope)
	_, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, command.Scope.UserID+key)
	if err != nil {
		return api.ProjectMemory{}, err
	}
	raw, _ := json.Marshal(command)
	hash := sha256.Sum256(raw)
	digest := hex.EncodeToString(hash[:])
	prior, found, err := receipt(ctx, tx, command, key, digest)
	if err != nil || found {
		return prior, err
	}
	value, err := mutate(ctx, tx, command, key)
	if err != nil {
		return value, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO fusion_operation_receipts(owner,namespace,command,digest,document) VALUES($1,$2,$3,$4,$5)`, command.Scope.UserID, key, command.IdempotencyKey, digest, value)
	if err == nil {
		err = tx.Commit(ctx)
	}
	return value, err
}

func receipt(ctx context.Context, tx pgx.Tx, command projectmemory.Command, key, digest string) (api.ProjectMemory, bool, error) {
	var previous string
	var value api.ProjectMemory
	err := tx.QueryRow(ctx, `SELECT digest,document FROM fusion_operation_receipts WHERE owner=$1 AND namespace=$2 AND command=$3`, command.Scope.UserID, key, command.IdempotencyKey).Scan(&previous, &value)
	if errors.Is(err, pgx.ErrNoRows) {
		return value, false, nil
	}
	if err != nil {
		return value, false, err
	}
	if previous != digest {
		return value, false, projectmemory.ErrConflict
	}
	return value, true, nil
}

func mutate(ctx context.Context, tx pgx.Tx, command projectmemory.Command, key string) (api.ProjectMemory, error) {
	var previous api.ProjectMemory
	err := tx.QueryRow(ctx, `SELECT document FROM fusion_operation_records WHERE owner=$1 AND namespace=$2 AND id=$3`, command.Scope.UserID, key, command.Memory.ID).Scan(&previous)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return previous, err
	}
	if previous.Revision != command.ExpectedRevision || previous.DeletedAt != nil {
		return previous, projectmemory.ErrConflict
	}
	value := command.Memory
	value.ProjectID, value.Revision, value.UpdatedAt = command.Scope.ProjectID, previous.Revision+1, time.Now().UTC()
	value.CreatedAt = previous.CreatedAt
	if value.CreatedAt.IsZero() {
		value.CreatedAt = value.UpdatedAt
	}
	if command.Operation == "project.memory.delete" {
		value.DeletedAt = &value.UpdatedAt
	}
	_, err = tx.Exec(ctx, `INSERT INTO fusion_operation_records(owner,namespace,id,revision,document) VALUES($1,$2,$3,$4,$5)
		ON CONFLICT(owner,namespace,id) DO UPDATE SET revision=EXCLUDED.revision,document=EXCLUDED.document`, command.Scope.UserID, key, value.ID, value.Revision, value)
	return value, err
}

// MemoryEpoch 是首次启用 Mem0 的固定边界；重启不回填旧对话或旧 Outbox。
func (s *Store) MemoryEpoch(ctx context.Context) (time.Time, error) {
	if _, err := s.pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS fusion_memory_epoch(id boolean PRIMARY KEY CHECK(id),started_at timestamptz NOT NULL);
 INSERT INTO fusion_memory_epoch(id,started_at) VALUES(true,now()) ON CONFLICT DO NOTHING`); err != nil {
		return time.Time{}, err
	}
	var value time.Time
	err := s.pool.QueryRow(ctx, `SELECT started_at FROM fusion_memory_epoch WHERE id=true`).Scan(&value)
	return value, err
}

// BindMemoryEmbedding 将共享记忆向量表绑定到首次生效的 Embedding 模型身份与维度，阻止跨模型隐式混写。
// 例如首次 ("BAAI/bge-m3", 1024) → nil 并落库；同模型更换网关地址或轮换密钥 → nil；改用 ("text-embedding-3", 1024) → projectmemory.ErrConflict。
func (s *Store) BindMemoryEmbedding(ctx context.Context, modelID string, dimensions int) error {
	if modelID == "" || dimensions <= 0 {
		return projectmemory.ErrInvalid
	}
	if _, err := s.pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS fusion_memory_embedding_binding(
		id boolean PRIMARY KEY CHECK(id),
		model_id text NOT NULL,
		dimensions integer NOT NULL CHECK(dimensions > 0),
		bound_at timestamptz NOT NULL
	)`); err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO fusion_memory_embedding_binding(id, model_id, dimensions, bound_at)
	VALUES(true, $1, $2, now()) ON CONFLICT DO NOTHING`, modelID, dimensions); err != nil {
		return err
	}
	var boundModel string
	var boundDimensions int
	if err := s.pool.QueryRow(ctx, `SELECT model_id, dimensions FROM fusion_memory_embedding_binding WHERE id=true`).Scan(&boundModel, &boundDimensions); err != nil {
		return err
	}
	if boundModel != modelID || boundDimensions != dimensions {
		return projectmemory.ErrConflict
	}
	return nil
}

func (s *Store) WithMemoryLock(ctx context.Context, key string, operation func() error) error {
	return s.WithLock(ctx, key, func(*Store) error { return operation() })
}

func validRecordCommand(command projectmemory.Command) bool {
	return (command.Operation == "project.memory.upsert" || command.Operation == "project.memory.delete") && command.Scope.UserID != "" && command.Scope.ProjectID != "" && command.Memory.ID != "" && command.IdempotencyKey != ""
}
