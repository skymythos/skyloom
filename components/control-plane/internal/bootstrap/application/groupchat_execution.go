package application

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupmaterials"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	groupRuntime "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/group"
	grouphttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/groupchat"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type groupExecutionChats interface {
	PrepareConversation(context.Context, iam.Principal, chat.PrepareConversationRequest) (chat.ConversationDetail, error)
	GetConversation(context.Context, iam.Principal, string, string) (chat.ConversationDetail, error)
	SubmitTurn(context.Context, iam.Principal, chat.SubmitTurnRequest) (chat.Acceptance, error)
}
type groupExecutionRunner interface {
	ApplyGroupContext(context.Context, string, string, string, gc.Binding, gc.Snapshot) (gc.Ack, error)
	FindAcceptance(context.Context, string, string, string, chat.ConversationType) (chat.Acceptance, error)
}
type groupExecutionGroups interface {
	Get(context.Context, iam.Principal, string) (groups.Group, error)
	ExecutionMessage(context.Context, iam.Principal, string, string, string, string, int64) (gc.Event, error)
	RegisterConsumer(context.Context, iam.Principal, string, gc.Binding, ...string) error
	Prepare(context.Context, iam.Principal, groups.PrepareRequest) (gc.Snapshot, error)
	Ack(context.Context, iam.Principal, gc.Ack) error
	Admit(context.Context, iam.Principal, string, gc.Ack) (gc.Snapshot, error)
}
type groupExecutionEmployees interface {
	Get(context.Context, iam.Principal, string, employee.ExecutionScope) (employee.View, error)
	PrepareExecution(context.Context, iam.Principal, string, employee.ExecutionScope) (employee.View, error)
}
type groupExecutionIntent struct {
	ID, OwnerID, WorkspaceID, GroupID, TopicID, MessageID, EmployeeID, ConversationID, SnapshotID, Fingerprint, NativeKey, MachineID, TurnID string
	CutoffSeq                                                                                                                                int64
}
type groupExecutionReceipts interface {
	GetIntent(context.Context, string) (groupExecutionIntent, error)
	SaveIntent(context.Context, groupExecutionIntent) error
	RegisterConversation(context.Context, groupExecutionIntent) error
	Accepted(context.Context, string, string, string) error
}
type groupChatExecution struct {
	sandboxes *groupRuntime.Service
	reports   func() *workReports
	materials *groupmaterials.Service
	members   *groupMemberReplies
	groups    groupExecutionGroups
	employees groupExecutionEmployees
	chat      groupExecutionChats
	runner    groupExecutionRunner
	targets   collaboration.ExecutionTargetResolver
	receipts  groupExecutionReceipts
}

type groupExecutionAuthorityKey struct{}
type groupExecutionAuthority func(context.Context, string) error

func recheckGroupExecutionAuthority(ctx context.Context, workspace string) error {
	if authority, ok := ctx.Value(groupExecutionAuthorityKey{}).(groupExecutionAuthority); ok {
		return authority(ctx, workspace)
	}
	return nil
}

type groupExecutionResult struct {
	State          string `json:"state"`
	ExecutionID    string `json:"executionId"`
	ConversationID string `json:"conversationId"`
	TurnID         string `json:"turnId"`
	SnapshotID     string `json:"snapshotId"`
	CutoffSeq      int64  `json:"cutoffSeq"`
}

