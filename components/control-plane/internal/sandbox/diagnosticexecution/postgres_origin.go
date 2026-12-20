package diagnosticexecution

import "context"

// ForOrigin 使用拥有者及来源索引，仅返回已持久准备好的终态。
func (r *PostgresRepository) ForOrigin(ctx context.Context, query OriginQuery) ([]Receipt, error) {
	rows, err := r.pool.Query(ctx, "SELECT "+columns+` FROM sandbox_diagnostic_receipts
 WHERE user_id=$1 AND workspace_id=$2 AND phase='terminal' AND ready
 AND ($3='' OR conversation_id=$3) AND ($4='' OR turn_id=$4)
 AND ($5='' OR delegation_id=$5) AND ($6='' OR execution_id=$6)
 AND ($7='' OR scope->'origin'->>'projectId'=$7) AND id>$8
 ORDER BY id LIMIT $9`, query.UserID, query.WorkspaceID, query.ConversationID, query.TurnID, query.DelegationID, query.ExecutionID, query.ProjectID, query.Cursor, query.Limit)
	if err != nil {
		return nil, err
	}
	return collectReceipts(rows)
}
