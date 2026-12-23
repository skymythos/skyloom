package groupchat

import (
	"context"
	"errors"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/jackc/pgx/v5"
)

// ExecutionMessage 仅允许发言者调用自己当前有效的定向消息；编辑/删除后的旧快照不能重新触发执行。
// RoleUse 与 Runner 屏障仍由调用方独立完成；本方法不创建任何 Turn。
func (s *Service) ExecutionMessage(ctx context.Context, p iam.Principal, groupID, topicID, messageID, employeeID string, cutoff int64) (gc.Event, error) {
	if messageID == "" || employeeID == "" || cutoff < 1 {
		return gc.Event{}, ErrInvalid
	}
	tx, e := s.db.Begin(ctx)
	if e != nil {
		return gc.Event{}, e
	}
	defer rollback(ctx, tx)
	g, e := s.authorized(ctx, tx, p, groupID, true)
	if e != nil {
		return gc.Event{}, e
	}
	g, e = s.selectTopic(ctx, tx, g, topicID)
	if e != nil {
		return gc.Event{}, e
	}
	if topicID != g.TopicID || cutoff > g.CommittedSeq {
		return gc.Event{}, ErrWaitingContext
	}
	var key, digest string
	e = tx.QueryRow(ctx, `SELECT body_key,digest FROM fusion_group_events WHERE group_id=$1 AND message_id=$2 AND topic_id=$3 ORDER BY revision DESC LIMIT 1`, g.ID, messageID, g.TopicID).Scan(&key, &digest)
	if errors.Is(e, pgx.ErrNoRows) {
		return gc.Event{}, ErrNotFound
	}
	if e != nil {
		return gc.Event{}, e
	}
	event, e := s.readEvent(ctx, key, digest)
	if e != nil {
		return event, e
	}
	targeted := event.TargetActorID == employeeID
	if (!targeted || event.ExternalAuthor != nil) && event.Source == "im" {
		// 多个 Bot 收到同一条群消息只提交一份原文；每个明确 @ 的执行目标
		// 由其独立验签后的 invocation 证明，不改写首个 Bot 的持久消息。
		e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM fusion_group_invocations WHERE group_id=$1 AND topic_id=$2 AND message_id=$3 AND owner_id=$4 AND employee_id=$5 AND seq=$6)`, g.ID, g.TopicID, event.MessageID, p.SubjectID, employeeID, event.Seq).Scan(&targeted)
		if e != nil {
			return gc.Event{}, e
		}
	}
	if (event.SenderID != p.SubjectID && event.ExternalAuthor == nil) || event.ActorID != "" || event.Deleted || !targeted || event.Seq < g.Membership.HistoryFrom {
		return gc.Event{}, ErrForbidden
	}
	if event.Seq > cutoff {
		return gc.Event{}, ErrWaitingContext
	}
	return event, tx.Commit(ctx)
}

// SendAgent 将本次定向工作的最终公开答复或已验证的执行状态提示加入原群；仍使用真人当前群写权限，且不自动公开私人工具过程。
// 调用方必须确认 EmployeeID 属于当前 Principal 及原受权 Work，此端口不对浏览器开放。
func (s *Service) SendAgent(ctx context.Context, p iam.Principal, r SendAgentRequest) (SendResult, error) {
	if r.EmployeeID == "" || r.ActorID != "" {
		return SendResult{}, ErrInvalid
	}
	var valid bool
	r.Content, valid = sanitizeGroupContent(r.Content)
	if !valid {
		return SendResult{}, ErrInvalid
	}
	canonical, replay, err := s.canonicalAgentRequest(ctx, p, r)
	if err != nil {
		return SendResult{}, err
	}
	if replay != nil {
		return *replay, nil
	}
	return s.appendAs(ctx, p, canonical.SendRequest, "agent", canonical.IdempotencyKey, "", 0, false, canonical.EmployeeID)
}

// ReviseAgent 更新同一工作卡，只有原真人及原员工可写，复用外部消息检查点。
func (s *Service) ReviseAgent(ctx context.Context, p iam.Principal, r SendAgentRequest, messageID string, revision int64) (SendResult, error) {
	if r.EmployeeID == "" || r.ActorID != "" || messageID == "" || revision < 1 {
		return SendResult{}, ErrInvalid
	}
	return s.appendAs(ctx, p, r.SendRequest, "agent", r.IdempotencyKey, messageID, revision, false, r.EmployeeID)
}