// Execute 不创建第二套队列：消息→平台固定快照→本人Runner持久化→ACK→原SubmitTurn。
// 所有可产生执行的重试仍经过当前群权限、员工绑定和原目标 generation 检查。
func (x groupChatExecution) Execute(ctx context.Context, p iam.Principal, key string, q grouphttp.ExecuteRequest) (result any, resultErr error) {
	defer func() { resultErr = groupExecutionError(resultErr) }()
	if x.groups == nil || x.employees == nil || x.chat == nil || x.runner == nil || x.targets == nil || x.receipts == nil {
		return nil, groups.ErrWaitingContext
	}
	if key == "" || len(key) > 200 || p.SubjectID == "" || p.IsService() || p.Status != iam.UserActive || q.SnapshotID == "" || q.EmployeeID == "" {
		return nil, groups.ErrInvalid
	}
	if err := validateGroupExecutionOptions(q); err != nil {
		return nil, err
	}
	// IM worker 从当前 IAM 恢复真人身份，后续模型、工具和指令解析也须沿用该身份。
	ctx = iam.WithPrincipal(ctx, p)
	ctx = context.WithValue(ctx, groupSandboxRouteKey{}, q.GroupChatID)
	g, err := x.groups.Get(ctx, p, q.GroupChatID)
	if err != nil {
		return nil, err
	}
	if q.WorkspaceID == "" {
		q.WorkspaceID = g.Membership.WorkspaceID
	}
	if !p.CanAccessWorkspace(q.WorkspaceID) {
		return nil, groups.ErrForbidden
	}
	message, err := x.groups.ExecutionMessage(ctx, p, q.GroupChatID, q.TopicID, q.MessageID, q.EmployeeID, q.CutoffSeq)
	if err != nil {
		return nil, err
	}
	executionScope := employee.ExecutionScope{WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, AudienceKind: "group", AudienceID: q.GroupChatID}
	selected, err := x.groupEmployeeAdmission(ctx, p, q.EmployeeID, executionScope)
	if err != nil {
		return nil, err
	}
	if selected.Lifecycle != employee.Active || (!x.hasIntakeContext(ctx) && selected.Readiness.State != employee.Ready) {
		return nil, employee.ErrNotReady
	}
	intentID := "group-execution-" + roleAutoDigest([]string{p.SubjectID, q.WorkspaceID, key})[:40]
	if q.ConversationID == "" {
		// 旧版本或中断请求已有回执时沿用原容器，升级不能改变同一消息的执行身份。
		prior, receiptErr := x.receipts.GetIntent(ctx, intentID)
		if receiptErr == nil {
			if prior.OwnerID != p.SubjectID || prior.WorkspaceID != q.WorkspaceID || prior.GroupID != q.GroupChatID || prior.TopicID != q.TopicID || prior.MessageID != q.MessageID || prior.EmployeeID != q.EmployeeID || prior.SnapshotID != q.SnapshotID || prior.CutoffSeq != q.CutoffSeq {
				return nil, groups.ErrConflict
			}
			q.ConversationID = prior.ConversationID
		} else if !errors.Is(receiptErr, pgx.ErrNoRows) {
			return nil, receiptErr
		}
	}
	if q.ConversationID == "" {
		prepared, err := x.chat.PrepareConversation(ctx, p, chat.PrepareConversationRequest{WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, RuntimeID: q.RuntimeID, IdempotencyKey: groupExecutionConversationKey(p.SubjectID, q)})
		if err != nil {
			return nil, err
		}
		// Prepare 的幂等回执可能是已使用会话，不能把“未提供 ID”当作空历史证明。
		if prepared.Conversation.ID == "" || !groupExecutionConversationMatches(prepared, q.GroupChatID, q.TopicID, q.EmployeeID, true) {
			return nil, groups.ErrForbidden
		}
		q.ConversationID = prepared.Conversation.ID
	} else {
		detail, err := x.chat.GetConversation(ctx, p, q.WorkspaceID, q.ConversationID)
		if err != nil {
			return nil, err
		}
		if !groupExecutionConversationMatches(detail, q.GroupChatID, q.TopicID, q.EmployeeID, true) {
			return nil, groups.ErrForbidden
		}
	}
	// 准备后立即登记分类，Runner 离线/屏障失败也不能把空执行容器当作个人聊天。
	if err = x.receipts.RegisterConversation(ctx, groupExecutionIntent{OwnerID: p.SubjectID, WorkspaceID: q.WorkspaceID, GroupID: q.GroupChatID, TopicID: q.TopicID, EmployeeID: q.EmployeeID, ConversationID: q.ConversationID}); err != nil {
		return nil, err
	}
	if err = x.prepareIntake(ctx, p, key, intentID, q, message); err != nil {
		return nil, err
	}
	if x.hasIntakeContext(ctx) {
		selected, err = x.employees.PrepareExecution(ctx, p, q.EmployeeID, executionScope)
		if err != nil {
			return nil, err
		}
		if selected.Readiness.State != employee.Ready {
			return nil, groups.ErrWaitingContext
		}
	}
	target, releaseTarget, err := x.executionTarget(ctx, p, q)
	if err != nil || !target.Valid() || target.OwnerID != p.SubjectID {
		return nil, groups.ErrWaitingContext
	}
	defer releaseTarget()
	ctx = collaboration.WithPinnedExecutionTarget(ctx, target)
	binding := gc.Binding{OwnerID: p.SubjectID, ConsumerID: q.ConversationID, RuntimeGeneration: strconv.FormatUint(target.Generation, 10)}
	if err = x.groups.RegisterConsumer(ctx, p, q.GroupChatID, binding, q.TopicID); err != nil {
		return nil, err
	}
	snapshot, err := x.groups.Prepare(ctx, p, groups.PrepareRequest{ReadRequest: groups.ReadRequest{GroupChatID: q.GroupChatID, TopicID: q.TopicID, CutoffSeq: &q.CutoffSeq}, Binding: binding})
	if err != nil {
		return nil, err
	}
	if snapshot.SnapshotID != q.SnapshotID || snapshot.CutoffSeq != q.CutoffSeq {
		return nil, groups.ErrWaitingContext
	}
	ack, err := x.runner.ApplyGroupContext(ctx, p.SubjectID, q.WorkspaceID, q.ConversationID, binding, snapshot)
	if err != nil {
		return nil, groups.ErrWaitingContext
	}
	if ack != gc.Acknowledge(snapshot, binding) {
		return nil, groups.ErrWaitingContext
	}
	if err = x.groups.Ack(ctx, p, ack); err != nil {
		return nil, err
	}
	frozen, err := x.groups.Admit(ctx, p, intentID, ack)
	if err != nil {
		return nil, err
	}
	// 重新核对消息修订/RoleUse，长时间补齐期间撤权不能继承先前授权。
	current, err := x.groups.ExecutionMessage(ctx, p, q.GroupChatID, q.TopicID, q.MessageID, q.EmployeeID, q.CutoffSeq)
	if err != nil {
		return nil, err
	}
	if current.Digest != message.Digest {
		return nil, groups.ErrWaitingContext
	}
	currentEmployee, err := x.employees.Get(ctx, p, q.EmployeeID, executionScope)
	if err != nil {
		return nil, err
	}
	if currentEmployee.Lifecycle != employee.Active || currentEmployee.Readiness.State != employee.Ready {
		return nil, employee.ErrNotReady
	}
	if currentEmployee.Revision != selected.Revision {
		return nil, groups.ErrConflict
	}
	ctx, err = chat.WithSharedGroupContext(ctx, chat.SharedGroupContext{OwnerID: p.SubjectID, WorkspaceID: q.WorkspaceID, ConversationID: q.ConversationID, Binding: binding, Snapshot: frozen})
	if err != nil {
		return nil, err
	}
	taskText, err := x.groupExecutionText(ctx, p, q, message.Text)
	if err != nil {
		return nil, err
	}
	materials, err := x.materialInput(ctx, p, intentID, q.WorkspaceID, q.ConversationID, frozen)
	if err != nil {
		return nil, err
	}
	taskText += groupmaterials.Prompt(materials)
	// 请求回执只保存身份、参数摘要和版本引用，不在PG复制聊天正文。
	q.Message = gc.Event{}
	body, _ := json.Marshal(q)
	if materials.ID != "" {
		body, _ = json.Marshal(struct {
			Request        grouphttp.ExecuteRequest
			MaterialDigest string
		}{q, materials.Digest})
	}
	intent := groupExecutionIntent{ID: intentID, OwnerID: p.SubjectID, WorkspaceID: q.WorkspaceID, GroupID: q.GroupChatID, TopicID: q.TopicID, MessageID: q.MessageID, EmployeeID: q.EmployeeID, ConversationID: q.ConversationID, SnapshotID: frozen.SnapshotID, CutoffSeq: frozen.CutoffSeq, Fingerprint: gc.Digest(body), NativeKey: intentID, MachineID: target.MachineID}
	if err = x.receipts.SaveIntent(ctx, intent); err != nil {
		return nil, err
	}
	if err = recheckGroupExecutionAuthority(ctx, q.WorkspaceID); err != nil {
		return nil, err
	}
	if err = x.applyGroupActionMode(ctx, p, q); err != nil {
		return nil, err
	}
	if err = recheckGroupExecutionAuthority(ctx, q.WorkspaceID); err != nil {
		return nil, err
	}
	accepted, err := x.chat.SubmitTurn(ctx, p, chat.SubmitTurnRequest{WorkspaceID: q.WorkspaceID, ConversationID: q.ConversationID, ProjectID: q.ProjectID, Text: taskText, SkillReferences: q.SkillReferences, IdempotencyKey: intent.NativeKey, EmployeeID: q.EmployeeID, RuntimeID: q.RuntimeID, ModelRef: q.ModelRef, ActionMode: q.ActionMode, WorkMode: q.WorkMode, ConversationType: chat.ConversationTypeAgentSession, AgentBotID: chat.FusionBotAgentID})
	if err != nil {
		return nil, err
	}
	if err = x.receipts.Accepted(ctx, intent.ID, p.SubjectID, accepted.Turn.ID); err != nil {
		return nil, err
	}
	if err = x.markIntakeSubmitted(ctx, intent.ID); err != nil {
		return nil, err
	}
	return groupExecutionResult{State: "admitted", ExecutionID: intent.ID, ConversationID: accepted.Conversation.ID, TurnID: accepted.Turn.ID, SnapshotID: frozen.SnapshotID, CutoffSeq: frozen.CutoffSeq}, nil
}

