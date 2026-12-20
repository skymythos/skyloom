package application

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/pollbackoff"
)

// 共享结果只读取这次定向 Turn 的最终回复，不广播私人工具/文件/其它会话历史。
// 原生受理成功但 PG 回执丢失时，按原 native_key 查回实际 Turn，不再次执行。
func runGroupChatReplies(ctx context.Context, receipts postgresGroupExecutions, executor groupChatExecution, groupsService *groups.Service, principals collaborationPrincipals) {
	backoff := pollbackoff.NewIdle(time.Second)
	for {
		worked, err := reconcileGroupRepliesPass(ctx, receipts, executor, groupsService, principals)
		if err != nil && ctx.Err() == nil {
			slog.Warn("group reply pending", "reason", "reconciliation_failed")
		}
		if worked {
			backoff.Reset()
		}
		if _, stopped := backoff.Wait(ctx, nil); stopped {
			return
		}
	}
}

func reconcileGroupReplies(ctx context.Context, store postgresGroupExecutions, x groupChatExecution, groupService *groups.Service, principals collaborationPrincipals) error {
	_, err := reconcileGroupRepliesPass(ctx, store, x, groupService, principals)
	return err
}

func reconcileGroupRepliesPass(ctx context.Context, store postgresGroupExecutions, x groupChatExecution, groupService *groups.Service, principals collaborationPrincipals) (bool, error) {
	intents, err := loadPendingGroupIntents(ctx, store)
	if err != nil || len(intents) == 0 {
		return false, err
	}
	var joined error
	for _, v := range intents {
		joined = errors.Join(joined, reconcileOneGroupReply(ctx, store, x, groupService, principals, v))
	}
	return true, joined
}

