package groupchat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/jackc/pgx/v5"
)

// Context 在当前授权下物化固定 N 的有效修订；不可读正文返回 waiting_context。
func (s *Service) Context(ctx context.Context, p iam.Principal, r ReadRequest) (gc.Snapshot, error) {
	tx, e := s.db.Begin(ctx)
	if e != nil {
		return gc.Snapshot{}, e
	}
	defer rollback(ctx, tx)
	g, e := s.authorized(ctx, tx, p, r.GroupChatID, false)
	if e != nil {
		return gc.Snapshot{}, e
	}
	if e = s.syncLegacyHistory(ctx, tx, g.ID); e != nil {
		return gc.Snapshot{}, e
	}
	g, e = s.selectTopic(ctx, tx, g, r.TopicID)
	if e != nil {
		return gc.Snapshot{}, e
	}
	snap, e := s.snapshot(ctx, tx, g, r)
	if e != nil {
		return snap, e
	}
	return snap, tx.Commit(ctx)
}
func (s *Service) snapshot(ctx context.Context, tx pgx.Tx, g Group, r ReadRequest) (gc.Snapshot, error) {
	n := g.CommittedSeq
	if r.CutoffMessageID != "" {
		if err := tx.QueryRow(ctx, `SELECT seq FROM fusion_group_events WHERE group_id=$1 AND topic_id=$2 AND external_message_id=$3 ORDER BY seq LIMIT 1`, g.ID, g.TopicID, r.CutoffMessageID).Scan(&n); err != nil {
			return gc.Snapshot{}, err
		}
	}
	if r.CutoffSeq != nil {
		n = *r.CutoffSeq
	}
	if n < 0 || n > g.CommittedSeq || r.TopicID != g.TopicID || r.Generation != "" && r.Generation != g.Generation {
		return gc.Snapshot{}, ErrWaitingContext
	}
	snap := gc.Snapshot{GroupChatID: g.ID, TopicID: g.TopicID, Generation: g.Generation, AudienceRevision: g.AudienceRevision, ProjectionScope: scope(g), CutoffSeq: n, HistoryFrom: g.Membership.HistoryFrom, Messages: []gc.Event{}}
	// 分段扫描既限制单次取数，又核对正文完整性；不把预算截断伪装成摘要覆盖。
	effective := map[string]gc.Event{}
	for after := int64(0); after < n; {
		page, e := s.page(ctx, tx, g, ReadRequest{TopicID: g.TopicID, AfterSeq: after, Limit: 1000, CutoffSeq: &n})
		if e != nil {
			return snap, e
		}
		for _, event := range page.Events {
			effective[event.MessageID] = event
		}
		after = page.CoveredThrough
		if len(effective) > 10000 {
			return snap, ErrWaitingContext
		}
	}
	for _, event := range effective {
		snap.Messages = append(snap.Messages, event)
	}
	sort.Slice(snap.Messages, func(i, j int) bool { return snap.Messages[i].Seq < snap.Messages[j].Seq })
	if r.DiscussionOnly {
		messages := snap.Messages[:0]
		for _, event := range snap.Messages {
			if event.Source != "im" || event.ActorID != "" || strings.HasPrefix(strings.TrimSpace(event.Text), "/automation") {
				continue
			}
			messages = append(messages, event)
		}
		snap.Messages = messages
	}
	if !r.DiscussionOnly {
		if e := compactSnapshot(&snap); e != nil {
			return snap, e
		}
	}
	snap.Digest = gc.SnapshotDigest(snap)
	snap.SnapshotID = snap.Digest
	body, _ := json.Marshal(snap)
	if len(body) > 8<<20 {
		return snap, ErrWaitingContext
	}
	key := fmt.Sprintf("org/groupchats/%s/snapshots/%s", g.ID, snap.Digest)
	if e := s.putVerified(ctx, key, body); e != nil {
		return snap, e
	}
	_, e := tx.Exec(ctx, `INSERT INTO fusion_group_snapshots(id,group_id,audience_revision,history_from,cutoff_seq,object_key,digest) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, snap.SnapshotID, g.ID, g.AudienceRevision, g.Membership.HistoryFrom, n, key, gc.Digest(body))
	return snap, e
}

// RegisterConsumer 仅由已认证的运行实例注册入口调用，替换旧 generation 并清空 ACK。
// Prepare 不自动替换 generation，避免迟到旧实例请求夺回围栏。
func (s *Service) RegisterConsumer(ctx context.Context, p iam.Principal, groupID string, b gc.Binding, topicIDs ...string) error {
	if b.OwnerID != p.SubjectID || b.ConsumerID == "" || b.RuntimeGeneration == "" {
		return ErrForbidden
	}
	tx, e := s.db.Begin(ctx)
	if e != nil {
		return e
	}
	defer rollback(ctx, tx)
	g, e := s.authorized(ctx, tx, p, groupID, false)
	if e != nil {
		return e
	}
	if len(topicIDs) > 1 {
		return ErrInvalid
	}
	if len(topicIDs) == 1 {
		g, e = s.selectTopic(ctx, tx, g, topicIDs[0])
		if e != nil {
			return e
		}
	}
	_, e = tx.Exec(ctx, `INSERT INTO fusion_group_consumers(group_id,topic_id,owner_id,consumer_id,runtime_generation,audience_revision,snapshot_id) VALUES($1,$6,$2,$3,$4,$5,'') ON CONFLICT(topic_id,owner_id,consumer_id) DO UPDATE SET runtime_generation=excluded.runtime_generation,audience_revision=excluded.audience_revision,snapshot_id='',applied_seq=-1,ack_digest='' WHERE fusion_group_consumers.runtime_generation<>excluded.runtime_generation`, g.ID, p.SubjectID, b.ConsumerID, b.RuntimeGeneration, g.AudienceRevision, g.TopicID)
	if e != nil {
		return e
	}
	return tx.Commit(ctx)
}

// Prepare 冻结目标 N 并保存准备记录；返回不代表 Runner 已持久化或可执行。
func (s *Service) Prepare(ctx context.Context, p iam.Principal, r PrepareRequest) (gc.Snapshot, error) {
	if r.Binding.OwnerID != p.SubjectID {
		return gc.Snapshot{}, ErrForbidden
	}
	tx, e := s.db.Begin(ctx)
	if e != nil {
		return gc.Snapshot{}, e
	}
	defer rollback(ctx, tx)
	g, e := s.authorized(ctx, tx, p, r.GroupChatID, false)
	if e != nil {
		return gc.Snapshot{}, e
	}
	g, e = s.selectTopic(ctx, tx, g, r.TopicID)
	if e != nil {
		return gc.Snapshot{}, e
	}
	var generation string
	var appliedSeq, priorAudience int64
	e = tx.QueryRow(ctx, `SELECT runtime_generation,applied_seq,audience_revision FROM fusion_group_consumers WHERE topic_id=$1 AND owner_id=$2 AND consumer_id=$3`, g.TopicID, p.SubjectID, r.Binding.ConsumerID).Scan(&generation, &appliedSeq, &priorAudience)
	if errors.Is(e, pgx.ErrNoRows) {
		return gc.Snapshot{}, ErrWaitingContext
	}
	if e != nil {
		return gc.Snapshot{}, e
	}
	if generation != r.Binding.RuntimeGeneration {
		return gc.Snapshot{}, ErrConflict
	}
	snap, e := s.snapshot(ctx, tx, g, r.ReadRequest)
	if e != nil {
		return snap, e
	}
	if priorAudience == g.AudienceRevision && snap.CutoffSeq < appliedSeq {
		return gc.Snapshot{}, ErrConflict
	}
	_, e = tx.Exec(ctx, `UPDATE fusion_group_consumers SET audience_revision=$4,snapshot_id=$5,applied_seq=CASE WHEN audience_revision=$4 THEN applied_seq ELSE -1 END,ack_digest='' WHERE topic_id=$1 AND owner_id=$2 AND consumer_id=$3 AND snapshot_id<>$5`, g.TopicID, p.SubjectID, r.Binding.ConsumerID, g.AudienceRevision, snap.SnapshotID)
	if e != nil {
		return snap, e
	}
	return snap, tx.Commit(ctx)
}

// Ack 只能接收受管 Runner 回执；字段需完全匹配准备记录与当前授权。
func (s *Service) Ack(ctx context.Context, p iam.Principal, a gc.Ack) error {
	if a.OwnerID != p.SubjectID {
		return ErrForbidden
	}
	tx, e := s.db.Begin(ctx)
	if e != nil {
		return e
	}
	defer rollback(ctx, tx)
	g, e := s.authorized(ctx, tx, p, a.GroupChatID, false)
	if e != nil {
		return e
	}
	g, e = s.selectTopic(ctx, tx, g, a.TopicID)
	if e != nil {
		return e
	}
	if g.TopicID != a.TopicID || g.Generation != a.Generation || g.AudienceRevision != a.AudienceRevision {
		return ErrConflict
	}
	tag, e := tx.Exec(ctx, `UPDATE fusion_group_consumers c SET applied_seq=$7,ack_digest=$8 FROM fusion_group_snapshots s WHERE c.topic_id=$1 AND c.owner_id=$2 AND c.consumer_id=$3 AND c.runtime_generation=$4 AND c.audience_revision=$5 AND c.snapshot_id=$6 AND s.id=c.snapshot_id AND s.cutoff_seq=$7 AND s.id=$8 AND c.applied_seq<=$7`, g.TopicID, p.SubjectID, a.ConsumerID, a.RuntimeGeneration, a.AudienceRevision, a.SnapshotID, a.AppliedSeq, a.Digest)
	if e != nil {
		return e
	}
	if tag.RowsAffected() != 1 {
		return ErrConflict
	}
	return tx.Commit(ctx)
}

// Admit 在持久 ACK 后记录原 Turn 的冻结引用；同 Turn 改快照拒绝，重复调用不再次执行业务。
func (s *Service) Admit(ctx context.Context, p iam.Principal, turnID string, a gc.Ack) (gc.Snapshot, error) {
	if turnID == "" || a.OwnerID != p.SubjectID {
		return gc.Snapshot{}, ErrForbidden
	}
	tx, e := s.db.Begin(ctx)
	if e != nil {
		return gc.Snapshot{}, e
	}
	defer rollback(ctx, tx)
	g, e := s.authorized(ctx, tx, p, a.GroupChatID, false)
	if e != nil {
		return gc.Snapshot{}, e
	}
	g, e = s.selectTopic(ctx, tx, g, a.TopicID)
	if e != nil {
		return gc.Snapshot{}, e
	}
	if g.AudienceRevision != a.AudienceRevision || g.Generation != a.Generation || g.TopicID != a.TopicID {
		return gc.Snapshot{}, ErrWaitingContext
	}
	var key, d string
	e = tx.QueryRow(ctx, `SELECT s.object_key,s.digest FROM fusion_group_consumers c JOIN fusion_group_snapshots s ON s.id=c.snapshot_id WHERE c.topic_id=$1 AND c.owner_id=$2 AND c.consumer_id=$3 AND c.runtime_generation=$4 AND c.audience_revision=$5 AND c.snapshot_id=$6 AND c.applied_seq=$7 AND c.ack_digest=$8`, g.TopicID, p.SubjectID, a.ConsumerID, a.RuntimeGeneration, a.AudienceRevision, a.SnapshotID, a.AppliedSeq, a.Digest).Scan(&key, &d)
	if errors.Is(e, pgx.ErrNoRows) {
		return gc.Snapshot{}, ErrWaitingContext
	}
	if e != nil {
		return gc.Snapshot{}, e
	}
	b, e := s.bodies.Get(ctx, key, 64<<20)
	if e != nil || gc.Digest(b) != d {
		return gc.Snapshot{}, ErrWaitingContext
	}
	var snap gc.Snapshot
	if json.Unmarshal(b, &snap) != nil || gc.SnapshotDigest(snap) != snap.Digest {
		return snap, ErrWaitingContext
	}
	_, e = tx.Exec(ctx, `INSERT INTO fusion_group_admissions(owner_id,turn_id,group_id,snapshot_id) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, p.SubjectID, turnID, g.ID, a.SnapshotID)
	if e != nil {
		return snap, e
	}
	var prior string
	e = tx.QueryRow(ctx, `SELECT snapshot_id FROM fusion_group_admissions WHERE owner_id=$1 AND turn_id=$2`, p.SubjectID, turnID).Scan(&prior)
	if e != nil {
		return snap, e
	}
	if prior != a.SnapshotID {
		return snap, ErrConflict
	}
	return snap, tx.Commit(ctx)
}