// 容器属于本人在这个群中的一个员工执行上下文；每条消息仍有独立的 Turn 幂等键。
func groupExecutionConversationKey(owner string, q grouphttp.ExecuteRequest) string {
	runtime := strings.TrimSpace(q.RuntimeID)
	if runtime == "" {
		runtime = "codex"
	}
	return "group-" + roleAutoDigest([]string{owner, q.WorkspaceID, q.GroupChatID, q.TopicID, q.EmployeeID, q.ProjectID, runtime})[:40]
}

// 已有私人Conversation不能改成群执行容器，否则初始历史会把私聊带进群上下文。
func groupExecutionConversationMatches(detail chat.ConversationDetail, groupID, topicID, employeeID string, allowEmpty bool) bool {
	if detail.Conversation.Type != chat.ConversationTypeAgentSession || !allowEmpty && len(detail.Turns) == 0 {
		return false
	}
	turns := make(map[string]struct{}, len(detail.Turns))
	for _, turn := range detail.Turns {
		matched, employeeMatched := false, employeeID == ""
		if turn.Instructions != nil {
			for _, source := range turn.Instructions.Sources {
				if employeeID != "" && source.Kind == "employee_assignment" && source.Enabled {
					if source.ID != employeeID {
						return false
					}
					employeeMatched = true
				}
				if source.Kind == "group_context_binding" && source.Enabled && source.ID == groupID && source.Version == topicID {
					matched = true
				}
			}
		}
		if !matched || !employeeMatched {
			return false
		}
		turns[turn.ID] = struct{}{}
	}
	// share_snapshot 是原私人会话的显式导入，不具有当前群的公开授权凭证。
	for _, message := range detail.Messages {
		if message.TurnID == "" || message.Action == "share_snapshot" {
			return false
		}
		if _, exists := turns[message.TurnID]; !exists {
			return false
		}
	}
	return true
}

