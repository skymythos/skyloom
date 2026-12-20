package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// 进度只投影公开回答，不进入群聊天日志和冻结上下文；PG 只存正文/SDK 检查点引用。
type groupChatProgress struct {
	store     postgresGroupExecutions
	employees interface {
		Get(context.Context, iam.Principal, string, employee.ExecutionScope) (employee.View, error)
	}
}
type groupProgressBody struct {
	AuthorID string `json:"authorId"`
	Text     string `json:"text"`
	State    string `json:"state"`
}

func (s postgresGroupExecutions) projectProgress(ctx context.Context, v groupExecutionIntent, detail chat.ConversationDetail) error {
	if s.bodies == nil {
		return nil
	}
	filtered := detail
	filtered.Messages = nil
	for _, m := range detail.Messages {
		if m.TurnID == v.TurnID && m.Role == "assistant" && m.Action != "role_agent_result" {
			filtered.Messages = append(filtered.Messages, m)
		}
	}
	candidate, ok := projectLarkChatTurn(conversation.PendingChatTurn{TurnID: v.TurnID}, filtered)
	if !ok {
		return nil
	}
	text := strings.TrimSpace(candidate.Answer)
	state := "正在思考"
	statusRank := 1
	if candidate.TurnStatus == string(chat.TurnQueued) {
		state = "等待开始"
		statusRank = 0
	}
	if text == "" {
		text = state + "…"
	}
	if r := []rune(text); len(r) > 5000 {
		text = string(r[:5000]) + "\n\n正在继续生成…"
	}
	var author string
	for _, t := range detail.Turns {
		if t.ID == v.TurnID {
			author = groupReplyAuthor(t.Instructions)
		}
	}
	raw, err := json.Marshal(groupProgressBody{AuthorID: author, Text: text, State: state})
	if err != nil {
		return err
	}
	return s.saveProgressBody(ctx, v, raw, candidate.Sequence, statusRank)
}

func (p *groupChatProgress) load(ctx context.Context, key, digest string) ([]byte, error) {
	if key == "" {
		return nil, nil
	}
	raw, err := p.store.bodies.Get(ctx, key, 256<<10)
	if err != nil {
		return nil, err
	}
	if gc.Digest(raw) != digest {
		return nil, groups.ErrConflict
	}
	return raw, nil
}

func (p *groupChatProgress) saveCheckpoint(ctx context.Context, reply imgateway.Reply, raw json.RawMessage) error {
	id := strings.TrimPrefix(reply.ID, "group-progress:")
	return p.store.saveProgressCheckpoint(ctx, id, reply, raw)
}

type groupProgressDelivery struct {
	ID, OwnerID, WorkspaceID, GroupID, TopicID, MessageID, EmployeeID, BodyKey, BodyDigest, CheckpointKey, CheckpointDigest string
	CutoffSeq                                                                                                               int64
	Source                                                                                                                  groups.InvocationSource
}

func (b *groupChatIM) deliverProgress(ctx context.Context, c larkChannelBootstrap, sender imgateway.ReplySender) error {
	p := b.progress
	rows, err := p.store.pool.Query(ctx, `SELECT e.id,e.owner_id,e.workspace_id,e.group_id,e.topic_id,e.message_id,e.employee_id,e.cutoff_seq,c.body_key,c.body_digest,c.checkpoint_key,c.checkpoint_digest,i.source FROM fusion_group_execution_cards c JOIN fusion_group_executions e ON e.id=c.execution_id JOIN fusion_group_invocations i ON i.message_id=e.message_id AND i.group_id=e.group_id AND i.topic_id=e.topic_id AND i.owner_id=e.owner_id AND i.employee_id=e.employee_id WHERE e.reply_message_id='' AND e.state IN ('pending','accepted') AND c.state='active' AND c.body_digest<>c.sent_digest AND c.available_at<=clock_timestamp() AND (c.lease_until IS NULL OR c.lease_until<=clock_timestamp()) AND i.provider=$1 AND i.installation_id=$2 ORDER BY c.available_at,e.id LIMIT 10`, c.Provider, b.installation(c))
	if err != nil {
		return err
	}
	var values []groupProgressDelivery
	for rows.Next() {
		var v groupProgressDelivery
		var raw []byte
		if err = rows.Scan(&v.ID, &v.OwnerID, &v.WorkspaceID, &v.GroupID, &v.TopicID, &v.MessageID, &v.EmployeeID, &v.CutoffSeq, &v.BodyKey, &v.BodyDigest, &v.CheckpointKey, &v.CheckpointDigest, &raw); err != nil {
			break
		}
		if err = json.Unmarshal(raw, &v.Source); err != nil {
			break
		}
		values = append(values, v)
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		return err
	}
	var joined error
	for _, v := range values {
		local, cancel := context.WithTimeout(ctx, 10*time.Second)
		err = b.sendProgress(local, c, sender, v)
		cancel()
		if err != nil {
			_, deferErr := p.store.pool.Exec(ctx, `UPDATE fusion_group_execution_cards SET available_at=clock_timestamp()+interval '10 seconds' WHERE execution_id=$1 AND state='active'`, v.ID)
			err = errors.Join(err, deferErr)
		}
		joined = errors.Join(joined, err)
	}
	return joined
}