func clampContextLimit(limit int) int {
	if limit <= 0 {
		return 64
	}
	return min(limit, 256)
}

func resolveAgentContextTopic(ctx context.Context, tx pgx.Tx, groupID, defaultTopicID, requestedTopicID, externalThreadID string) (string, string, int64, int64, error) {
	const byIDQuery = `SELECT t.id,t.generation,t.committed_seq,COALESCE(c.history_from,1) FROM fusion_group_topics t LEFT JOIN fusion_group_collection_topics c ON c.topic_id=t.id WHERE t.id=$1 AND t.group_id=$2`
	var topicID, generation string
	var committedSeq, topicHistoryFrom int64
	var err error
	switch {
	case requestedTopicID != "":
		err = tx.QueryRow(ctx, byIDQuery, requestedTopicID, groupID).Scan(&topicID, &generation, &committedSeq, &topicHistoryFrom)
	case externalThreadID != "":
		err = tx.QueryRow(ctx, `SELECT t.id,t.generation,t.committed_seq,COALESCE(c.history_from,1) FROM fusion_group_topics t LEFT JOIN fusion_group_collection_topics c ON c.topic_id=t.id WHERE t.group_id=$1 AND t.external_thread_id=$2`, groupID, externalThreadID).Scan(&topicID, &generation, &committedSeq, &topicHistoryFrom)
		if errors.Is(err, pgx.ErrNoRows) {
			err = tx.QueryRow(ctx, byIDQuery, defaultTopicID, groupID).Scan(&topicID, &generation, &committedSeq, &topicHistoryFrom)
		}
	default:
		err = tx.QueryRow(ctx, byIDQuery, defaultTopicID, groupID).Scan(&topicID, &generation, &committedSeq, &topicHistoryFrom)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", 0, 0, ErrNotFound
	}
	return topicID, generation, committedSeq, topicHistoryFrom, err
}

