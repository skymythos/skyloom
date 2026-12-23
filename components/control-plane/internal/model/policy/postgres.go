package modelpolicy

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresRepository struct {
	pool *pgxpool.Pool
}

func NewPostgresRepository(pool *pgxpool.Pool) (*PostgresRepository, error) {
	if pool == nil {
		return nil, ErrInvalid
	}
	return &PostgresRepository{pool: pool}, nil
}
func scanModelPolicy(row pgx.Row) (ModelPolicy, error) {
	var value ModelPolicy
	err := row.Scan(&value.WorkspaceID, &value.ModelKey, &value.Enabled, &value.MonthlyTokenLimit, &value.MonthlyCostLimitUSD, &value.Revision, &value.UpdatedBy, &value.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ModelPolicy{}, ErrNotFound
	}
	return value, err
}

func scanModelPurposeSelection(row pgx.Row) (ModelPurposeSelection, error) {
	var value ModelPurposeSelection
	err := row.Scan(&value.WorkspaceID, &value.Purpose, &value.ModelKey, &value.Revision, &value.UpdatedBy, &value.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ModelPurposeSelection{}, ErrNotFound
	}
	return value, err
}
func (r *PostgresRepository) ListModelPolicies(ctx context.Context, workspaceID string) ([]ModelPolicy, error) {
	rows, err := r.pool.Query(ctx, `SELECT workspace_id,model_key,enabled,monthly_token_limit,monthly_cost_limit_usd,revision,updated_by::text,updated_at FROM workspace_model_policies WHERE workspace_id=$1 ORDER BY model_key`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []ModelPolicy{}
	for rows.Next() {
		var value ModelPolicy
		if err = rows.Scan(&value.WorkspaceID, &value.ModelKey, &value.Enabled, &value.MonthlyTokenLimit, &value.MonthlyCostLimitUSD, &value.Revision, &value.UpdatedBy, &value.UpdatedAt); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

// SaveModelPolicy 在同一事务执行策略 CAS 与审计；旧 revision 或审计失败不提交策略修改。
func (r *PostgresRepository) SaveModelPolicy(ctx context.Context, value ModelPolicy, expected uint64) (ModelPolicy, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return ModelPolicy{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if expected == 0 {
		value.Revision = 1
		_, err = tx.Exec(ctx, `INSERT INTO workspace_model_policies(workspace_id,model_key,enabled,monthly_token_limit,monthly_cost_limit_usd,revision,updated_by,updated_at) VALUES($1,$2,$3,$4,$5,1,$6,$7)`, value.WorkspaceID, value.ModelKey, value.Enabled, value.MonthlyTokenLimit, value.MonthlyCostLimitUSD, value.UpdatedBy, value.UpdatedAt)
		if err != nil {
			return ModelPolicy{}, mapInsertModelPolicyError(err)
		}
	} else {
		value, err = scanModelPolicy(tx.QueryRow(ctx, `UPDATE workspace_model_policies SET enabled=$3,monthly_token_limit=$4,monthly_cost_limit_usd=$5,revision=revision+1,updated_by=$6,updated_at=$7 WHERE workspace_id=$1 AND model_key=$2 AND revision=$8 RETURNING workspace_id,model_key,enabled,monthly_token_limit,monthly_cost_limit_usd,revision,updated_by::text,updated_at`, value.WorkspaceID, value.ModelKey, value.Enabled, value.MonthlyTokenLimit, value.MonthlyCostLimitUSD, value.UpdatedBy, value.UpdatedAt, expected))
		if errors.Is(err, ErrNotFound) {
			return ModelPolicy{}, ErrConflict
		}
		if err != nil {
			return ModelPolicy{}, err
		}
	}
	if _, err = tx.Exec(ctx, `INSERT INTO workspace_governance_audit(workspace_id,resource_kind,resource_id,action,actor_user_id,revision,occurred_at) VALUES($1,'model-policy',$2,'save',$3,$4,$5)`, value.WorkspaceID, value.ModelKey, value.UpdatedBy, value.Revision, value.UpdatedAt); err != nil {
		return ModelPolicy{}, err
	}
	return value, tx.Commit(ctx)
}

func (r *PostgresRepository) GetModelPurposeSelection(ctx context.Context, workspaceID string, purpose ModelPurpose) (*ModelPurposeSelection, error) {
	value, err := scanModelPurposeSelection(r.pool.QueryRow(ctx, `SELECT workspace_id,purpose,model_key,revision,updated_by::text,updated_at FROM workspace_model_purpose_selections WHERE workspace_id=$1 AND purpose=$2`, workspaceID, purpose))
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &value, nil
}

// SelectModelPurpose 以 workspace/purpose 唯一键选择模型，并在同一事务记录选择审计。
func (r *PostgresRepository) SelectModelPurpose(ctx context.Context, value ModelPurposeSelection, expected uint64) (ModelPurposeSelection, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return ModelPurposeSelection{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if expected == 0 {
		value, err = scanModelPurposeSelection(tx.QueryRow(ctx, `INSERT INTO workspace_model_purpose_selections(workspace_id,purpose,model_key,revision,updated_by,updated_at) VALUES($1,$2,$3,1,$4,$5) ON CONFLICT (workspace_id,purpose) DO NOTHING RETURNING workspace_id,purpose,model_key,revision,updated_by::text,updated_at`, value.WorkspaceID, value.Purpose, value.ModelKey, value.UpdatedBy, value.UpdatedAt))
	} else {
		value, err = scanModelPurposeSelection(tx.QueryRow(ctx, `UPDATE workspace_model_purpose_selections SET model_key=$3,revision=revision+1,updated_by=$4,updated_at=$5 WHERE workspace_id=$1 AND purpose=$2 AND revision=$6 RETURNING workspace_id,purpose,model_key,revision,updated_by::text,updated_at`, value.WorkspaceID, value.Purpose, value.ModelKey, value.UpdatedBy, value.UpdatedAt, expected))
	}
	if errors.Is(err, ErrNotFound) {
		return ModelPurposeSelection{}, ErrConflict
	}
	if err != nil {
		return ModelPurposeSelection{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO workspace_governance_audit(workspace_id,resource_kind,resource_id,action,actor_user_id,revision,occurred_at) VALUES($1,'model-purpose',$2,'select',$3,$4,$5)`, value.WorkspaceID, value.Purpose, value.UpdatedBy, value.Revision, value.UpdatedAt); err != nil {
		return ModelPurposeSelection{}, err
	}
	return value, tx.Commit(ctx)
}

func mapInsertModelPolicyError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return ErrConflict
	}
	return err
}

var _ Repository = (*PostgresRepository)(nil)