func (b *groupChatIM) sendProgress(ctx context.Context, c larkChannelBootstrap, sender imgateway.ReplySender, v groupProgressDelivery) error {
	progress := b.progress
	principal, err := b.identity.ResolveActivePrincipal(ctx, v.OwnerID)
	if err != nil {
		return err
	}
	if principal.SubjectID != v.OwnerID || principal.Status != iam.UserActive || principal.IsService() || !principal.CanAccessWorkspace(v.WorkspaceID) {
		return groups.ErrForbidden
	}
	ctx = iam.WithPrincipal(ctx, principal)
	if b.progressAuthority != nil {
		invocation := groups.Invocation{ID: v.ID, Source: v.Source, OwnerID: v.OwnerID, GroupID: v.GroupID, WorkspaceID: v.WorkspaceID, EmployeeID: v.EmployeeID}
		if _, err = b.progressAuthority(ctx, invocation); err != nil {
			return err
		}
	}
	if _, err = b.groups.ExecutionMessage(ctx, principal, v.GroupID, v.TopicID, v.MessageID, v.EmployeeID, v.CutoffSeq); err != nil {
		return err
	}
	allowed, err := b.allowlist.ChatAllowed(ctx, c.Provider, c.TenantID, v.WorkspaceID, v.Source.ExternalGroupID)
	if err != nil {
		return err
	}
	if !allowed {
		return groups.ErrForbidden
	}
	raw, err := progress.load(ctx, v.BodyKey, v.BodyDigest)
	if err != nil {
		return err
	}
	var body groupProgressBody
	if err = json.Unmarshal(raw, &body); err != nil {
		return err
	}
	author, err := progress.employees.Get(ctx, principal, body.AuthorID, employee.ExecutionScope{WorkspaceID: v.WorkspaceID, AudienceKind: "group", AudienceID: v.GroupID})
	if err != nil {
		return err
	}
	if author.Kind != employee.Root || author.Lifecycle != employee.Active {
		return groups.ErrForbidden
	}
	target, err := progress.employees.Get(ctx, principal, v.EmployeeID, employee.ExecutionScope{WorkspaceID: v.WorkspaceID, AudienceKind: "group", AudienceID: v.GroupID})
	if err != nil {
		return err
	}
	if target.Lifecycle != employee.Active {
		return groups.ErrForbidden
	}
	title := author.DisplayName
	if author.Kind == employee.Root && b.botNames != nil {
		if botName := b.botNames.Resolve(ctx, c); botName != "" {
			title = botName
		}
	}
	if title == "" {
		title = "SkyBot"
	}
	token := uuid.NewString()
	var revision int64
	// 获得租约后重读检查点，防止扫描期间另一 worker 更新了 sequence。
	err = progress.store.pool.QueryRow(ctx, `UPDATE fusion_group_execution_cards SET lease_token=$2,lease_until=clock_timestamp()+interval '30 seconds',revision=revision+1,available_at=clock_timestamp()+interval '2 seconds' WHERE execution_id=$1 AND state='active' AND body_digest=$3 AND sent_digest<>body_digest AND available_at<=clock_timestamp() AND EXISTS(SELECT 1 FROM fusion_group_executions e WHERE e.id=execution_id AND e.reply_message_id='' AND e.state IN ('pending','accepted')) AND (lease_until IS NULL OR lease_until<=clock_timestamp()) RETURNING revision,checkpoint_key,checkpoint_digest`, v.ID, token, v.BodyDigest).Scan(&revision, &v.CheckpointKey, &v.CheckpointDigest)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	checkpoint, err := progress.load(ctx, v.CheckpointKey, v.CheckpointDigest)
	if err == nil {
		thread := groupProgressThread(v.Source)
		reply := imgateway.Reply{ID: "group-progress:" + v.ID, Provider: c.Provider, TenantID: c.TenantID, ChatID: v.Source.ExternalGroupID, ChatType: imgateway.ChatTypeGroup, ReplyTo: thread, Threaded: thread != "", Text: body.Text, Streaming: true, Revision: revision, LeaseToken: token, Delivery: checkpoint, View: &imgateway.ConversationView{Answer: &imgateway.AnswerView{Agent: title, State: body.State}}}
		err = sender.SendBotReply(ctx, reply)
	}
	// 失败保留 SDK pending UUID；成功只确认本次正文，新正文留待下一轮。
	sent := ""
	if err == nil {
		sent = v.BodyDigest
	}
	_, finishErr := progress.store.pool.Exec(ctx, `UPDATE fusion_group_execution_cards SET sent_digest=CASE WHEN $3='' THEN sent_digest ELSE $3 END,lease_token='',lease_until=NULL WHERE execution_id=$1 AND lease_token=$2`, v.ID, token, sent)
	return errors.Join(err, finishErr)
}