func (s *Service) loadAgentSnapshotMessages(ctx context.Context, tx pgx.Tx, groupID, topicID string, startAfter, committedSeq, historyFrom int64) ([]gc.Event, error) {
	rows, err := tx.Query(ctx, `SELECT body_key,digest,deleted FROM fusion_group_events WHERE group_id=$1 AND topic_id=$2 AND seq>$3 AND seq<=$4 AND seq>=$5 ORDER BY seq`, groupID, topicID, startAfter, committedSeq, historyFrom)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byMessage := make(map[string]gc.Event)
	for rows.Next() {
		var bodyKey, digest string
		var deleted bool
		if err = rows.Scan(&bodyKey, &digest, &deleted); err != nil {
			return nil, err
		}
		if deleted {
			continue
		}
		ev, rErr := s.readEvent(ctx, bodyKey, digest)
		if rErr != nil {
			return nil, rErr
		}
		if ev.Deleted {
			delete(byMessage, ev.MessageID)
			continue
		}
		byMessage[ev.MessageID] = ev
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	msgs := make([]gc.Event, 0, len(byMessage))
	for _, ev := range byMessage {
		msgs = append(msgs, ev)
	}
	sort.Slice(msgs, func(i, j int) bool { return msgs[i].Seq < msgs[j].Seq })
	return msgs, nil
}

func loadGroupDefaultTopicAndAudience(ctx context.Context, tx pgx.Tx, groupID string) (string, string, int64, error) {
	resolvedID, err := resolveCanonicalLiveGroup(ctx, tx, groupID)
	if err != nil {
		return "", "", 0, err
	}
	var defaultTopicID string
	var audienceRev int64
	err = tx.QueryRow(ctx, `SELECT topic_id,audience_revision FROM fusion_group_chats WHERE id=$1`, resolvedID).Scan(&defaultTopicID, &audienceRev)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", 0, ErrNotFound
	}
	return resolvedID, defaultTopicID, audienceRev, err
}

