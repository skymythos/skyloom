package serverless

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/001_serverless.sql
var migration001 string

//go:embed migrations/002_serverless_runtime_size.sql
var migration002 string

type PostgresRepository struct{ pool *pgxpool.Pool }

func NewPostgresRepository(pool *pgxpool.Pool) (*PostgresRepository, error) {
	if pool == nil {
		return nil, ErrInvalid
	}
	return &PostgresRepository{pool: pool}, nil
}

func (r *PostgresRepository) Migrate(ctx context.Context) error {
	if _, err := r.pool.Exec(ctx, migration001+"\n"+migration002); err != nil {
		return fmt.Errorf("migrate serverless: %w", err)
	}
	return nil
}

func scanFunction(row pgx.Row) (Function, error) {
	var value Function
	err := row.Scan(&value.ID, &value.WorkspaceID, &value.Name, &value.Description, &value.FlowID, &value.FlowVersion, &value.Repository, &value.BaseBranch, &value.GatewayID, &value.Model, &value.RuntimeSize, &value.Enabled, &value.CreatedBy, &value.Revision, &value.CreatedAt, &value.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Function{}, ErrNotFound
	}
	return value, err
}

const functionColumns = `id,workspace_id,name,description,flow_id,flow_version,repository,base_branch,gateway_id,model,runtime_size,enabled,created_by::text,revision,created_at,updated_at`

