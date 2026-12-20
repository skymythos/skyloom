// Package executionenvironment 保存独立于执行存储的不可变资源定位；定位不替代实时授权。
package executionenvironment

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrConflict = errors.New("execution environment binding conflict")

type selectionKey struct{}
type Selection struct{ MachineID string }

type runtimeConstraintKey struct{}

// RuntimeConstraint 只限制资源定位，不授予权限；读取/准备端必须重查对应 owner 的当前事实。
type RuntimeConstraint struct {
	OwnerID, Kind, EnvironmentID, MachineID string
	Generation                              uint64
}

func WithRuntimeConstraint(ctx context.Context, value RuntimeConstraint) context.Context {
	return context.WithValue(ctx, runtimeConstraintKey{}, value)
}
func RuntimeConstraintFromContext(ctx context.Context) (RuntimeConstraint, bool) {
	value, ok := ctx.Value(runtimeConstraintKey{}).(RuntimeConstraint)
	return value, ok
}

func WithMachine(ctx context.Context, machine string) context.Context {
	return context.WithValue(ctx, selectionKey{}, Selection{machine})
}
func Selected(ctx context.Context) (string, bool) {
	s, ok := ctx.Value(selectionKey{}).(Selection)
	return s.MachineID, ok
}

type Binding struct{ WorkspaceID, MachineID string }
type Store interface {
	Get(context.Context, string, string, string) (Binding, bool, error)
	Bind(context.Context, string, string, string, Binding) error
}
type Router struct{ Store Store }

// Resolve 同时检查项目与会话绑定；创建时先保存定位，防止响应丢失后重试到另一环境。
func (r *Router) Resolve(ctx context.Context, owner, ws, conversation, project string, create bool) (Binding, error) {
	selected, explicit := Selected(ctx)
	result := Binding{WorkspaceID: ws, MachineID: selected}
	bound := false
	for _, resource := range []struct{ kind, id string }{{"conversation", conversation}, {"project", project}} {
		if resource.id == "" {
			continue
		}
		value, ok, err := r.Store.Get(ctx, owner, resource.kind, resource.id)
		if err != nil {
			return Binding{}, err
		}
		if !ok {
			continue
		}
		if (ws != "" && value.WorkspaceID != ws) || (explicit && value.MachineID != selected) || (bound && value != result) {
			return Binding{}, ErrConflict
		}
		result = value
		bound = true
	}
	if result.WorkspaceID == "" {
		return result, nil
	}
	if create {
		// 先绑定项目，避免并发首会话将同一项目分配到不同环境，或给失败方遗留会话绑定。
		for _, resource := range []struct{ kind, id string }{{"project", project}, {"conversation", conversation}} {
			if resource.id == "" {
				continue
			}
			if err := r.Store.Bind(ctx, owner, resource.kind, resource.id, result); err != nil {
				return Binding{}, err
			}
		}
	}
	return result, nil
}

type PostgresStore struct{ Pool *pgxpool.Pool }

func (s *PostgresStore) Migrate(ctx context.Context) error {
	_, err := s.Pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS execution_environment_bindings (
 owner_user_id text NOT NULL, resource_kind text NOT NULL, resource_id text NOT NULL,
 workspace_id text NOT NULL, machine_id text NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(owner_user_id,resource_kind,resource_id))`)
	return err
}
func (s *PostgresStore) Get(ctx context.Context, owner, kind, id string) (Binding, bool, error) {
	var b Binding
	err := s.Pool.QueryRow(ctx, `SELECT workspace_id,machine_id FROM execution_environment_bindings WHERE owner_user_id=$1 AND resource_kind=$2 AND resource_id=$3`, owner, kind, id).Scan(&b.WorkspaceID, &b.MachineID)
	if errors.Is(err, pgx.ErrNoRows) {
		return b, false, nil
	}
	return b, err == nil, err
}
func (s *PostgresStore) Bind(ctx context.Context, owner, kind, id string, b Binding) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if kind == "project" {
		if err = lockProjectBinding(ctx, tx, owner, id, b); err != nil {
			return err
		}
	}
	if kind == "conversation" {
		if err = checkConversationPurgeBinding(ctx, tx, owner, id, b); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO execution_environment_bindings(owner_user_id,resource_kind,resource_id,workspace_id,machine_id) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, owner, kind, id, b.WorkspaceID, b.MachineID)
	if err != nil {
		return err
	}
	var current Binding
	err = tx.QueryRow(ctx, `SELECT workspace_id,machine_id FROM execution_environment_bindings WHERE owner_user_id=$1 AND resource_kind=$2 AND resource_id=$3`, owner, kind, id).Scan(&current.WorkspaceID, &current.MachineID)
	if err != nil {
		return err
	}
	if current != b {
		return ErrConflict
	}
	return tx.Commit(ctx)
}
