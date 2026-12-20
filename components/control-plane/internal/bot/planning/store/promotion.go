package planningstore

import (
	"context"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	"github.com/jackc/pgx/v5"
)

// ApprovedWorkNodesTx 在调用者的本地事务中锁定并验证晋升来源。
// 例如摘要匹配且已审批的修订 1 返回不可变快照；未审批返回 ErrApprovalRequired，事务由调用者结束。
func (r *PostgresRepository) ApprovedWorkNodesTx(ctx context.Context, tx pgx.Tx, workspaceID, taskID string, revision uint64, expectedSHA256 string) ([]flowspec.WorkNode, error) {
	value, err := scanGenerated(tx.QueryRow(ctx, `SELECT snapshot,approved,approved_by,approved_at,created_at FROM workflow_generated_flow_snapshots WHERE workspace_id=$1 AND task_id=$2 AND revision=$3 FOR UPDATE`, workspaceID, taskID, revision))
	if err != nil {
		return nil, err
	}
	return approvedWorkNodes(value, expectedSHA256)
}

// approvedWorkNodes 验证晋升来源的摘要、审批与完整性；返回副本，调用者不能修改持久快照。
func approvedWorkNodes(value GeneratedSnapshot, expectedSHA256 string) ([]flowspec.WorkNode, error) {
	if value.Snapshot.SHA256 != expectedSHA256 {
		return nil, ErrRevisionConflict
	}
	if !value.Approved {
		return nil, ErrApprovalRequired
	}
	if !validGenerated(value.Snapshot) {
		return nil, ErrInvalid
	}
	return cloneStages(value.Snapshot.WorkNodes), nil
}

// ApprovedWorkNodes 验证已审批的指定快照摘要，再返回晋升所需的独立节点副本。
func (r *Registry) ApprovedWorkNodes(ctx context.Context, workspaceID, taskID string, revision uint64, expectedSHA256 string) ([]flowspec.WorkNode, error) {
	value, err := r.GetGenerated(ctx, workspaceID, taskID, revision)
	if err != nil {
		return nil, err
	}
	return approvedWorkNodes(value, expectedSHA256)
}
func (r *PostgresRepository) ApprovedWorkNodes(ctx context.Context, workspaceID, taskID string, revision uint64, expectedSHA256 string) ([]flowspec.WorkNode, error) {
	value, err := r.GetGenerated(ctx, workspaceID, taskID, revision)
	if err != nil {
		return nil, err
	}
	return approvedWorkNodes(value, expectedSHA256)
}
