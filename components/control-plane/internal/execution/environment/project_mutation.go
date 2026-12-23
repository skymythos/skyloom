package executionenvironment

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/jackc/pgx/v5"
)

// ProjectMutationScope 标识中心项目元数据的短事务互斥范围，不授予资源权限。
type ProjectMutationScope struct{ User, Workspace, Project string }

// ProjectMutationLockKey 为控制面准入与来源绑定生成同一数据库锁身份。
func ProjectMutationLockKey(s ProjectMutationScope) string {
	raw, _ := json.Marshal(s)
	sum := sha256.Sum256(raw)
	return "project-mutation:" + hex.EncodeToString(sum[:])
}

func lockProjectBinding(ctx context.Context, tx pgx.Tx, owner, id string, b Binding) error {
	scope := ProjectMutationScope{User: owner, Workspace: b.WorkspaceID, Project: id}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, ProjectMutationLockKey(scope)); err != nil {
		return err
	}
	var installed bool
	if err := tx.QueryRow(ctx, `SELECT to_regclass('workspace_agent_project_purges') IS NOT NULL`).Scan(&installed); err != nil {
		return err
	}
	if !installed {
		return nil
	}
	var blocked bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_agent_project_purges WHERE user_id=$1 AND workspace_id=$2 AND project_id=$3)`, owner, b.WorkspaceID, id).Scan(&blocked)
	if err == nil && blocked {
		return ErrConflict
	}
	return err
}

// LockConversationBinding 将来源绑定写入与永久清理串行化，不需要保留会话正文。
func LockConversationBinding(ctx context.Context, tx pgx.Tx, owner, workspace, conversation string) error {
	key := ProjectMutationLockKey(ProjectMutationScope{User: owner, Workspace: workspace, Project: conversation})
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, "conversation-binding:"+key)
	return err
}
func checkConversationPurgeBinding(ctx context.Context, tx pgx.Tx, owner, id string, b Binding) error {
	if err := LockConversationBinding(ctx, tx, owner, b.WorkspaceID, id); err != nil {
		return err
	}
	var installed bool
	if err := tx.QueryRow(ctx, `SELECT to_regclass('workspace_agent_project_purges') IS NOT NULL`).Scan(&installed); err != nil {
		return err
	}
	if !installed {
		return nil
	}
	var blocked bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_agent_project_purges WHERE user_id=$1 AND workspace_id=$2 AND $3=ANY(conversation_ids))`, owner, b.WorkspaceID, id).Scan(&blocked)
	if err == nil && blocked {
		return ErrConflict
	}
	return err
}