func (r *PostgresRepository) ListFunctions(ctx context.Context, workspaceID string) ([]Function, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+functionColumns+` FROM serverless_functions WHERE workspace_id=$1 ORDER BY updated_at DESC`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []Function{}
	for rows.Next() {
		value, scanErr := scanFunction(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (r *PostgresRepository) GetFunction(ctx context.Context, workspaceID, id string) (Function, error) {
	return scanFunction(r.pool.QueryRow(ctx, `SELECT `+functionColumns+` FROM serverless_functions WHERE workspace_id=$1 AND id=$2`, workspaceID, id))
}

func (r *PostgresRepository) SaveFunction(ctx context.Context, value Function, expected uint64) (Function, error) {
	if expected == 0 {
		value.Revision = 1
		_, err := r.pool.Exec(ctx, `INSERT INTO serverless_functions(workspace_id,id,name,description,flow_id,flow_version,repository,base_branch,gateway_id,model,runtime_size,enabled,created_by,revision,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,1,$14,$15)`, value.WorkspaceID, value.ID, value.Name, value.Description, value.FlowID, value.FlowVersion, value.Repository, value.BaseBranch, value.GatewayID, value.Model, value.RuntimeSize, value.Enabled, value.CreatedBy, value.CreatedAt, value.UpdatedAt)
		if err != nil {
			return Function{}, ErrConflict
		}
		return value, nil
	}
	updated, err := scanFunction(r.pool.QueryRow(ctx, `UPDATE serverless_functions SET name=$3,description=$4,flow_id=$5,flow_version=$6,repository=$7,base_branch=$8,gateway_id=$9,model=$10,runtime_size=$11,enabled=$12,revision=revision+1,updated_at=$13 WHERE workspace_id=$1 AND id=$2 AND revision=$14 RETURNING `+functionColumns, value.WorkspaceID, value.ID, value.Name, value.Description, value.FlowID, value.FlowVersion, value.Repository, value.BaseBranch, value.GatewayID, value.Model, value.RuntimeSize, value.Enabled, value.UpdatedAt, expected))
	if errors.Is(err, ErrNotFound) {
		return Function{}, ErrConflict
	}
	return updated, err
}

func (r *PostgresRepository) DeleteFunction(ctx context.Context, workspaceID, id string, expected uint64) error {
	result, err := r.pool.Exec(ctx, `DELETE FROM serverless_functions WHERE workspace_id=$1 AND id=$2 AND revision=$3`, workspaceID, id, expected)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return ErrConflict
	}
	return nil
}

func scanTrigger(row pgx.Row) (Trigger, error) {
	var value Trigger
	err := row.Scan(&value.ID, &value.WorkspaceID, &value.FunctionID, &value.Name, &value.Type, &value.Path, &value.Enabled, &value.CreatedBy, &value.Revision, &value.CreatedAt, &value.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Trigger{}, ErrNotFound
	}
	return value, err
}

const triggerColumns = `id,workspace_id,function_id,name,type,path,enabled,created_by::text,revision,created_at,updated_at`

func (r *PostgresRepository) ListTriggers(ctx context.Context, workspaceID string) ([]Trigger, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+triggerColumns+` FROM serverless_triggers WHERE workspace_id=$1 ORDER BY updated_at DESC`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []Trigger{}
	for rows.Next() {
		value, scanErr := scanTrigger(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (r *PostgresRepository) GetTrigger(ctx context.Context, workspaceID, id string) (Trigger, error) {
	return scanTrigger(r.pool.QueryRow(ctx, `SELECT `+triggerColumns+` FROM serverless_triggers WHERE workspace_id=$1 AND id=$2`, workspaceID, id))
}

func (r *PostgresRepository) SaveTrigger(ctx context.Context, value Trigger, expected uint64) (Trigger, error) {
	if expected == 0 {
		value.Revision = 1
		_, err := r.pool.Exec(ctx, `INSERT INTO serverless_triggers(workspace_id,id,function_id,name,type,path,enabled,created_by,revision,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,1,$9,$10)`, value.WorkspaceID, value.ID, value.FunctionID, value.Name, value.Type, value.Path, value.Enabled, value.CreatedBy, value.CreatedAt, value.UpdatedAt)
		if err != nil {
			return Trigger{}, ErrConflict
		}
		return value, nil
	}
	updated, err := scanTrigger(r.pool.QueryRow(ctx, `UPDATE serverless_triggers SET function_id=$3,name=$4,type=$5,path=$6,enabled=$7,revision=revision+1,updated_at=$8 WHERE workspace_id=$1 AND id=$2 AND revision=$9 RETURNING `+triggerColumns, value.WorkspaceID, value.ID, value.FunctionID, value.Name, value.Type, value.Path, value.Enabled, value.UpdatedAt, expected))
	if errors.Is(err, ErrNotFound) {
		return Trigger{}, ErrConflict
	}
	return updated, err
}

func (r *PostgresRepository) DeleteTrigger(ctx context.Context, workspaceID, id string, expected uint64) error {
	result, err := r.pool.Exec(ctx, `DELETE FROM serverless_triggers WHERE workspace_id=$1 AND id=$2 AND revision=$3`, workspaceID, id, expected)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return ErrConflict
	}
	return nil
}

func scanInvocation(row pgx.Row) (Invocation, error) {
	var value Invocation
	var inputs []byte
	err := row.Scan(&value.ID, &value.WorkspaceID, &value.FunctionID, &value.TriggerID, &value.TaskID, &value.Status, &inputs, &value.Failure, &value.CreatedBy, &value.CreatedAt, &value.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Invocation{}, ErrNotFound
	}
	if err == nil {
		err = json.Unmarshal(inputs, &value.Inputs)
	}
	return value, err
}

const invocationColumns = `id,workspace_id,function_id,COALESCE(trigger_id,''),COALESCE(task_id,''),status,inputs,failure,created_by::text,created_at,updated_at`

func (r *PostgresRepository) ListInvocations(ctx context.Context, workspaceID string) ([]Invocation, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+invocationColumns+` FROM serverless_invocations WHERE workspace_id=$1 ORDER BY created_at DESC LIMIT 200`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []Invocation{}
	for rows.Next() {
		value, scanErr := scanInvocation(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (r *PostgresRepository) SaveInvocation(ctx context.Context, value Invocation) error {
	inputs, err := json.Marshal(value.Inputs)
	if err != nil {
		return err
	}
	_, err = r.pool.Exec(ctx, `INSERT INTO serverless_invocations(id,workspace_id,function_id,trigger_id,task_id,status,inputs,failure,created_by,created_at,updated_at) VALUES($1,$2,$3,NULLIF($4,''),NULLIF($5,''),$6,$7,$8,$9,$10,$11)`, value.ID, value.WorkspaceID, value.FunctionID, value.TriggerID, value.TaskID, value.Status, inputs, value.Failure, value.CreatedBy, value.CreatedAt, value.UpdatedAt)
	return err
}

func (r *PostgresRepository) UpdateInvocation(ctx context.Context, value Invocation) error {
	result, err := r.pool.Exec(ctx, `UPDATE serverless_invocations SET task_id=NULLIF($2,''),status=$3,failure=$4,updated_at=$5 WHERE id=$1`, value.ID, value.TaskID, value.Status, value.Failure, value.UpdatedAt)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return ErrNotFound
	}
	return nil
}
