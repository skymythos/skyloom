package employee

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// CultivationSchemaSQL 由统一迁移入口执行；草稿与员工配置分开提交，员工配置仍走原 revision CAS。
//
//go:embed cultivation_schema.sql
var CultivationSchemaSQL string

// CultivationPostgresStore 以 employee 为事务锁粒度，让 owner 与 Workspace 成员的编辑串行化。
type CultivationPostgresStore struct{ pool *pgxpool.Pool }

func NewCultivationPostgresStore(pool *pgxpool.Pool) *CultivationPostgresStore {
	return &CultivationPostgresStore{pool: pool}
}

func (s *CultivationPostgresStore) Load(ctx context.Context, employeeID string) (Cultivation, error) {
	if s == nil || s.pool == nil {
		return Cultivation{}, ErrUnavailable
	}
	return loadCultivationRow(ctx, s.pool, employeeID)
}

func (s *CultivationPostgresStore) Transaction(ctx context.Context, employeeID string, run func(CultivationTransaction) error) error {
	if s == nil || s.pool == nil {
		return ErrUnavailable
	}
	if employeeID == "" {
		return ErrInvalid
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('fusion_cultivation:' || $1,0))`, employeeID); err != nil {
		return err
	}
	if err = run(&cultivationPostgresTx{ctx: ctx, tx: tx, employeeID: employeeID}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

type cultivationPostgresTx struct {
	ctx        context.Context
	tx         pgx.Tx
	employeeID string
}

func (t *cultivationPostgresTx) Load() (Cultivation, error) {
	return loadCultivationRow(t.ctx, t.tx, t.employeeID)
}

func (t *cultivationPostgresTx) Save(value Cultivation, expected uint64) error {
	if value.EmployeeID != t.employeeID {
		return ErrForbidden
	}
	materials, err := json.Marshal(value.Materials)
	if err != nil {
		return fmt.Errorf("encode cultivation materials: %w", err)
	}
	changes, err := json.Marshal(value.Changes)
	if err != nil {
		return fmt.Errorf("encode cultivation changes: %w", err)
	}
	revision := expected + 1
	var tag pgconn.CommandTag
	if expected == 0 {
		tag, err = t.tx.Exec(t.ctx, `INSERT INTO fusion_employee_cultivation(employee_id,authoring_workspace_id,revision,base_employee_revision,materials,guidance,changes,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,now()) ON CONFLICT(employee_id) DO NOTHING`, t.employeeID, value.AuthoringWorkspaceID, revision, value.BaseEmployeeRevision, materials, value.Guidance, changes)
	} else {
		tag, err = t.tx.Exec(t.ctx, `UPDATE fusion_employee_cultivation SET authoring_workspace_id=$3,revision=$4,base_employee_revision=$5,materials=$6,guidance=$7,changes=$8,updated_at=now() WHERE employee_id=$1 AND revision=$2`, t.employeeID, expected, value.AuthoringWorkspaceID, revision, value.BaseEmployeeRevision, materials, value.Guidance, changes)
	}
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrRevisionConflict
	}
	value.Revision = revision
	return nil
}

func (t *cultivationPostgresTx) Receipt(key string) (CultivationReceipt, error) {
	var receipt CultivationReceipt
	var raw []byte
	err := t.tx.QueryRow(t.ctx, `SELECT action,fingerprint,result FROM fusion_employee_cultivation_command WHERE employee_id=$1 AND idempotency_key=$2`, t.employeeID, key).Scan(&receipt.Action, &receipt.Fingerprint, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return receipt, ErrNotFound
	}
	if err != nil {
		return receipt, err
	}
	err = json.Unmarshal(raw, &receipt.Result)
	return receipt, err
}

func (t *cultivationPostgresTx) SaveReceipt(key string, receipt CultivationReceipt) error {
	raw, err := json.Marshal(receipt.Result)
	if err != nil {
		return fmt.Errorf("encode cultivation receipt: %w", err)
	}
	_, err = t.tx.Exec(t.ctx, `INSERT INTO fusion_employee_cultivation_command(employee_id,idempotency_key,action,fingerprint,result) VALUES($1,$2,$3,$4,$5)`, t.employeeID, key, receipt.Action, receipt.Fingerprint, raw)
	return err
}

type cultivationRowQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func loadCultivationRow(ctx context.Context, query cultivationRowQuerier, employeeID string) (Cultivation, error) {
	var value Cultivation
	var materials, changes []byte
	err := query.QueryRow(ctx, `SELECT employee_id,authoring_workspace_id,revision,base_employee_revision,materials,guidance,changes FROM fusion_employee_cultivation WHERE employee_id=$1`, employeeID).Scan(&value.EmployeeID, &value.AuthoringWorkspaceID, &value.Revision, &value.BaseEmployeeRevision, &materials, &value.Guidance, &changes)
	if errors.Is(err, pgx.ErrNoRows) {
		return Cultivation{}, ErrNotFound
	}
	if err != nil {
		return Cultivation{}, err
	}
	if err = json.Unmarshal(materials, &value.Materials); err != nil {
		return Cultivation{}, err
	}
	if err = json.Unmarshal(changes, &value.Changes); err != nil {
		return Cultivation{}, err
	}
	return normalizeCultivation(value), nil
}
