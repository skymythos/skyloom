package groupchat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const legacySchema = `
CREATE TABLE IF NOT EXISTS fusion_group_aliases (
 alias_group_id text PRIMARY KEY REFERENCES fusion_group_chats(id),
 group_id text NOT NULL REFERENCES fusion_group_chats(id), canonical_audience_revision bigint NOT NULL, CHECK(alias_group_id<>group_id)
);
CREATE TABLE IF NOT EXISTS fusion_group_topic_aliases (
 alias_topic_id text PRIMARY KEY REFERENCES fusion_group_topics(id),
 topic_id text NOT NULL REFERENCES fusion_group_topics(id)
);
CREATE TABLE IF NOT EXISTS fusion_group_legacy_events (
 origin_topic_id text NOT NULL,origin_seq bigint NOT NULL,topic_id text NOT NULL,seq bigint NOT NULL,
 PRIMARY KEY(origin_topic_id,origin_seq),
 FOREIGN KEY(origin_topic_id,origin_seq) REFERENCES fusion_group_events(topic_id,seq),
 FOREIGN KEY(topic_id,seq) REFERENCES fusion_group_events(topic_id,seq)
);`

type legacyChannelIdentity struct{ namespace, provider, chat string }

// ConsolidateLegacyChannels 恢复旧安装独占群的组织身份。只整合组织已由可信入站证明、
// 创建者和完整可见成员集合完全一致的群；旧日志、快照、执行与未知发送回执始终保留。
// 不凭名称/正文猜测身份，也不把一个群的权限并入另一个群。
func (s *Service) ConsolidateLegacyChannels(ctx context.Context) error {
	_, err := s.db.Exec(ctx, `UPDATE fusion_group_channels c SET namespace_id=f.org FROM (
 SELECT i.group_id,min(i.source->>'OrganizationID') org FROM fusion_group_invocations i
 JOIN fusion_group_channels c ON c.group_id=i.group_id AND c.provider=i.provider AND c.installation_id=i.installation_id
 WHERE c.provider IN ('feishu','lark') AND i.source->>'OrganizationID'<>''
 AND i.source->>'ExternalGroupID'=c.external_group_id
 GROUP BY i.group_id HAVING count(DISTINCT i.source->>'OrganizationID')=1
 ) f WHERE c.group_id=f.group_id AND c.namespace_id=''`)
	if err != nil {
		return err
	}
	rows, err := s.db.Query(ctx, `SELECT DISTINCT namespace_id,provider,external_group_id FROM fusion_group_channels WHERE namespace_id<>'' AND provider IN ('feishu','lark') ORDER BY namespace_id,provider,external_group_id`)
	if err != nil {
		return err
	}
	var identities []legacyChannelIdentity
	for rows.Next() {
		var key legacyChannelIdentity
		if err = rows.Scan(&key.namespace, &key.provider, &key.chat); err != nil {
			rows.Close()
			return err
		}
		identities = append(identities, key)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	for _, key := range identities {
		if err = s.consolidateIdentity(ctx, key); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) consolidateIdentity(ctx context.Context, key legacyChannelIdentity) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollback(ctx, tx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, channelIdentity(Channel{NamespaceID: key.namespace, Provider: key.provider, ExternalGroupID: key.chat})); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT DISTINCT c.group_id,(c.installation_id LIKE 'installation:%') root FROM fusion_group_channels c WHERE c.namespace_id=$1 AND c.provider=$2 AND c.external_group_id=$3 ORDER BY root DESC,c.group_id`, key.namespace, key.provider, key.chat)
	if err != nil {
		return err
	}
	var ids []string
	seen := map[string]bool{}
	for rows.Next() {
		var id string
		var root bool
		if err = rows.Scan(&id, &root); err != nil {
			rows.Close()
			return err
		}
		if !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	if len(ids) == 0 {
		return tx.Commit(ctx)
	}
	canonical := ids[0]
	err = tx.QueryRow(ctx, `SELECT group_id FROM fusion_group_channel_identities WHERE namespace_id=$1 AND provider=$2 AND external_group_id=$3`, key.namespace, key.provider, key.chat).Scan(&canonical)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	// 固定顺序锁住群，整合期间撤权与入站写入不能穿过授权边界。
	locked, err := tx.Query(ctx, `SELECT id FROM fusion_group_chats WHERE id=ANY($1) ORDER BY id FOR UPDATE`, ids)
	if err != nil {
		return err
	}
	for locked.Next() {
	}
	locked.Close()
	if err = locked.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		if id == canonical {
			continue
		}
		// 记忆保留原群及来源话题身份；尚未实现来源迁移时，阻止隐藏已有记忆的旧群。
		var safe bool
		err = tx.QueryRow(ctx, `SELECT
 (SELECT owner_id FROM fusion_group_chats WHERE id=$1)=(SELECT owner_id FROM fusion_group_chats WHERE id=$2)
 AND NOT EXISTS(SELECT 1 FROM (
 (SELECT user_id,workspace_id,can_read,can_write,history_from FROM fusion_group_members WHERE group_id=$1 EXCEPT SELECT user_id,workspace_id,can_read,can_write,history_from FROM fusion_group_members WHERE group_id=$2)
 UNION ALL
 (SELECT user_id,workspace_id,can_read,can_write,history_from FROM fusion_group_members WHERE group_id=$2 EXCEPT SELECT user_id,workspace_id,can_read,can_write,history_from FROM fusion_group_members WHERE group_id=$1)) d)
 AND NOT EXISTS(SELECT 1 FROM fusion_group_memory_refs WHERE group_id=$2)
 AND NOT EXISTS(SELECT 1 FROM fusion_group_members WHERE group_id IN ($1,$2) AND history_from<>1)
 AND NOT EXISTS(SELECT 1 FROM fusion_group_member_history h JOIN fusion_group_topics t ON t.id=h.topic_id WHERE t.group_id IN ($1,$2) AND h.history_from<>1)`, canonical, id).Scan(&safe)
		if err != nil {
			return err
		}
		if !safe {
			continue
		}
		if _, err = tx.Exec(ctx, `INSERT INTO fusion_group_aliases(alias_group_id,group_id,canonical_audience_revision) SELECT $1,$2,audience_revision FROM fusion_group_chats WHERE id=$2 ON CONFLICT DO NOTHING`, id, canonical); err != nil {
			return err
		}
		if err = s.linkLegacyTopics(ctx, tx, id, canonical); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE fusion_group_channels SET group_id=$2 WHERE group_id=$1`, id, canonical); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(ctx, `INSERT INTO fusion_group_channel_identities(namespace_id,provider,external_group_id,group_id) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, key.namespace, key.provider, key.chat, canonical); err != nil {
		return err
	}
	// @ 消息已有供应商ID审计，其余旧消息保持原记录，不根据相似正文删除历史。
	if _, err = tx.Exec(ctx, `UPDATE fusion_group_events e SET external_message_id=i.source->>'ExternalMessageID' FROM fusion_group_invocations i WHERE e.topic_id=i.topic_id AND e.seq=i.seq AND e.external_message_id=''`); err != nil {
		return err
	}
	if err = s.syncLegacyHistory(ctx, tx, canonical); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Service) linkLegacyTopics(ctx context.Context, tx pgx.Tx, origin, canonical string) error {
	rows, err := tx.Query(ctx, `SELECT id,external_thread_id FROM fusion_group_topics WHERE group_id=$1 ORDER BY id`, origin)
	if err != nil {
		return err
	}
	type topic struct{ id, thread string }
	var topics []topic
	for rows.Next() {
		var t topic
		if err = rows.Scan(&t.id, &t.thread); err != nil {
			rows.Close()
			return err
		}
		topics = append(topics, t)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	for _, old := range topics {
		id := uuid.NewString()
		if _, err = tx.Exec(ctx, `INSERT INTO fusion_group_topics(id,group_id,external_thread_id,generation) VALUES($1,$2,$3,$4) ON CONFLICT(group_id,external_thread_id) DO NOTHING`, id, canonical, old.thread, uuid.NewString()); err != nil {
			return err
		}
		if err = tx.QueryRow(ctx, `SELECT id FROM fusion_group_topics WHERE group_id=$1 AND external_thread_id=$2`, canonical, old.thread).Scan(&id); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO fusion_group_topic_aliases(alias_topic_id,topic_id) VALUES($1,$2) ON CONFLICT DO NOTHING`, old.id, id); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO fusion_group_member_history(topic_id,user_id,history_from) SELECT $1,user_id,history_from FROM fusion_group_members WHERE group_id=$2 ON CONFLICT DO NOTHING`, id, canonical); err != nil {
			return err
		}
	}
	return nil
}

// syncLegacyHistory 在 canonical 群行锁下补齐原日志。升级须以 Recreate 停止旧控制面；
// 复制没有新的outbox，绝不重发已发或结果未知的外部消息。
func (s *Service) syncLegacyHistory(ctx context.Context, tx pgx.Tx, groupID string) error {
	rows, err := tx.Query(ctx, `SELECT e.topic_id,e.seq,a.topic_id,e.body_key,e.digest,e.request_digest,e.delivery_state,e.external_message_id,e.created_at
 FROM fusion_group_topic_aliases a JOIN fusion_group_topics t ON t.id=a.topic_id
 JOIN fusion_group_events e ON e.topic_id=a.alias_topic_id
 WHERE t.group_id=$1 AND NOT EXISTS(SELECT 1 FROM fusion_group_legacy_events m WHERE m.origin_topic_id=e.topic_id AND m.origin_seq=e.seq)
 ORDER BY e.created_at,e.topic_id,e.seq`, groupID)
	if err != nil {
		return err
	}
	type record struct {
		originTopic, topic, body, digest, requestDigest, state, external string
		originSeq                                                        int64
		created                                                          time.Time
	}
	var pending []record
	for rows.Next() {
		var r record
		if err = rows.Scan(&r.originTopic, &r.originSeq, &r.topic, &r.body, &r.digest, &r.requestDigest, &r.state, &r.external, &r.created); err != nil {
			rows.Close()
			return err
		}
		pending = append(pending, r)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	for _, r := range pending {
		event, e := s.readEvent(ctx, r.body, r.digest)
		if e != nil {
			return e
		}
		if event.Source == "im" && r.external != "" {
			var exists bool
			if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM fusion_group_events WHERE group_id=$1 AND source='im' AND external_message_id=$2)`, groupID, r.external).Scan(&exists); err != nil {
				return err
			}
			if exists {
				r.external = ""
			}
		}
		if err = tx.QueryRow(ctx, `SELECT committed_seq+1 FROM fusion_group_topics WHERE id=$1 FOR UPDATE`, r.topic).Scan(&event.Seq); err != nil {
			return err
		}
		body, _ := json.Marshal(event)
		digest := gc.Digest(body)
		key := fmt.Sprintf("org/groupchats/%s/events/%s", groupID, digest)
		if err = s.putVerified(ctx, key, body); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO fusion_group_events(group_id,topic_id,seq,message_id,revision,sender_id,actor_id,target_actor_id,reply_to,source,deleted,body_key,digest,request_key,request_digest,delivery_state,external_message_id,created_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)`, groupID, r.topic, event.Seq, event.MessageID, event.Revision, event.SenderID, event.ActorID, event.TargetActorID, event.ReplyTo, event.Source, event.Deleted, key, digest, hash([]any{"legacy", r.originTopic, r.originSeq}), r.requestDigest, r.state, r.external, r.created); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO fusion_group_legacy_events(origin_topic_id,origin_seq,topic_id,seq) VALUES($1,$2,$3,$4)`, r.originTopic, r.originSeq, r.topic, event.Seq); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE fusion_group_topics SET committed_seq=$2 WHERE id=$1`, r.topic, event.Seq); err != nil {
			return err
		}
	}
	return nil
}

// canonicalAgentRequest 延续旧执行的公开输出。历史重复回执仍比较原请求摘要；
// 新输出经过 canonical 当前权限，原快照/Turn不被改写成另一次执行。
func (s *Service) canonicalAgentRequest(ctx context.Context, p iam.Principal, r SendAgentRequest) (SendAgentRequest, *SendResult, error) {
	var groupID, topicID string
	err := s.db.QueryRow(ctx, `SELECT a.group_id,t.topic_id FROM fusion_group_aliases a JOIN fusion_group_topic_aliases t ON t.alias_topic_id=$2 WHERE a.alias_group_id=$1`, r.GroupChatID, r.TopicID).Scan(&groupID, &topicID)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, nil, nil
	}
	if err != nil {
		return r, nil, err
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return r, nil, err
	}
	defer rollback(ctx, tx)
	if _, err = s.authorized(ctx, tx, p, r.GroupChatID, true); err != nil {
		return r, nil, err
	}
	if _, err = s.authorized(ctx, tx, p, groupID, true); err != nil {
		return r, nil, err
	}
	if err = s.syncLegacyHistory(ctx, tx, groupID); err != nil {
		return r, nil, err
	}
	var body, digest, prior, state string
	err = tx.QueryRow(ctx, `SELECT target.body_key,target.digest,origin.request_digest,COALESCE(o.state,origin.delivery_state) FROM fusion_group_events origin
 JOIN fusion_group_legacy_events m ON m.origin_topic_id=origin.topic_id AND m.origin_seq=origin.seq
 JOIN fusion_group_events target ON target.topic_id=m.topic_id AND target.seq=m.seq
 LEFT JOIN fusion_group_outbox o ON o.topic_id=origin.topic_id AND o.seq=origin.seq
 WHERE origin.group_id=$1 AND origin.request_key=$2`, r.GroupChatID, hash([]string{"agent", p.SubjectID, r.IdempotencyKey})).Scan(&body, &digest, &prior, &state)
	if err == nil {
		event, e := s.readEvent(ctx, body, digest)
		if e != nil {
			return r, nil, e
		}
		expected := sendRequestDigest(p.SubjectID, r.EmployeeID, r.SendRequest, "", 0, false)
		if prior != expected && !matchesLegacySend(prior, p.SubjectID, r.EmployeeID, r.SendRequest, "", 0, false, event) {
			return r, nil, ErrConflict
		}
		if e = tx.Commit(ctx); e != nil {
			return r, nil, e
		}
		return r, &SendResult{Event: event, DeliveryState: state, Replayed: true}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return r, nil, err
	}
	r.GroupChatID, r.TopicID = groupID, topicID
	if err = tx.Commit(ctx); err != nil {
		return r, nil, err
	}
	return r, nil, nil
}

// CanonicalGroupID 只恢复内部稳定群身份，不提供读取权或执行权。
func (s *Service) CanonicalGroupID(ctx context.Context, id string) (string, error) {
	var canonical string
	err := s.db.QueryRow(ctx, `SELECT COALESCE(a.group_id,g.id) FROM fusion_group_chats g LEFT JOIN fusion_group_aliases a ON a.alias_group_id=g.id WHERE g.id=$1`, id).Scan(&canonical)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return canonical, err
}