func loadPendingGroupIntents(ctx context.Context, store postgresGroupExecutions) ([]groupExecutionIntent, error) {
	rows, err := store.pool.Query(ctx, `SELECT id,owner_id,workspace_id,group_id,topic_id,message_id,employee_id,conversation_id,snapshot_id,cutoff_seq,native_key,machine_id,turn_id FROM fusion_group_executions WHERE state IN ('pending','accepted') ORDER BY updated_at,id LIMIT 50`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var intents []groupExecutionIntent
	for rows.Next() {
		var v groupExecutionIntent
		if scanErr := rows.Scan(&v.ID, &v.OwnerID, &v.WorkspaceID, &v.GroupID, &v.TopicID, &v.MessageID, &v.EmployeeID, &v.ConversationID, &v.SnapshotID, &v.CutoffSeq, &v.NativeKey, &v.MachineID, &v.TurnID); scanErr != nil {
			return nil, scanErr
		}
		intents = append(intents, v)
	}
	return intents, rows.Err()
}

func reconcileOneGroupReply(ctx context.Context, store postgresGroupExecutions, x groupChatExecution, groupService *groups.Service, principals collaborationPrincipals, v groupExecutionIntent) error {
	// 扫描即轮转，撤权/离线/未完成的旧记录不能永久占住最早一批。
	// 只移动扫描时间，不伪造受理或公开完成状态。
	if _, err := store.pool.Exec(ctx, `UPDATE fusion_group_executions SET updated_at=clock_timestamp() WHERE id=$1 AND state IN ('pending','accepted')`, v.ID); err != nil {
		return err
	}
	local, p, current, ok := authorizeGroupReplyContext(ctx, x, groupService, principals, v)
	if !ok {
		return nil
	}
	turnID, err := ensureGroupReplyTurnID(local, store, x, p, v)
	if err != nil || turnID == "" {
		return err
	}
	v.TurnID = turnID
	detail, turn, err := loadGroupReplyTurn(local, x, p, v)
	if err != nil || turn == nil {
		return err
	}
	if turn.Status == chat.TurnQueued || turn.Status == chat.TurnRunning {
		return projectRunningGroupProgress(local, store, x, p, v, detail, turn)
	}
	return publishCompletedGroupReply(local, store, x, groupService, p, v, detail, turn, current)
}

func authorizeGroupReplyContext(ctx context.Context, x groupChatExecution, groupService *groups.Service, principals collaborationPrincipals, v groupExecutionIntent) (context.Context, iam.Principal, employee.View, bool) {
	p, err := principals.ResolveActivePrincipal(ctx, v.OwnerID)
	if err != nil || p.IsService() || !p.CanAccessWorkspace(v.WorkspaceID) {
		return nil, iam.Principal{}, employee.View{}, false
	}
	local := executionenvironment.WithMachine(ctx, v.MachineID)
	if _, err = groupService.Get(local, p, v.GroupID); err != nil {
		return nil, iam.Principal{}, employee.View{}, false
	}
	current, err := x.employees.Get(local, p, v.EmployeeID, employee.ExecutionScope{WorkspaceID: v.WorkspaceID, AudienceKind: "group", AudienceID: v.GroupID})
	if err != nil || current.Lifecycle != employee.Active {
		return nil, iam.Principal{}, employee.View{}, false
	}
	return local, p, current, true
}

func ensureGroupReplyTurnID(local context.Context, store postgresGroupExecutions, x groupChatExecution, p iam.Principal, v groupExecutionIntent) (string, error) {
	if v.TurnID != "" {
		return v.TurnID, nil
	}
	accepted, findErr := x.runner.FindAcceptance(local, v.WorkspaceID, p.SubjectID, v.NativeKey, chat.ConversationTypeAgentSession)
	if errors.Is(findErr, chat.ErrNotFound) {
		return "", nil
	}
	if findErr != nil {
		return "", findErr
	}
	if accepted.Conversation.ID != v.ConversationID || !frozenGroupReplyMatches(accepted.Turn.Instructions, v.SnapshotID, v.EmployeeID) {
		return "", groups.ErrConflict
	}
	if err := store.Accepted(local, v.ID, v.OwnerID, accepted.Turn.ID); err != nil {
		return "", err
	}
	return accepted.Turn.ID, nil
}

func loadGroupReplyTurn(local context.Context, x groupChatExecution, p iam.Principal, v groupExecutionIntent) (chat.ConversationDetail, *chat.Turn, error) {
	detail, err := x.chat.GetConversation(local, p, v.WorkspaceID, v.ConversationID)
	if err != nil {
		return chat.ConversationDetail{}, nil, err
	}
	var turn *chat.Turn
	for i := range detail.Turns {
		if detail.Turns[i].ID == v.TurnID {
			turn = &detail.Turns[i]
			break
		}
	}
	if turn == nil {
		return detail, nil, nil
	}
	if !frozenGroupReplyMatches(turn.Instructions, v.SnapshotID, v.EmployeeID) {
		return chat.ConversationDetail{}, nil, groups.ErrConflict
	}
	return detail, turn, nil
}

func projectRunningGroupProgress(local context.Context, store postgresGroupExecutions, x groupChatExecution, p iam.Principal, v groupExecutionIntent, detail chat.ConversationDetail, turn *chat.Turn) error {
	authorID := groupReplyAuthor(turn.Instructions)
	if !isActiveRootAuthor(local, x, p, v, authorID) {
		return nil
	}
	return store.projectProgress(local, v, detail)
}

func isActiveRootAuthor(local context.Context, x groupChatExecution, p iam.Principal, v groupExecutionIntent, authorID string) bool {
	if authorID == "" {
		return false
	}
	author, err := x.employees.Get(local, p, authorID, employee.ExecutionScope{WorkspaceID: v.WorkspaceID, AudienceKind: "group", AudienceID: v.GroupID})
	return err == nil && author.Kind == employee.Root && author.Lifecycle == employee.Active
}

func publishCompletedGroupReply(local context.Context, store postgresGroupExecutions, x groupChatExecution, groupService *groups.Service, p iam.Principal, v groupExecutionIntent, detail chat.ConversationDetail, turn *chat.Turn, current employee.View) error {
	// 完成作者可能是 Root；发送安装仍按受理时的目标员工选择，避免同消息双 Bot 误投。
	deliveryChannel, err := groupService.ReplyChannel(local, p, v.GroupID, v.MessageID, v.EmployeeID)
	if err != nil {
		return err
	}
	memberComplete, delivered, err := deliverMemberGroupContribution(local, x, groupService, p, v, turn, current, deliveryChannel)
	if err != nil || !delivered {
		return err
	}
	text := groupTurnReply(detail, v.TurnID, turn.Status)
	content := groupTurnContent(detail, v.TurnID, turn.Status)
	if (text == "" && len(content) == 0) || len(text) > 64<<10 {
		return nil
	}
	return sendRootGroupReply(local, store, x, groupService, p, v, turn, deliveryChannel, text, content, memberComplete)
}

func sendRootGroupReply(local context.Context, store postgresGroupExecutions, x groupChatExecution, groupService *groups.Service, p iam.Principal, v groupExecutionIntent, turn *chat.Turn, deliveryChannel *groups.Channel, text string, content []contentv1.Part, memberComplete bool) error {
	authorID := groupReplyAuthor(turn.Instructions)
	if authorID == "" {
		return groups.ErrConflict
	}
	if !isActiveRootAuthor(local, x, p, v, authorID) {
		return nil
	}
	request := groups.SendRequest{GroupChatID: v.GroupID, TopicID: v.TopicID, Text: text, Content: content, ReplyTo: v.MessageID, DeliveryChannel: deliveryChannel, IdempotencyKey: "execution-result:" + v.ID}
	var err error
	request.ProgressExecutionID, err = store.slackProgressExecution(local, v, deliveryChannel)
	if err != nil {
		return err
	}
	sent, err := groupService.SendAgent(local, p, groups.SendAgentRequest{SendRequest: request, EmployeeID: authorID})
	if err != nil {
		return err
	}
	_, err = store.pool.Exec(local, `UPDATE fusion_group_executions SET state=CASE WHEN $5 THEN 'replied' ELSE 'accepted' END,reply_message_id=$3,updated_at=now() WHERE id=$1 AND owner_id=$2 AND turn_id=$4`, v.ID, v.OwnerID, sent.Event.MessageID, v.TurnID, memberComplete)
	return err
}

func deliverMemberGroupContribution(local context.Context, x groupChatExecution, groupService *groups.Service, p iam.Principal, v groupExecutionIntent, turn *chat.Turn, current employee.View, deliveryChannel *groups.Channel) (bool, bool, error) {
	if current.Kind != employee.Professional || turn.Status != chat.TurnSucceeded {
		return true, true, nil
	}
	contribution, ready, err := x.members.selected(local, p, v, *turn, current)
	if err != nil || !ready {
		return false, err == nil, err
	}
	if !isAuthorizedProfessionalMember(local, x, p, v, current, contribution.EmployeeID) {
		return false, false, nil
	}
	if _, err = groupService.SendAgent(local, p, groups.SendAgentRequest{SendRequest: groups.SendRequest{GroupChatID: v.GroupID, TopicID: v.TopicID, Text: contribution.Text, Content: contribution.Content, ReplyTo: v.MessageID, DeliveryChannel: deliveryChannel, IdempotencyKey: "member-result:" + roleAutoDigest([]string{v.ID, contribution.EmployeeID, contribution.SessionID, contribution.CompletionID})}, EmployeeID: contribution.EmployeeID}); err != nil {
		return false, false, err
	}
	return true, true, nil
}

func isAuthorizedProfessionalMember(local context.Context, x groupChatExecution, p iam.Principal, v groupExecutionIntent, current employee.View, employeeID string) bool {
	// 当前 RoleUse 可能在读取原执行完成回执期间撤销，发布前再次核对。
	authorized, err := x.employees.Get(local, p, employeeID, employee.ExecutionScope{WorkspaceID: v.WorkspaceID, AudienceKind: "group", AudienceID: v.GroupID})
	return err == nil && authorized.Kind == employee.Professional && authorized.Lifecycle == employee.Active && authorized.Revision == current.Revision
}

func groupReplyAuthor(snapshot *chat.InstructionSnapshot) string {
	if snapshot == nil {
		return ""
	}
	id := ""
	for _, source := range snapshot.Sources {
		if source.Kind == "employee_identity" && source.Enabled {
			if id != "" && id != source.ID {
				return ""
			}
			id = source.ID
		}
	}
	return id
}

func frozenGroupReplyMatches(snapshot *chat.InstructionSnapshot, snapshotID, employeeID string) bool {
	if snapshot == nil {
		return false
	}
	group, assignment := false, false
	for _, source := range snapshot.Sources {
		if source.Kind == "group_context" && source.ID == snapshotID && source.Enabled {
			group = true
		}
		if source.Kind == "employee_assignment" && source.ID == employeeID && source.Enabled {
			assignment = true
		}
	}
	return group && assignment
}
func groupTurnReply(detail chat.ConversationDetail, turnID string, status chat.TurnStatus) string {
	if status == chat.TurnFailed {
		return "本次协作未完成，请在工作记录中查看失败原因。"
	}
	if status == chat.TurnCanceled {
		return "本次协作已停止。"
	}
	if status != chat.TurnSucceeded {
		return ""
	}
	for _, message := range slices.Backward(detail.Messages) {
		if message.TurnID == turnID && message.Role == "assistant" && message.Action != "role_agent_result" {
			if message.Content != nil {
				return strings.TrimSpace(chatcontent.Text(message.Content))
			}
			return strings.TrimSpace(message.Text)
		}
	}
	return ""
}

func groupTurnContent(detail chat.ConversationDetail, turnID string, status chat.TurnStatus) []contentv1.Part {
	if status != chat.TurnSucceeded {
		return chatcontent.FromResult(groupTurnReply(detail, turnID, status), nil)
	}
	for _, message := range slices.Backward(detail.Messages) {
		if message.TurnID == turnID && message.Role == "assistant" && message.Action != "role_agent_result" {
			if message.Content != nil {
				return chatcontent.Clone(message.Content)
			}
			return chatcontent.FromResult(strings.TrimSpace(message.Text), nil)
		}
	}
	return nil
}
