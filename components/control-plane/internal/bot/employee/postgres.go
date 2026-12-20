package employee

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// SchemaSQL 由统一迁移入口执行，不在服务构造器中隐式建表。
//
//go:embed schema.sql
var SchemaSQL string

type PostgresStore struct{ pool *pgxpool.Pool }

func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore { return &PostgresStore{pool: pool} }

// 同 owner 使用事务级 advisory lock：Root、形成去重、CAS 与幂等回执共用一个提交点。
// 不同 owner 互不持锁；角色/能力等外部 I/O 在服务层事务外核对。
func (s *PostgresStore) Transaction(ctx context.Context, owner string, run func(Transaction) error) error {
	if s == nil || s.pool == nil {
		return ErrUnavailable
	}
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	if _, e = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('fusion_employee:' || $1,0))`, owner); e != nil {
		return e
	}
	if e = run(&postgresTransaction{ctx: ctx, tx: tx, owner: owner}); e != nil {
		return e
	}
	return tx.Commit(ctx)
}

const employeeSelect = `SELECT e.employee_id,e.owner_user_id,e.kind,e.display_name,e.avatar_preset,e.lifecycle,e.revision,e.formation_ref,e.formation_key,e.created_at,e.updated_at,e.configuration,e.template_id,e.authoring_workspace_id,e.author_user_id,e.last_editor_user_id,e.read_only,e.source_employee_id,e.source_asset_id,e.source_version,e.source_workspace_id,e.share_asset_id,e.share_version,e.share_employee_revision FROM fusion_employee e `

func scanEmployee(row pgx.Row) (Instance, error) {
	var value Instance
	var raw []byte
	err := row.Scan(&value.EmployeeID, &value.OwnerUserID, &value.Kind, &value.DisplayName, &value.AvatarPreset, &value.Lifecycle, &value.Revision, &value.FormationRef, &value.FormationKey, &value.CreatedAt, &value.UpdatedAt, &raw, &value.TemplateID, &value.AuthoringWorkspaceID, &value.AuthorUserID, &value.LastEditorUserID, &value.ReadOnly, &value.SourceEmployeeID, &value.SourceAssetID, &value.SourceVersion, &value.SourceWorkspaceID, &value.ShareAssetID, &value.ShareVersion, &value.ShareEmployeeRevision)
	if errors.Is(err, pgx.ErrNoRows) {
		return Instance{}, ErrNotFound
	}
	if err != nil {
		return Instance{}, err
	}
	if err := json.Unmarshal(raw, &value.Configuration); err != nil {
		return Instance{}, err
	}
	return value, nil
}
func (s *PostgresStore) Get(ctx context.Context, owner, id string) (Instance, error) {
	if s == nil || s.pool == nil {
		return Instance{}, ErrUnavailable
	}
	return scanEmployee(s.pool.QueryRow(ctx, employeeSelect+`WHERE e.owner_user_id=$1 AND e.employee_id=$2`, owner, id))
}

// GetVisible 只放行 owner 自己的实例或归属可访问 Workspace 的专业定义；直接雇佣不会跨 owner 暴露。
func (s *PostgresStore) GetVisible(ctx context.Context, caller string, workspaces []string, id string) (Instance, error) {
	if s == nil || s.pool == nil {
		return Instance{}, ErrUnavailable
	}
	return scanEmployee(s.pool.QueryRow(ctx, employeeSelect+`WHERE e.employee_id=$3 AND (e.owner_user_id=$1 OR (e.kind='professional' AND e.authoring_workspace_id<>'' AND e.authoring_workspace_id=ANY($2::text[])))`, caller, workspaces, id))
}

// DisplayIdentity 仅包含员工的公开展示名与角色类别，不携带 owner 或绑定详情。
type DisplayIdentity struct {
	ID   string
	Name string
	Kind Kind
}

// ResolveDisplayNames 仅解析调用方已授权资源引用的员工 ID，包含退休员工；
// 调用方必须先完成资源及历史范围授权，结果不含所有者或绑定信息。
func (s *PostgresStore) ResolveDisplayNames(ctx context.Context, ids []string) (map[string]DisplayIdentity, error) {
	result := map[string]DisplayIdentity{}
	if len(ids) == 0 {
		return result, nil
	}
	if s == nil || s.pool == nil {
		return nil, ErrUnavailable
	}
	rows, err := s.pool.Query(ctx, `SELECT employee_id,kind,display_name FROM fusion_employee WHERE employee_id = ANY($1::text[])`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var item DisplayIdentity
		if err = rows.Scan(&item.ID, &item.Kind, &item.Name); err != nil {
			return nil, err
		}
		result[item.ID] = item
	}
	return result, rows.Err()
}
func (s *PostgresStore) List(ctx context.Context, owner string, r ListRequest) ([]Instance, int, error) {
	if s == nil || s.pool == nil {
		return nil, 0, ErrUnavailable
	}
	if r.Page < 1 || r.Size < 1 || r.Size > 100 || r.Page > math.MaxInt/r.Size {
		return nil, 0, ErrInvalid
	}
	// repeatable read 让 total 与分页行来自同一目录快照。
	tx, e := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if e != nil {
		return nil, 0, e
	}
	defer tx.Rollback(ctx)
	items, total, err := listEmployees(ctx, tx, `WHERE e.owner_user_id=$1 AND ($2='' OR e.lifecycle=$2) AND ($3='' OR e.kind=$3)`, []any{owner, string(r.Lifecycle), string(r.Kind)}, r)
	if err != nil {
		return nil, 0, err
	}
	if e = tx.Commit(ctx); e != nil {
		return nil, 0, e
	}
	return items, total, nil
}

// ListVisible 返回 owner 自己的实例与归属可访问 Workspace 的专业定义，计数和分页使用同一范围。
func (s *PostgresStore) ListVisible(ctx context.Context, caller string, workspaces []string, r ListRequest) ([]Instance, int, error) {
	if s == nil || s.pool == nil {
		return nil, 0, ErrUnavailable
	}
	if r.Page < 1 || r.Size < 1 || r.Size > 100 || r.Page > math.MaxInt/r.Size {
		return nil, 0, ErrInvalid
	}
	tx, e := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if e != nil {
		return nil, 0, e
	}
	defer func() { _ = tx.Rollback(ctx) }()
	where := `WHERE (e.owner_user_id=$1 OR (e.kind='professional' AND e.authoring_workspace_id<>'' AND e.authoring_workspace_id=ANY($2::text[]))) AND ($3='' OR e.lifecycle=$3) AND ($4='' OR e.kind=$4)`
	items, total, e := listEmployees(ctx, tx, where, []any{caller, workspaces, string(r.Lifecycle), string(r.Kind)}, r)
	if e != nil {
		return nil, 0, e
	}
	if e = tx.Commit(ctx); e != nil {
		return nil, 0, e
	}
	return items, total, nil
}

// listEmployees 在同一只读事务内完成计数与分页，避免 total 与行来自不同快照。
func listEmployees(ctx context.Context, tx pgx.Tx, where string, args []any, r ListRequest) ([]Instance, int, error) {
	var total int
	if e := tx.QueryRow(ctx, `SELECT count(*) FROM fusion_employee e `+where, args...).Scan(&total); e != nil {
		return nil, 0, e
	}
	query := employeeSelect + where + ` ORDER BY e.created_at,e.employee_id LIMIT $` + strconv.Itoa(len(args)+1) + ` OFFSET $` + strconv.Itoa(len(args)+2)
	rows, e := tx.Query(ctx, query, append(args, r.Size, (r.Page-1)*r.Size)...)
	if e != nil {
		return nil, 0, e
	}
	defer rows.Close()
	items := []Instance{}
	for rows.Next() {
		v, err := scanEmployee(rows)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, v)
	}
	if e = rows.Err(); e != nil {
		return nil, 0, e
	}
	return items, total, nil
}

// SaveShare 只更新共享发布指针，保留配置 revision；CAS 用调用方读到的 revision。
func (s *PostgresStore) SaveShare(ctx context.Context, owner, id, assetID, version string, employeeRevision, expectedRevision uint64, editor string) error {
	if s == nil || s.pool == nil {
		return ErrUnavailable
	}
	tag, err := s.pool.Exec(ctx, `UPDATE fusion_employee SET share_asset_id=$4,share_version=$5,share_employee_revision=$6,last_editor_user_id=$7,updated_at=now() WHERE owner_user_id=$1 AND employee_id=$2 AND revision=$3`, owner, id, expectedRevision, assetID, version, employeeRevision, editor)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrRevisionConflict
	}
	return nil
}

type postgresTransaction struct {
	ctx   context.Context
	tx    pgx.Tx
	owner string
}

func (t *postgresTransaction) Get(id string) (Instance, error) {
	return scanEmployee(t.tx.QueryRow(t.ctx, employeeSelect+`WHERE e.owner_user_id=$1 AND e.employee_id=$2`, t.owner, id))
}
func (t *postgresTransaction) FindRoot() (Instance, error) {
	return scanEmployee(t.tx.QueryRow(t.ctx, employeeSelect+`WHERE e.owner_user_id=$1 AND e.kind='root'`, t.owner))
}
func (t *postgresTransaction) FindFormation(key string) (Instance, error) {
	return scanEmployee(t.tx.QueryRow(t.ctx, employeeSelect+`WHERE e.owner_user_id=$1 AND e.formation_key=$2`, t.owner, key))
}
func (t *postgresTransaction) Save(v Instance) error {
	if v.OwnerUserID != t.owner {
		return ErrForbidden
	}
	raw, e := json.Marshal(v.Configuration)
	if e != nil {
		return e
	}
	tag, e := t.tx.Exec(t.ctx, `INSERT INTO fusion_employee(employee_id,owner_user_id,kind,display_name,lifecycle,revision,formation_ref,formation_key,created_at,updated_at,avatar_preset,configuration,template_id,authoring_workspace_id,author_user_id,last_editor_user_id,read_only,source_employee_id,source_asset_id,source_version,source_workspace_id,share_asset_id,share_version,share_employee_revision) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24) ON CONFLICT(employee_id) DO UPDATE SET display_name=excluded.display_name,avatar_preset=excluded.avatar_preset,lifecycle=excluded.lifecycle,revision=excluded.revision,configuration=excluded.configuration,last_editor_user_id=excluded.last_editor_user_id,share_asset_id=excluded.share_asset_id,share_version=excluded.share_version,share_employee_revision=excluded.share_employee_revision,updated_at=excluded.updated_at WHERE fusion_employee.owner_user_id=excluded.owner_user_id AND fusion_employee.revision=excluded.revision-1`, v.EmployeeID, v.OwnerUserID, v.Kind, v.DisplayName, v.Lifecycle, v.Revision, v.FormationRef, v.FormationKey, v.CreatedAt, v.UpdatedAt, v.AvatarPreset, raw, v.TemplateID, v.AuthoringWorkspaceID, v.AuthorUserID, v.LastEditorUserID, v.ReadOnly, v.SourceEmployeeID, v.SourceAssetID, v.SourceVersion, v.SourceWorkspaceID, v.ShareAssetID, v.ShareVersion, v.ShareEmployeeRevision)
	if e != nil {
		return e
	}
	if tag.RowsAffected() != 1 {
		return ErrRevisionConflict
	}
	return nil
}
func (t *postgresTransaction) Receipt(key string) (CommandReceipt, error) {
	var r CommandReceipt
	var raw []byte
	e := t.tx.QueryRow(t.ctx, `SELECT action,fingerprint,result FROM fusion_employee_command WHERE owner_user_id=$1 AND idempotency_key=$2`, t.owner, key).Scan(&r.Action, &r.Fingerprint, &raw)
	if errors.Is(e, pgx.ErrNoRows) {
		return r, ErrNotFound
	}
	if e != nil {
		return r, e
	}
	e = json.Unmarshal(raw, &r.Result)
	return r, e
}
func (t *postgresTransaction) SaveReceipt(key string, r CommandReceipt) error {
	raw, e := json.Marshal(r.Result)
	if e != nil {
		return fmt.Errorf("encode employee receipt: %w", e)
	}
	_, e = t.tx.Exec(t.ctx, `INSERT INTO fusion_employee_command(owner_user_id,idempotency_key,action,fingerprint,result) VALUES($1,$2,$3,$4,$5)`, t.owner, key, r.Action, r.Fingerprint, raw)
	return e
}
