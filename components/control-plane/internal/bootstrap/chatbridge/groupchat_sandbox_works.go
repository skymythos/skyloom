package chatbridge

import (
	"context"

	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	grouphttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/groupchat"
	"github.com/jackc/pgx/v5/pgxpool"
)

type GroupSandboxWorks struct{ Pool *pgxpool.Pool }

// SandboxWorks 投影来源群中已受理的执行关联；不是另一份任务状态权威。
// 当前成员只能看自己历史水位之后的群工作；私人会话定位仅向该工作本人返回。
func (s GroupSandboxWorks) SandboxWorks(ctx context.Context, p iam.Principal, g groups.Group) ([]grouphttp.SandboxWork, error) {
	if s.Pool == nil || g.Membership.UserID != p.SubjectID || !g.Membership.Read {
		return nil, groups.ErrForbidden
	}
	rows, err := s.Pool.Query(ctx, `SELECT id,owner_id,conversation_id,turn_id,state,workspace_id FROM fusion_group_executions WHERE group_id=$1 AND cutoff_seq>=$2 AND turn_id<>'' ORDER BY updated_at DESC,id LIMIT 100`, g.ID, g.Membership.HistoryFrom)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []grouphttp.SandboxWork{}
	for rows.Next() {
		var work grouphttp.SandboxWork
		if err := rows.Scan(&work.ID, &work.OwnerID, &work.ConversationID, &work.TurnID, &work.State, &work.WorkspaceID); err != nil {
			return nil, err
		}
		if work.OwnerID != p.SubjectID {
			work.ConversationID, work.TurnID, work.WorkspaceID = "", "", ""
		}
		out = append(out, work)
	}
	return out, rows.Err()
}
