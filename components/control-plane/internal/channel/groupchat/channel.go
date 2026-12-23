package groupchat

import (
	"context"
	"encoding/json"
	"errors"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/jackc/pgx/v5"
)

// BindChannel 只供完成供应商管理授权校验的内部入口调用。完整三元组唯一，不以名称合并群。
func (s *Service) BindChannel(ctx context.Context, p iam.Principal, groupID string, c Channel) error {
	if c.Provider == "" || c.InstallationID == "" || c.ExternalGroupID == "" {
		return ErrInvalid
	}
	tx, e := s.db.Begin(ctx)
	if e != nil {
		return e
	}
	defer rollback(ctx, tx)
	if _, e = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, channelIdentity(c)); e != nil {
		return e
	}
	g, e := s.authorized(ctx, tx, p, groupID, false)
	if e != nil {
		return e
	}
	if g.OwnerID != p.SubjectID {
		return ErrForbidden
	}
	if e = registerChannel(ctx, tx, g.ID, c); e != nil {
		return e
	}
	return tx.Commit(ctx)
}

// ResolveChannel 仅可信渠道适配器调用；不接受外部裸 chatID 或浏览器自报绑定。
func (s *Service) ResolveChannel(ctx context.Context, c Channel) (string, string, error) {
	var g, t string
	e := s.db.QueryRow(ctx, `SELECT g.id,g.topic_id FROM fusion_group_channels c JOIN fusion_group_chats g ON g.id=c.group_id WHERE c.provider=$1 AND c.installation_id=$2 AND c.external_group_id=$3 AND ($4='' OR c.namespace_id=$4)`, c.Provider, c.InstallationID, c.ExternalGroupID, c.NamespaceID).Scan(&g, &t)
	if errors.Is(e, pgx.ErrNoRows) {
		e = ErrNotFound
	}
	return g, t, e
}

// IngressRequest 的身份必须由验签和供应商身份关联恢复。messageId 是供应商稳定 ID。
type IngressRequest struct {
	ExternalAuthor    *gc.ExternalAuthor
	Invocation        *InvocationSource
	Channel           Channel
	ExternalMessageID string
	ExternalThreadID  string
	Text              string
	ReplyTo           string
	// TargetActorID 仅由受管适配器按当前已关联真人的 Root 员工解析。
	TargetActorID string
}

// Ingress 将供应商消息纳入相同日志，不创建 Turn。外部回流先匹配已记录的投递回执。
func (s *Service) Ingress(ctx context.Context, p iam.Principal, r IngressRequest) (SendResult, error) {
	if r.ExternalMessageID == "" {
		return SendResult{}, ErrInvalid
	}
	if ref := r.Invocation; ref != nil && (ref.Provider != r.Channel.Provider || ref.InstallationID != r.Channel.InstallationID || ref.ExternalGroupID != r.Channel.ExternalGroupID || ref.ExternalMessageID != r.ExternalMessageID) {
		return SendResult{}, ErrInvalid
	}
	id, topic, e := s.ResolveChannel(ctx, r.Channel)
	if e != nil {
		return SendResult{}, e
	}
	if r.ExternalAuthor != nil {
		return s.invokeCollected(ctx, p, id, r)
	}
	var key, d string
	e = s.db.QueryRow(ctx, `SELECT e.body_key,e.digest FROM fusion_group_outbox o JOIN fusion_group_events e ON e.topic_id=o.topic_id AND e.seq=o.seq LEFT JOIN fusion_group_aliases a ON a.alias_group_id=o.group_id WHERE COALESCE(a.group_id,o.group_id)=$1 AND o.provider_message_id=$2 ORDER BY e.revision DESC LIMIT 1`, id, r.ExternalMessageID).Scan(&key, &d)
	if e == nil {
		if _, err := s.Get(ctx, p, id); err != nil {
			return SendResult{}, err
		}
		event, err := s.readEvent(ctx, key, d)
		return SendResult{Event: event, DeliveryState: "delivered", Replayed: true}, err
	}
	if !errors.Is(e, pgx.ErrNoRows) {
		return SendResult{}, e
	}
	// 已保存的供应商消息决定共享日志位置，第二个 Bot 的线程回复策略不新建消息。
	var existingTopic string
	e = s.db.QueryRow(ctx, `SELECT topic_id FROM fusion_group_events WHERE group_id=$1 AND external_message_id=$2 AND source='im'`, id, r.ExternalMessageID).Scan(&existingTopic)
	if e == nil {
		topic = existingTopic
	} else if !errors.Is(e, pgx.ErrNoRows) {
		return SendResult{}, e
	} else if r.ExternalThreadID != "" {
		t, err := s.EnsureTopic(ctx, p, id, r.ExternalThreadID)
		if err != nil {
			return SendResult{}, err
		}
		topic = t.ID
	}
	return s.appendAs(ctx, p, SendRequest{GroupChatID: id, TopicID: topic, Text: r.Text, ReplyTo: r.ReplyTo, ActorID: r.TargetActorID, ExternalMessageID: r.ExternalMessageID}, "im", hash([]string{id, r.ExternalMessageID}), "", 0, false, "", r.Invocation)
}

