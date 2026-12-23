package agentconversation

import (
	"context"
	"encoding/json"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// 页面使用展示 Turn；角色审批只能从该 Turn 的持久来源恢复成员与原执行 ID。
// 不接受调用方选择另一个成员，普通主会话保留原路由。
func (s *Store) memberPermissionRequest(ctx context.Context, in native.PermissionResponse) (native.PermissionResponse, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return in, err
	}
	defer tx.Rollback()
	turn, err := s.turn(ctx, tx, in.WorkspaceID, in.ConversationID, in.TurnID)
	if err != nil {
		return in, err
	}
	if turn.Status != "running" {
		return in, ErrConflict
	}
	var raw []byte
	if err = tx.QueryRowContext(ctx, `SELECT document FROM messages WHERE id=? AND conversation=?`, turn.MessageID, in.ConversationID).Scan(&raw); err != nil {
		return in, err
	}
	var source api.Message
	if json.Unmarshal(raw, &source) != nil {
		return in, ErrInvalid
	}
	if source.Action != "role_agent_dispatch" {
		if in.MemberID != "" {
			return in, ErrForbidden
		}
		return in, nil
	}
	if source.Recipient == nil || !validID(source.Recipient.SessionID) || (in.MemberID != "" && in.MemberID != source.Recipient.SessionID) {
		return in, ErrForbidden
	}
	if err = tx.QueryRowContext(ctx, `SELECT document FROM collaboration WHERE id=? AND conversation=? AND kind='member'`, source.Recipient.SessionID, in.ConversationID).Scan(&raw); err != nil {
		return in, err
	}
	var member struct {
		UserID, WorkspaceID, ConversationID, ExecutionID, Status string
		TurnID                                                   string `json:"_invocationTurnId"`
	}
	if json.Unmarshal(raw, &member) != nil || member.UserID != s.owner || member.WorkspaceID != in.WorkspaceID || member.ConversationID != in.ConversationID || member.TurnID != in.TurnID || !validID(member.ExecutionID) || (member.Status != "working" && member.Status != "input_required") {
		return in, ErrForbidden
	}
	in.MemberID, in.TurnID = source.Recipient.SessionID, member.ExecutionID
	return in, nil
}
