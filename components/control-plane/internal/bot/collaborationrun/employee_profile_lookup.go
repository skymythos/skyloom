package collaborationrun

import (
	"context"
)

// EmployeeForProfile 只从服务器冻结的不可变Profile摘要恢复员工归属，不按同名角色猜员工。
// 返回后仍须用EmployeeID exact查询配置并执行当前员工授权。
func (r *PostgresRepository) EmployeeForProfile(ctx context.Context, q ProfileQuery) (string, error) {
	if q.OwnerUserID == "" || q.WorkspaceID == "" || q.AgentID == "" || q.FrozenDigest == "" {
		return "", ErrInvalid
	}
	rows, err := r.pool.Query(ctx, `SELECT DISTINCT employee_id FROM role_use_profiles WHERE owner_user_id=$1 AND workspace_id=$2 AND agent_id=$3 AND profile_digest=$4 AND (project_id='' OR project_id=$5)`, q.OwnerUserID, q.WorkspaceID, q.AgentID, q.FrozenDigest, q.ProjectID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var result string
	count := 0
	for rows.Next() {
		if err = rows.Scan(&result); err != nil {
			return "", err
		}
		count++
	}
	if err = rows.Err(); err != nil {
		return "", err
	}
	if count == 0 {
		return "", ErrNotFound
	}
	if count != 1 {
		return "", ErrConflict
	}
	return result, nil
}

// EmployeeDelegations 枚举当前owner的持久成员执行引用，不返回执行正文。
func (r *PostgresRepository) EmployeeDelegations(ctx context.Context, owner, ws, project, cursor string, size int) ([]string, error) {
	if owner == "" || size < 1 || size > 100 {
		return nil, ErrInvalid
	}
	rows, err := r.pool.Query(ctx, `SELECT d.id FROM collaboration_delegations d JOIN collaboration_roots r ON r.id=d.root_id JOIN collaboration_participants p ON p.root_id=r.id AND p.session_id=d.target_session_id WHERE r.owner_user_id=$1 AND ($2='' OR r.workspace_id=$2) AND ($3='' OR r.project_id=$3) AND p.employee_id<>'' AND d.state IN ('succeeded','failed','cancelled','expired') AND d.id>$4 ORDER BY d.id LIMIT $5`, owner, ws, project, cursor, size)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
