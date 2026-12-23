package remotetask

import "context"

// BlockTaskEmployeeLearning 保留原引用并释放租约，缺 Key 不算依赖重试或成功。
func (r *PostgresRepository) BlockTaskEmployeeLearning(ctx context.Context, ref TaskEmployeeLearningRef) error {
	if r == nil || r.pool == nil || ref.TaskID == "" || ref.LeaseToken == "" || ref.ExecutionGeneration < 1 {
		return errRecordConflict
	}
	tag, err := r.pool.Exec(ctx, `UPDATE task_employee_learning_refs
SET state='credentials_required',failure_code='learning.personal_credential_required',lease_token=NULL,lease_until=NULL,updated_at=clock_timestamp()
WHERE task_id=$1 AND execution_generation=$2 AND state='leased' AND lease_token=$3`, ref.TaskID, ref.ExecutionGeneration, ref.LeaseToken)
	if err == nil && tag.RowsAffected() != 1 {
		return errRecordConflict
	}
	return err
}

func (r *PostgresRepository) BlockedTaskEmployeeLearning(ctx context.Context) ([]TaskEmployeeLearningRef, error) {
	rows, err := r.pool.Query(ctx, `WITH candidates AS (
SELECT task_id,execution_generation FROM task_employee_learning_refs
WHERE state='credentials_required' ORDER BY updated_at,task_id FOR UPDATE SKIP LOCKED LIMIT 50
) UPDATE task_employee_learning_refs r SET updated_at=clock_timestamp()
FROM candidates c WHERE r.task_id=c.task_id AND r.execution_generation=c.execution_generation
RETURNING r.task_id,r.workspace_id,r.user_id,r.execution_generation`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var refs []TaskEmployeeLearningRef
	for rows.Next() {
		var ref TaskEmployeeLearningRef
		if err = rows.Scan(&ref.TaskID, &ref.WorkspaceID, &ref.UserID, &ref.ExecutionGeneration); err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	return refs, rows.Err()
}

// ResumeTaskEmployeeLearning 由当前用户个人 Key 的检查结果驱动；并发恢复同一引用幂等。
func (r *PostgresRepository) ResumeTaskEmployeeLearning(ctx context.Context, ref TaskEmployeeLearningRef) error {
	_, err := r.pool.Exec(ctx, `UPDATE task_employee_learning_refs
SET state='pending',failure_code='',available_at=clock_timestamp(),updated_at=clock_timestamp()
WHERE task_id=$1 AND execution_generation=$2 AND user_id=$3 AND workspace_id=$4 AND state='credentials_required'`,
		ref.TaskID, ref.ExecutionGeneration, ref.UserID, ref.WorkspaceID)
	return err
}