// 最终 outbox 接管原卡片：先围栏旧流再 ClaimDelivery，不把终态覆盖回处理中。
// 旧执行保留原群/话题，最终消息可落入统一群；两种位置都匹配原检查点，避免新建第二张卡。
func (p *groupChatProgress) finalCheckpoint(ctx context.Context, d groups.Delivery) (bool, json.RawMessage, error) {
	var key, digest string
	err := p.store.pool.QueryRow(ctx, `UPDATE fusion_group_execution_cards c SET state='finalizing' FROM fusion_group_executions e LEFT JOIN fusion_group_aliases a ON a.alias_group_id=e.group_id LEFT JOIN fusion_group_topic_aliases t ON t.alias_topic_id=e.topic_id WHERE e.id=c.execution_id AND e.reply_message_id=$1 AND ((e.group_id=$2 AND e.topic_id=$3) OR (COALESCE(a.group_id,e.group_id)=$2 AND COALESCE(t.topic_id,e.topic_id)=$3)) AND e.owner_id=$4 AND (c.state='finalizing' OR (c.state='active' AND (c.lease_until IS NULL OR c.lease_until<=clock_timestamp()))) RETURNING c.checkpoint_key,c.checkpoint_digest`, d.Event.MessageID, d.GroupChatID, d.TopicID, d.Event.SenderID).Scan(&key, &digest)
	if errors.Is(err, pgx.ErrNoRows) {
		var exists bool
		err = p.store.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM fusion_group_execution_cards c JOIN fusion_group_executions e ON e.id=c.execution_id LEFT JOIN fusion_group_aliases a ON a.alias_group_id=e.group_id LEFT JOIN fusion_group_topic_aliases t ON t.alias_topic_id=e.topic_id WHERE e.reply_message_id=$1 AND ((e.group_id=$2 AND e.topic_id=$3) OR (COALESCE(a.group_id,e.group_id)=$2 AND COALESCE(t.topic_id,e.topic_id)=$3)) AND e.owner_id=$4)`, d.Event.MessageID, d.GroupChatID, d.TopicID, d.Event.SenderID).Scan(&exists)
		return !exists, nil, err
	}
	if err != nil {
		return false, nil, err
	}
	raw, err := p.load(ctx, key, digest)
	return err == nil, raw, err
}

func groupProgressThread(source groups.InvocationSource) string {
	if source.ExternalThreadID == source.ExternalMessageID && !source.ReplyInThread {
		return ""
	}
	return source.ExternalThreadID
}

func (b *groupChatIM) finalGroupProgress(ctx context.Context, d groups.Delivery) (string, json.RawMessage, bool, error) {
	if b.progress == nil || d.Event.ActorID == "" {
		return "", nil, true, nil
	}
	if imgateway.IsLarkProvider(d.Channel.Provider) {
		ready, raw, err := b.progress.finalCheckpoint(ctx, d)
		return "", raw, ready, err
	}
	if d.Channel.Provider != "slack" || d.ProgressExecutionID == "" {
		return "", nil, true, nil
	}
	return b.finalSlackProgress(ctx, d)
}

// 最终消息提交 outbox 时已绑定执行 ID。即使最终消息早于执行回执行可见，也会等待
// 原进度租约退出。只允许同一安装、群、原任务和发起人接管进度。
func (b *groupChatIM) finalSlackProgress(ctx context.Context, d groups.Delivery) (string, json.RawMessage, bool, error) {
	p := b.progress
	invocation := groups.Invocation{ID: d.ProgressExecutionID, OwnerID: d.Event.SenderID}
	var key, digest string
	var source []byte
	var sealed bool
	err := p.store.pool.QueryRow(ctx, `
		WITH target AS (
			SELECT e.id, e.group_id, e.workspace_id, e.employee_id, i.source
			FROM fusion_group_executions e
			JOIN fusion_group_invocations i ON i.group_id=e.group_id AND i.topic_id=e.topic_id
			  AND i.message_id=e.message_id AND i.owner_id=e.owner_id AND i.employee_id=e.employee_id
			LEFT JOIN fusion_group_aliases a ON a.alias_group_id=e.group_id
			LEFT JOIN fusion_group_topic_aliases t ON t.alias_topic_id=e.topic_id
			WHERE e.id=$1 AND e.owner_id=$2 AND COALESCE(a.group_id,e.group_id)=$3 AND COALESCE(t.topic_id,e.topic_id)=$4
			  AND e.message_id=$5 AND i.provider='slack' AND i.installation_id=$6 AND i.source->>'ExternalGroupID'=$7
		), sealed AS (
			INSERT INTO fusion_group_execution_cards AS c (execution_id,body_key,body_digest,state)
			SELECT id,'','','finalizing' FROM target
			ON CONFLICT (execution_id) DO UPDATE SET state='finalizing'
			WHERE c.state='finalizing' OR (c.state='active' AND (c.lease_until IS NULL OR c.lease_until<=clock_timestamp()))
			RETURNING execution_id,checkpoint_key,checkpoint_digest
		)
		SELECT COALESCE(s.checkpoint_key,''),COALESCE(s.checkpoint_digest,''),s.execution_id IS NOT NULL,
		       t.source,t.group_id,t.workspace_id,t.employee_id FROM target t LEFT JOIN sealed s ON s.execution_id=t.id`,
		d.ProgressExecutionID, d.Event.SenderID, d.GroupChatID, d.TopicID, d.Event.ReplyTo, d.Channel.InstallationID, d.Channel.ExternalGroupID,
	).Scan(&key, &digest, &sealed, &source, &invocation.GroupID, &invocation.WorkspaceID, &invocation.EmployeeID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, false, groups.ErrForbidden
	}
	if err != nil || !sealed {
		return "", nil, false, err
	}
	if err = json.Unmarshal(source, &invocation.Source); err != nil {
		return "", nil, false, err
	}
	if groupProgressThread(invocation.Source) != d.ExternalThreadID {
		return "", nil, false, groups.ErrForbidden
	}
	if b.progressAuthority != nil {
		if _, err = b.progressAuthority(ctx, invocation); err != nil {
			return "", nil, false, err
		}
	}
	raw, err := p.load(ctx, key, digest)
	return "group-progress:" + d.ProgressExecutionID, raw, err == nil, err
}