const groupExecutionSchema = `CREATE TABLE IF NOT EXISTS fusion_group_execution_conversations (
 owner_id text NOT NULL, workspace_id text NOT NULL, conversation_id text NOT NULL,
 group_id text NOT NULL, topic_id text NOT NULL, employee_id text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(owner_id,workspace_id,conversation_id)
);
CREATE TABLE IF NOT EXISTS fusion_group_executions (
 id text PRIMARY KEY, owner_id text NOT NULL, workspace_id text NOT NULL,
 group_id text NOT NULL, topic_id text NOT NULL, message_id text NOT NULL, employee_id text NOT NULL,
 conversation_id text NOT NULL, snapshot_id text NOT NULL, cutoff_seq bigint NOT NULL,
 request_digest text NOT NULL, native_key text NOT NULL, machine_id text NOT NULL DEFAULT '',
 turn_id text NOT NULL DEFAULT '', state text NOT NULL DEFAULT 'pending', reply_message_id text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT now(), UNIQUE(owner_id,workspace_id,native_key)
);
CREATE TABLE IF NOT EXISTS fusion_group_execution_cards (
 execution_id text PRIMARY KEY REFERENCES fusion_group_executions(id),
 body_key text NOT NULL, body_digest text NOT NULL,
 checkpoint_key text NOT NULL DEFAULT '', checkpoint_digest text NOT NULL DEFAULT '',
 state text NOT NULL DEFAULT 'active', revision bigint NOT NULL DEFAULT 0,
 source_cursor bigint NOT NULL DEFAULT 0, status_rank smallint NOT NULL DEFAULT 0,
 sent_digest text NOT NULL DEFAULT '', lease_token text NOT NULL DEFAULT '', lease_until timestamptz,
 available_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS fusion_group_execution_cards_pending ON fusion_group_execution_cards(available_at,execution_id) WHERE state='active';
CREATE INDEX IF NOT EXISTS fusion_group_invocations_execution_lookup ON fusion_group_invocations(group_id,topic_id,message_id,owner_id,employee_id);` + groupExecutionFenceSchema