// Delivery 是待投递意图，调用方须以 deliveryID 复用供应商幂等键。
type Delivery struct {
	ProgressExecutionID string       `json:"-"`
	Publication         *Publication `json:"-"`
	TopicID             string       `json:"topicId"`
	ExternalThreadID    string       `json:"externalThreadId,omitempty"`
	DeliveryID          string       `json:"deliveryId"`
	GroupChatID         string       `json:"groupChatId"`
	Seq                 int64        `json:"seq"`
	Channel             Channel      `json:"channel"`
	Event               gc.Event     `json:"message"`
	State               string       `json:"state"`
}

// Outbox 返回 pending/unknown；unknown 必须先查供应商回执，不可盲目再次发送。
// 它是可信内部端口；对每条消息重新校验原发送者仍有群读取权，撤权后停止释放正文。
func (s *Service) Outbox(ctx context.Context, limit int) ([]Delivery, error) {
	return s.outbox(ctx, limit, "", "")
}

// OutboxForInstallation 避免已停用安装的待投递阻塞当前安装的队列。
func (s *Service) OutboxForInstallation(ctx context.Context, provider, installation string, limit int) ([]Delivery, error) {
	if provider == "" || installation == "" {
		return nil, ErrInvalid
	}
	return s.outbox(ctx, limit, provider, installation)
}
func (s *Service) outbox(ctx context.Context, limit int, provider, installation string) ([]Delivery, error) {
	if limit < 1 || limit > 100 {
		return nil, ErrInvalid
	}

	// 已明确撤销群读取权的 pending 只更新元数据，不释放正文、不发送网络请求。
	if _, err := s.db.Exec(ctx, `WITH failed AS (
 UPDATE fusion_group_outbox o SET state='failed'
 FROM fusion_group_events e
 WHERE e.topic_id=o.topic_id AND e.seq=o.seq AND o.state='pending'
 AND ($1='' OR o.provider=$1) AND ($2='' OR o.installation_id=$2)
 AND NOT EXISTS(SELECT 1 FROM fusion_group_members m LEFT JOIN fusion_group_member_history h ON h.topic_id=o.topic_id AND h.user_id=m.user_id WHERE m.group_id=o.group_id AND m.user_id=e.sender_id AND m.can_read AND e.seq>=COALESCE(h.history_from,m.history_from))
 RETURNING o.topic_id,o.seq)
 UPDATE fusion_group_events e SET delivery_state='failed' FROM failed f WHERE e.topic_id=f.topic_id AND e.seq=f.seq`, provider, installation); err != nil {
		return nil, err
	}
	rows, e := s.db.Query(ctx, `SELECT o.group_id,o.topic_id,o.external_thread_id,o.seq,o.state,o.provider,o.installation_id,o.external_group_id,e.body_key,e.digest,o.publication,o.progress_execution_id FROM fusion_group_outbox o JOIN fusion_group_events e ON e.topic_id=o.topic_id AND e.seq=o.seq JOIN fusion_group_topics t ON t.id=o.topic_id JOIN fusion_group_members m ON m.group_id=o.group_id AND m.user_id=e.sender_id LEFT JOIN fusion_group_member_history h ON h.topic_id=o.topic_id AND h.user_id=m.user_id WHERE o.state IN ('pending','unknown') AND m.can_read AND e.seq>=COALESCE(h.history_from,m.history_from) AND ($2='' OR o.provider=$2) AND ($3='' OR o.installation_id=$3) ORDER BY (o.state='pending') DESC,o.last_attempt_at NULLS FIRST,o.group_id,o.seq LIMIT $1`, limit, provider, installation)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []Delivery{}
	for rows.Next() {
		var x Delivery
		var key, d string
		var publication []byte
		if e = rows.Scan(&x.GroupChatID, &x.TopicID, &x.ExternalThreadID, &x.Seq, &x.State, &x.Channel.Provider, &x.Channel.InstallationID, &x.Channel.ExternalGroupID, &key, &d, &publication, &x.ProgressExecutionID); e != nil {
			return nil, e
		}
		if len(publication) > 0 && json.Unmarshal(publication, &x.Publication) != nil {
			return nil, ErrInvalid
		}
		x.DeliveryID = hash([]any{x.GroupChatID, x.TopicID, x.Seq})
		x.Event, e = s.readEvent(ctx, key, d)
		if e != nil {
			return nil, e
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// RecordDelivery 不创建消息。unknown 保留真实不确定状态，delivered 为终态。
func (s *Service) RecordDelivery(ctx context.Context, groupID string, seq int64, state, providerMessageID string, topicIDs ...string) error {
	topicID, topicErr := s.deliveryTopic(ctx, groupID, topicIDs)
	if topicErr != nil {
		return topicErr
	}
	if state != "delivered" && state != "unknown" && state != "failed" {
		return ErrInvalid
	}
	if state == "delivered" && providerMessageID == "" {
		return ErrInvalid
	}
	tx, e := s.db.Begin(ctx)
	if e != nil {
		return e
	}
	defer rollback(ctx, tx)
	tag, e := tx.Exec(ctx, `UPDATE fusion_group_outbox SET state=$3,provider_message_id=$4 WHERE topic_id=$1 AND seq=$2 AND ($3<>'failed' OR state='pending') AND (state<>'delivered' OR ($3='delivered' AND provider_message_id=$4))`, topicID, seq, state, providerMessageID)
	if e != nil {
		return e
	}
	if tag.RowsAffected() != 1 {
		return ErrConflict
	}
	_, e = tx.Exec(ctx, `UPDATE fusion_group_events SET delivery_state=$3 WHERE topic_id=$1 AND seq=$2`, topicID, seq, state)
	if e != nil {
		return e
	}
	return tx.Commit(ctx)
}

// channelIdentity 在可信组织内共享群；空 namespace 保持旧内部调用的安装隔离。
func channelIdentity(c Channel) string {
	if c.NamespaceID == "" {
		return hash([]string{"installation", c.Provider, c.InstallationID, c.ExternalGroupID})
	}
	return hash([]string{"namespace", c.NamespaceID, c.Provider, c.ExternalGroupID})
}

// registerChannel 同时登记群身份与执行路由；相同安装指向另一组织/群时拒绝，事务回滚。
func registerChannel(ctx context.Context, tx pgx.Tx, groupID string, c Channel) error {
	if c.NamespaceID != "" {
		_, err := tx.Exec(ctx, `INSERT INTO fusion_group_channel_identities(namespace_id,provider,external_group_id,group_id) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, c.NamespaceID, c.Provider, c.ExternalGroupID, groupID)
		if err != nil {
			return err
		}
		var existing string
		if err = tx.QueryRow(ctx, `SELECT group_id FROM fusion_group_channel_identities WHERE namespace_id=$1 AND provider=$2 AND external_group_id=$3`, c.NamespaceID, c.Provider, c.ExternalGroupID).Scan(&existing); err != nil {
			return err
		}
		if existing != groupID {
			return ErrConflict
		}
	}
	// 空 namespace 是旧版本留下的安装绑定；只有可信入口可补值，不覆盖已有组织。
	if c.NamespaceID != "" {
		if _, err := tx.Exec(ctx, `UPDATE fusion_group_channels SET namespace_id=$4 WHERE provider=$1 AND installation_id=$2 AND external_group_id=$3 AND namespace_id='' AND group_id=$5`, c.Provider, c.InstallationID, c.ExternalGroupID, c.NamespaceID, groupID); err != nil {
			return err
		}
	}
	channelKind := c.ChannelKind
	if channelKind == "" {
		channelKind = "platform_bot"
	}
	_, err := tx.Exec(ctx, `INSERT INTO fusion_group_channels(group_id,provider,installation_id,external_group_id,namespace_id,channel_kind,connection_id,agent_id,group_all_msg_verified,explicit_link) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT(provider,installation_id,external_group_id) DO UPDATE SET channel_kind=CASE WHEN excluded.channel_kind<>'' THEN excluded.channel_kind ELSE fusion_group_channels.channel_kind END,connection_id=CASE WHEN excluded.connection_id<>'' THEN excluded.connection_id ELSE fusion_group_channels.connection_id END,agent_id=CASE WHEN excluded.agent_id<>'' THEN excluded.agent_id ELSE fusion_group_channels.agent_id END,group_all_msg_verified=fusion_group_channels.group_all_msg_verified OR excluded.group_all_msg_verified,explicit_link=fusion_group_channels.explicit_link OR excluded.explicit_link`, groupID, c.Provider, c.InstallationID, c.ExternalGroupID, c.NamespaceID, channelKind, c.ConnectionID, c.AgentID, c.GroupAllMsgVerified, c.ExplicitLink)
	if err != nil {
		return err
	}
	var matches bool
	err = tx.QueryRow(ctx, `SELECT group_id=$4 AND namespace_id=$5 FROM fusion_group_channels WHERE provider=$1 AND installation_id=$2 AND external_group_id=$3`, c.Provider, c.InstallationID, c.ExternalGroupID, groupID, c.NamespaceID).Scan(&matches)
	if err == nil && !matches {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	var hasPrimary bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM fusion_group_channels WHERE group_id=$1 AND is_primary_collector)`, groupID).Scan(&hasPrimary); err != nil {
		return err
	}
	if !hasPrimary || c.IsPrimaryCollector {
		if c.IsPrimaryCollector {
			if _, err = tx.Exec(ctx, `UPDATE fusion_group_channels SET is_primary_collector=false WHERE group_id=$1 AND is_primary_collector`, groupID); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `UPDATE fusion_group_channels SET is_primary_collector=true WHERE group_id=$1 AND provider=$2 AND installation_id=$3 AND external_group_id=$4 AND NOT EXISTS(SELECT 1 FROM fusion_group_channels WHERE group_id=$1 AND is_primary_collector)`, groupID, c.Provider, c.InstallationID, c.ExternalGroupID)
	}
	return err
}

func validAgentChannelIdent(c Channel) bool {
	return c.NamespaceID != "" && c.Provider != "" && c.InstallationID != "" && c.ExternalGroupID != ""
}

func (s *Service) EnsureAgentChannel(ctx context.Context, c Channel, defaultBoundWorkspaceID string) (string, int64, error) {
	if !validAgentChannelIdent(c) {
		return "", 0, ErrInvalid
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return "", 0, err
	}
	defer rollback(ctx, tx)
	id, committedSeq, err := ensureAgentChannelTx(ctx, tx, c, defaultBoundWorkspaceID)
	if err != nil {
		return "", 0, err
	}
	return id, committedSeq, tx.Commit(ctx)
}

func ensureAgentChannelTx(ctx context.Context, tx pgx.Tx, c Channel, defaultBoundWorkspaceID string) (string, int64, error) {
	id, err := ensureCollectionChannel(ctx, tx, c)
	if err != nil {
		return "", 0, err
	}
	if _, err = tx.Exec(ctx, `SELECT id FROM fusion_group_chats WHERE id=$1 FOR UPDATE`, id); err != nil {
		return "", 0, err
	}
	if err = requireLiveGroup(ctx, tx, id); err != nil {
		return "", 0, err
	}
	if defaultBoundWorkspaceID != "" {
		if _, err = tx.Exec(ctx, `UPDATE fusion_group_chats SET bound_workspace_id=$2 WHERE id=$1 AND bound_workspace_id=''`, id, defaultBoundWorkspaceID); err != nil {
			return "", 0, err
		}
	}
	var committedSeq int64
	err = tx.QueryRow(ctx, `SELECT t.committed_seq FROM fusion_group_chats g JOIN fusion_group_topics t ON t.id=g.topic_id WHERE g.id=$1`, id).Scan(&committedSeq)
	return id, committedSeq, err
}

func (s *Service) ResolveNamespaceGroup(ctx context.Context, namespaceID, provider, externalGroupID string) (string, string, error) {
	var g, t string
	err := s.db.QueryRow(ctx, `SELECT g.id,g.topic_id FROM fusion_group_channel_identities i JOIN fusion_group_chats g ON g.id=i.group_id WHERE i.namespace_id=$1 AND i.provider=$2 AND i.external_group_id=$3`, namespaceID, provider, externalGroupID).Scan(&g, &t)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", ErrNotFound
	}
	return g, t, err
}

func (s *Service) ElectPrimaryCollector(ctx context.Context, groupID string, activeConnectionIDs []string, allowPlatformBot bool) (Channel, bool, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Channel{}, false, err
	}
	defer rollback(ctx, tx)
	if err = requireLiveGroup(ctx, tx, groupID); err != nil {
		return Channel{}, false, err
	}
	if _, err = tx.Exec(ctx, `SELECT id FROM fusion_group_chats WHERE id=$1 FOR UPDATE`, groupID); err != nil {
		return Channel{}, false, err
	}
	if _, err = tx.Exec(ctx, `UPDATE fusion_group_channels SET is_primary_collector=false WHERE group_id=$1 AND is_primary_collector`, groupID); err != nil {
		return Channel{}, false, err
	}
	var chosen Channel
	err = tx.QueryRow(ctx, `SELECT provider,installation_id,external_group_id,namespace_id,channel_kind,connection_id,agent_id,group_all_msg_verified,explicit_link FROM fusion_group_channels WHERE group_id=$1 AND ((channel_kind='platform_bot' AND $2) OR (channel_kind='managed_agent' AND connection_id=ANY($3))) ORDER BY (channel_kind='platform_bot') DESC,group_all_msg_verified DESC,installation_id LIMIT 1`, groupID, allowPlatformBot, activeConnectionIDs).Scan(&chosen.Provider, &chosen.InstallationID, &chosen.ExternalGroupID, &chosen.NamespaceID, &chosen.ChannelKind, &chosen.ConnectionID, &chosen.AgentID, &chosen.GroupAllMsgVerified, &chosen.ExplicitLink)
	if errors.Is(err, pgx.ErrNoRows) {
		return Channel{}, false, tx.Commit(ctx)
	}
	if err != nil {
		return Channel{}, false, err
	}
	chosen.IsPrimaryCollector = true
	if _, err = tx.Exec(ctx, `UPDATE fusion_group_channels SET is_primary_collector=true WHERE group_id=$1 AND provider=$2 AND installation_id=$3 AND external_group_id=$4`, groupID, chosen.Provider, chosen.InstallationID, chosen.ExternalGroupID); err != nil {
		return Channel{}, false, err
	}
	return chosen, true, tx.Commit(ctx)
}

func (s *Service) GetPrimaryCollector(ctx context.Context, groupID string) (Channel, bool, error) {
	var c Channel
	err := s.db.QueryRow(ctx, `SELECT provider,installation_id,external_group_id,namespace_id,channel_kind,connection_id,agent_id,is_primary_collector,group_all_msg_verified,explicit_link FROM fusion_group_channels WHERE group_id=$1 AND is_primary_collector LIMIT 1`, groupID).Scan(&c.Provider, &c.InstallationID, &c.ExternalGroupID, &c.NamespaceID, &c.ChannelKind, &c.ConnectionID, &c.AgentID, &c.IsPrimaryCollector, &c.GroupAllMsgVerified, &c.ExplicitLink)
	if errors.Is(err, pgx.ErrNoRows) {
		return Channel{}, false, nil
	}
	if err != nil {
		return Channel{}, false, err
	}
	return c, true, nil
}

// ChannelNamespace 只接受适配器已验证的组织与租户。Feishu/Lark chat 跨应用稳定，Slack channel 还受 workspace 限定。
func ChannelNamespace(provider, organization, tenant string) string {
	if organization == "" {
		return ""
	}
	if provider == "slack" {
		return organization + ":slack:" + tenant
	}
	return organization
}

// selectDeliveryChannel 在消息提交事务中冻结发送安装，加入第二个 Bot 不会广播已有 outbox。
// 回复按原 invocation 找 Bot；多调用无法从作者唯一恢复时拒绝，可信完成发布器可传显式 route。
func selectDeliveryChannel(ctx context.Context, tx pgx.Tx, g Group, event gc.Event, explicit *Channel) (Channel, bool, error) {
	var route Channel
	if explicit != nil {
		route = *explicit
		var valid bool
		err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM fusion_group_channels WHERE group_id=$1 AND provider=$2 AND installation_id=$3 AND external_group_id=$4)`, g.ID, route.Provider, route.InstallationID, route.ExternalGroupID).Scan(&valid)
		if err != nil {
			return route, false, err
		}
		if !valid {
			return route, false, ErrForbidden
		}
		return route, true, nil
	}
	// 修订沿用最初外部卡片所属安装，不能因默认 Bot 变化改写其他 Bot 的卡片。
	if event.Revision > 1 {
		err := tx.QueryRow(ctx, `SELECT o.provider,o.installation_id,o.external_group_id FROM fusion_group_outbox o JOIN fusion_group_events e USING(topic_id,seq) WHERE e.topic_id=$1 AND e.message_id=$2 ORDER BY e.seq LIMIT 1`, g.TopicID, event.MessageID).Scan(&route.Provider, &route.InstallationID, &route.ExternalGroupID)
		if err == nil {
			return route, true, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return route, false, err
		}
	}
	if event.Source == "agent" && event.ReplyTo != "" {
		rows, err := tx.Query(ctx, `SELECT i.provider,i.installation_id,i.source->>'ExternalGroupID',i.employee_id FROM fusion_group_invocations i LEFT JOIN fusion_group_aliases a ON a.alias_group_id=i.group_id WHERE COALESCE(a.group_id,i.group_id)=$1 AND i.message_id=$2 AND i.owner_id=$3 ORDER BY (i.employee_id=$4) DESC,i.id`, g.ID, event.ReplyTo, event.SenderID, event.ActorID)
		if err != nil {
			return route, false, err
		}
		var choices []Channel
		for rows.Next() {
			var c Channel
			var employee string
			if err = rows.Scan(&c.Provider, &c.InstallationID, &c.ExternalGroupID, &employee); err != nil {
				rows.Close()
				return route, false, err
			}
			if employee == event.ActorID {
				rows.Close()
				return c, true, nil
			}
			choices = append(choices, c)
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return route, false, err
		}
		if len(choices) == 1 {
			return choices[0], true, nil
		}
		if len(choices) > 1 {
			return route, false, ErrConflict
		}
	}
	err := tx.QueryRow(ctx, `SELECT provider,installation_id,external_group_id,namespace_id FROM fusion_group_channels WHERE group_id=$1 ORDER BY (installation_id LIKE 'installation:%') DESC,provider,installation_id LIMIT 1`, g.ID).Scan(&route.Provider, &route.InstallationID, &route.ExternalGroupID, &route.NamespaceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return route, false, nil
	}
	return route, err == nil, err
}

// ReplyChannel 供完成发布器按原受理目标恢复发送 Bot；回复作者可与执行目标不同。
// 例如 Role 工作由 Root 总结，employeeID 仍是 Role 目标 → 返回 Role 安装；不确定时拒绝。
func (s *Service) ReplyChannel(ctx context.Context, p iam.Principal, groupID, messageID, employeeID string) (*Channel, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer rollback(ctx, tx)
	g, err := s.authorized(ctx, tx, p, groupID, false)
	if err != nil {
		return nil, err
	}
	if err = tx.QueryRow(ctx, `SELECT COALESCE((SELECT group_id FROM fusion_group_aliases WHERE alias_group_id=$1),$1)`, g.ID).Scan(&g.ID); err != nil {
		return nil, err
	}
	route, bound, err := selectDeliveryChannel(ctx, tx, g, gc.Event{Source: "agent", ReplyTo: messageID, SenderID: p.SubjectID, ActorID: employeeID}, nil)
	if err != nil {
		return nil, err
	}
	if !bound {
		return nil, nil
	}
	return &route, nil
}

// selectDeliveryThread 与安装一起冻结投递位置；同一共享消息的两个 Bot 可以采用不同线程策略。
// 无 invocation 的 Web 消息沿当前话题；IM 回复严格读取被选安装的入站策略，禁止借另一 Bot 的默认值。
func selectDeliveryThread(ctx context.Context, tx pgx.Tx, g Group, event gc.Event, route Channel) (string, error) {
	var thread string
	if event.Revision > 1 {
		err := tx.QueryRow(ctx, `SELECT o.external_thread_id FROM fusion_group_outbox o JOIN fusion_group_events e USING(topic_id,seq) WHERE e.topic_id=$1 AND e.message_id=$2 ORDER BY e.seq LIMIT 1`, g.TopicID, event.MessageID).Scan(&thread)
		if err == nil {
			return thread, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return "", err
		}
	}
	if event.Source == "agent" && event.ReplyTo != "" {
		var raw []byte
		err := tx.QueryRow(ctx, `SELECT i.source FROM fusion_group_invocations i LEFT JOIN fusion_group_aliases a ON a.alias_group_id=i.group_id WHERE COALESCE(a.group_id,i.group_id)=$1 AND i.message_id=$2 AND i.owner_id=$3 AND i.provider=$4 AND i.installation_id=$5 ORDER BY i.id LIMIT 1`, g.ID, event.ReplyTo, event.SenderID, route.Provider, route.InstallationID).Scan(&raw)
		if err == nil {
			var source InvocationSource
			if json.Unmarshal(raw, &source) != nil {
				return "", ErrInvalid
			}
			if source.ExternalThreadID != source.ExternalMessageID || source.ReplyInThread {
				return source.ExternalThreadID, nil
			}
			return "", nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return "", err
		}
	}
	err := tx.QueryRow(ctx, `SELECT external_thread_id FROM fusion_group_topics WHERE id=$1`, g.TopicID).Scan(&thread)
	return thread, err
}
