package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

// WorkspaceEditError 的码描述拒绝原因，不能依赖错误文本决定是否重放文件动作。
type WorkspaceEditError struct{ Code string }

func (e *WorkspaceEditError) Error() string { return e.Code }

func editFailure(code string) error { return &WorkspaceEditError{Code: code} }

// WorkspaceResource 绑定经过服务端解析的根对象；Path 永不发送给浏览器。
type WorkspaceResource struct {
	ID, Path, Identity, SourceFence string
	Generation                      uint64
	Control                         workspaceedit.Control
	ProjectBound                    bool
}

// WorkspaceFileReceipt 保存磁盘操作前后的证据，而非把数据库提交伪装为磁盘原子性。
// Intent 不保存原始内容，只保存动作、内容摘要与用于核对的身份。
type WorkspaceFileReceipt struct {
	TempPath                                string
	ResourceID, RequestID, Digest, HolderID string
	SourceFence                             string
	Generation, Fence                       uint64
	Phase                                   string
	Intent, Before, Planned, After          json.RawMessage
	Result                                  workspaceedit.FileEditResult
	WasUnknown, Resolved                    bool
	CreatedAt, UpdatedAt                    time.Time
}

func (s *Store) initializeWorkspaceEdits(ctx context.Context) error {
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS workspace_edit_resources (id TEXT PRIMARY KEY, path TEXT NOT NULL UNIQUE, document BLOB NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS workspace_file_receipts (resource TEXT NOT NULL, request TEXT NOT NULL, digest TEXT NOT NULL, phase TEXT NOT NULL, resolved INTEGER NOT NULL DEFAULT 0, document BLOB NOT NULL, PRIMARY KEY(resource,request))`,
		`DROP TABLE IF EXISTS workspace_writers`,
		`CREATE TABLE IF NOT EXISTS workspace_runtime_source (singleton INTEGER PRIMARY KEY CHECK (singleton=1), identity TEXT NOT NULL)`,
	} {
		if _, err := s.db.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

func readWorkspaceResource(ctx context.Context, tx *sql.Tx, id string) (WorkspaceResource, error) {
	var raw []byte
	if err := tx.QueryRowContext(ctx, `SELECT document FROM workspace_edit_resources WHERE id=?`, id).Scan(&raw); err != nil {
		return WorkspaceResource{}, err
	}
	var resource WorkspaceResource
	err := json.Unmarshal(raw, &resource)
	return resource, err
}

func putWorkspaceResource(ctx context.Context, tx *sql.Tx, resource WorkspaceResource) error {
	raw, err := json.Marshal(resource)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO workspace_edit_resources(id,path,document) VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET document=excluded.document`, resource.ID, resource.Path, raw)
	return err
}

// RegisterWorkspaceResource 固定根对象身份；同路径换目录必须拒绝，不能静默产生新权限。
// 新 generation 使旧租约失效，保留 fence 和所有原文件回执。
func (s *Store) RegisterWorkspaceResource(ctx context.Context, resource WorkspaceResource) error {
	if resource.ID == "" || resource.Path == "" || resource.Identity == "" || resource.Generation == 0 {
		return editFailure("invalid")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	resource, err = registeredWorkspaceResource(ctx, tx, resource)
	if err != nil {
		return err
	}
	if err = putWorkspaceResource(ctx, tx, resource); err != nil {
		return err
	}
	return tx.Commit()
}

func registeredWorkspaceResource(ctx context.Context, tx *sql.Tx, resource WorkspaceResource) (WorkspaceResource, error) {
	old, err := readWorkspaceResource(ctx, tx, resource.ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return WorkspaceResource{}, err
	}
	if err == nil {
		if old.Path != resource.Path || old.Identity != resource.Identity || old.Generation == resource.Generation && old.SourceFence != resource.SourceFence {
			return WorkspaceResource{}, editFailure("source_changed")
		}
		resource.Control = old.Control
		if old.Generation != resource.Generation {
			resource.Control = idleWorkspaceControl(resource, old.Control.Fence+1)
		}
	} else {
		resource.Control = idleWorkspaceControl(resource, 0)
	}
	return resource, nil
}

// InvalidateWorkspaceGrants advances every resource fence after a new root owner is established.
// Ordinary reloads must not call this method because it permanently invalidates active clients.
func (s *Store) InvalidateWorkspaceGrants(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	resources, err := readWorkspaceResources(ctx, tx)
	if err != nil {
		return err
	}
	for _, resource := range resources {
		resource.Control = idleWorkspaceControl(resource, resource.Control.Fence+1)
		if err = putWorkspaceResource(ctx, tx, resource); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func readWorkspaceResources(ctx context.Context, tx *sql.Tx) ([]WorkspaceResource, error) {
	rows, err := tx.QueryContext(ctx, `SELECT document FROM workspace_edit_resources ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	resources := make([]WorkspaceResource, 0)
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		var resource WorkspaceResource
		if err = json.Unmarshal(raw, &resource); err != nil {
			return nil, err
		}
		resources = append(resources, resource)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return resources, nil
}

// RebindEphemeralWorkspaceResources 在临时虚拟 inode 文件系统（如 gVisor 9p）上重建容器启动时，
// 重新核对已有资源路径的当前目录身份并刷新其 SourceFence 与 Fence，同时保持历史文件回执的原 SourceFence 不变。
func (s *Store) RebindEphemeralWorkspaceResources(ctx context.Context, inspect func(path string) (string, bool), sourceFence func(id, identity string, generation uint64) string) error {
	if inspect == nil || sourceFence == nil {
		return editFailure("invalid")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	resources, err := readWorkspaceResources(ctx, tx)
	if err != nil {
		return err
	}
	for _, resource := range resources {
		updated, changed, rebindErr := rebindEphemeralResource(resource, inspect, sourceFence)
		if rebindErr != nil {
			return rebindErr
		}
		if !changed {
			continue
		}
		if err = putWorkspaceResource(ctx, tx, updated); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func rebindEphemeralResource(resource WorkspaceResource, inspect func(path string) (string, bool), sourceFence func(id, identity string, generation uint64) string) (WorkspaceResource, bool, error) {
	identity, ok := inspect(resource.Path)
	if !ok || identity == "" || identity == resource.Identity {
		return resource, false, nil
	}
	nextFence := sourceFence(resource.ID, identity, resource.Generation)
	if nextFence == "" {
		return WorkspaceResource{}, false, editFailure("invalid")
	}
	resource.Identity = identity
	resource.SourceFence = nextFence
	resource.Control = idleWorkspaceControl(resource, resource.Control.Fence+1)
	return resource, true, nil
}

func idleWorkspaceControl(resource WorkspaceResource, fence uint64) workspaceedit.Control {
	return workspaceedit.Control{ResourceID: resource.ID, SourceFence: resource.SourceFence, Generation: resource.Generation, State: "idle", Fence: fence}
}

// QueryWorkspaceControl 返回当前根的来源元数据，不授予或延长人工独占权。
// 例如存在 unknown 收据时仍返回 ready；原请求的结果应由 QueryWorkspaceFile 查询。
func (s *Store) QueryWorkspaceControl(ctx context.Context, id string, _ time.Time) (workspaceedit.Control, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return workspaceedit.Control{}, err
	}
	defer func() { _ = tx.Rollback() }()
	resource, err := readWorkspaceResource(ctx, tx, id)
	if err != nil {
		return workspaceedit.Control{}, err
	}
	return workspaceedit.Control{ResourceID: resource.ID, Generation: resource.Generation, SourceFence: resource.SourceFence, State: "ready"}, nil
}