type postgresGroupExecutions struct {
	pool   *pgxpool.Pool
	bodies groups.BodyStore
}

// ConversationIDs 只读取当前本人/工作区的执行身份，正文和群共享消息仍在原存储中。
func (s postgresGroupExecutions) ConversationIDs(ctx context.Context, owner, workspace string) (map[string]struct{}, error) {
	return queryConversationIDs(ctx, s.pool, `SELECT conversation_id FROM fusion_group_execution_conversations WHERE owner_id=$1 AND workspace_id=$2
 UNION SELECT conversation_id FROM fusion_group_executions WHERE owner_id=$1 AND workspace_id=$2`, owner, workspace)
}

// RegisterConversation 原子核对新登记和存量回执，显式 ID 也不能串用另一群/话题/员工的容器。
func (s postgresGroupExecutions) RegisterConversation(ctx context.Context, v groupExecutionIntent) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `INSERT INTO fusion_group_execution_conversations(owner_id,workspace_id,conversation_id,group_id,topic_id,employee_id) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`, v.OwnerID, v.WorkspaceID, v.ConversationID, v.GroupID, v.TopicID, v.EmployeeID)
	if err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT group_id,topic_id,employee_id FROM fusion_group_execution_conversations WHERE owner_id=$1 AND workspace_id=$2 AND conversation_id=$3
 UNION SELECT group_id,topic_id,employee_id FROM fusion_group_executions WHERE owner_id=$1 AND workspace_id=$2 AND conversation_id=$3`, v.OwnerID, v.WorkspaceID, v.ConversationID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var groupID, topicID, employeeID string
		if err = rows.Scan(&groupID, &topicID, &employeeID); err != nil {
			rows.Close()
			return err
		}
		if groupID != v.GroupID || topicID != v.TopicID || employeeID != v.EmployeeID {
			rows.Close()
			return groups.ErrConflict
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s postgresGroupExecutions) SaveIntent(ctx context.Context, v groupExecutionIntent) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO fusion_group_executions(id,owner_id,workspace_id,group_id,topic_id,message_id,employee_id,conversation_id,snapshot_id,cutoff_seq,request_digest,native_key,machine_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13) ON CONFLICT DO NOTHING`, v.ID, v.OwnerID, v.WorkspaceID, v.GroupID, v.TopicID, v.MessageID, v.EmployeeID, v.ConversationID, v.SnapshotID, v.CutoffSeq, v.Fingerprint, v.NativeKey, v.MachineID)
	if err != nil {
		return err
	}
	var owner, digest string
	if err = s.pool.QueryRow(ctx, `SELECT owner_id,request_digest FROM fusion_group_executions WHERE id=$1`, v.ID).Scan(&owner, &digest); err != nil {
		return err
	}
	if owner != v.OwnerID || digest != v.Fingerprint {
		return groups.ErrConflict
	}
	return nil
}
func (s postgresGroupExecutions) Accepted(ctx context.Context, id, owner, turnID string) error {
	result, err := s.pool.Exec(ctx, `UPDATE fusion_group_executions SET turn_id=$3,state=CASE WHEN state='pending' THEN 'accepted' ELSE state END,updated_at=now() WHERE id=$1 AND owner_id=$2 AND (turn_id='' OR turn_id=$3)`, id, owner, turnID)
	if err == nil && result.RowsAffected() != 1 {
		return groups.ErrConflict
	}
	return err
}