func (s *Service) ReadGroupContextForAgent(ctx context.Context, r AgentContextRequest) (gc.Snapshot, error) {
	groupID := strings.TrimSpace(r.GroupChatID)
	if groupID == "" || r.AfterSeq < 0 {
		return gc.Snapshot{}, ErrInvalid
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return gc.Snapshot{}, err
	}
	defer rollback(ctx, tx)
	groupID, defaultTopicID, audienceRev, err := loadGroupDefaultTopicAndAudience(ctx, tx, groupID)
	if err != nil {
		return gc.Snapshot{}, err
	}
	targetTopicID, generation, committedSeq, topicHistoryFrom, err := resolveAgentContextTopic(ctx, tx, groupID, defaultTopicID, strings.TrimSpace(r.TopicID), strings.TrimSpace(r.ExternalThreadID))
	if err != nil {
		return gc.Snapshot{}, err
	}
	historyFrom := max(r.AgentHistoryFrom, topicHistoryFrom, 1)
	startAfter := max(r.AfterSeq, committedSeq-int64(clampContextLimit(r.Limit)))
	snap := gc.Snapshot{
		GroupChatID: groupID, TopicID: targetTopicID, Generation: generation,
		AudienceRevision: audienceRev, CutoffSeq: committedSeq, HistoryFrom: historyFrom, Messages: []gc.Event{},
	}
	if committedSeq <= startAfter || committedSeq < historyFrom {
		return snap, tx.Commit(ctx)
	}
	snap.Messages, err = s.loadAgentSnapshotMessages(ctx, tx, groupID, targetTopicID, startAfter, committedSeq, historyFrom)
	if err != nil {
		return gc.Snapshot{}, err
	}
	return snap, tx.Commit(ctx)
}