func groupExecutionError(err error) error {
	if errors.Is(err, groupmaterials.ErrLimit) {
		return errors.Join(groups.ErrInvalid, err)
	}
	if errors.Is(err, chat.ErrForbidden) || errors.Is(err, employee.ErrForbidden) || errors.Is(err, employee.ErrNotFound) {
		return groups.ErrForbidden
	}
	if errors.Is(err, chat.ErrInvalid) || errors.Is(err, employee.ErrInvalid) {
		return groups.ErrInvalid
	}
	if errors.Is(err, chat.ErrConflict) || errors.Is(err, chat.ErrIdempotencyConflict) || errors.Is(err, employee.ErrRevisionConflict) {
		return groups.ErrConflict
	}
	return err
}

func (s postgresGroupExecutions) GetIntent(ctx context.Context, id string) (groupExecutionIntent, error) {
	var v groupExecutionIntent
	err := s.pool.QueryRow(ctx, `SELECT id,owner_id,workspace_id,group_id,topic_id,message_id,employee_id,conversation_id,snapshot_id,cutoff_seq,native_key,machine_id,turn_id FROM fusion_group_executions WHERE id=$1`, id).Scan(&v.ID, &v.OwnerID, &v.WorkspaceID, &v.GroupID, &v.TopicID, &v.MessageID, &v.EmployeeID, &v.ConversationID, &v.SnapshotID, &v.CutoffSeq, &v.NativeKey, &v.MachineID, &v.TurnID)
	return v, err
}

// InvocationAccepted 恢复ACK后的受理窗口：先查原回执/原机器native key，绝不因CP丢回执创建第二个任务身份。
func (x groupChatExecution) InvocationAccepted(ctx context.Context, p iam.Principal, key string, q grouphttp.ExecuteRequest) (bool, error) {
	id := "group-execution-" + roleAutoDigest([]string{p.SubjectID, q.WorkspaceID, key})[:40]
	v, err := x.receipts.GetIntent(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if v.OwnerID != p.SubjectID || v.WorkspaceID != q.WorkspaceID || v.GroupID != q.GroupChatID || v.TopicID != q.TopicID || v.MessageID != q.MessageID || v.EmployeeID != q.EmployeeID || v.SnapshotID != q.SnapshotID || v.CutoffSeq != q.CutoffSeq {
		return false, groups.ErrConflict
	}
	if v.TurnID != "" {
		return true, nil
	}
	accepted, err := x.runner.FindAcceptance(executionenvironment.WithMachine(ctx, v.MachineID), v.WorkspaceID, p.SubjectID, v.NativeKey, chat.ConversationTypeAgentSession)
	if errors.Is(err, chat.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if accepted.Conversation.ID != v.ConversationID || !frozenGroupReplyMatches(accepted.Turn.Instructions, v.SnapshotID, v.EmployeeID) {
		return false, groups.ErrConflict
	}
	if err = x.receipts.Accepted(ctx, id, p.SubjectID, accepted.Turn.ID); err != nil {
		return false, err
	}
	return true, x.markIntakeSubmitted(ctx, id)
}
