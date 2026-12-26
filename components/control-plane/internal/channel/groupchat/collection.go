package groupchat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// CollectRequest 只由当前已验签、已围栏、通过群治理的安装构造，不暴露给浏览器。
type CollectRequest struct {
	Attachments                               []gc.Attachment
	UnsupportedContent                        bool
	GroupCoverage                             string
	Channel                                   Channel
	Author                                    gc.ExternalAuthor
	ExternalMessageID, ExternalThreadID, Text string
}

// Collect 记录全员发言，不恢复 Fusion 身份、不创建成员或执行任务。
// 接收权限由可信适配器校验；读取与执行仍需要自己的 Fusion Principal。
func (s *Service) Collect(ctx context.Context, r CollectRequest) (SendResult, error) {
	if strings.TrimSpace(r.Text) == "" && len(r.Attachments) > 0 {
		r.Text = synthesizeCollectedAttachmentText(r.Attachments)
	}
	if !validCollection(r) {
		return SendResult{}, ErrInvalid
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return SendResult{}, err
	}
	defer rollback(ctx, tx)
	id, err := ensureCollectionChannel(ctx, tx, r.Channel)
	if err != nil {
		return SendResult{}, err
	}
	if _, err = tx.Exec(ctx, `SELECT id FROM fusion_group_chats WHERE id=$1 FOR UPDATE`, id); err != nil {
		return SendResult{}, err
	}
	if err = requireLiveGroup(ctx, tx, id); err != nil {
		return SendResult{}, err
	}
	prior, found, err := s.collectedReplay(ctx, tx, id, r)
	if err != nil {
		return SendResult{}, err
	}
	if found {
		return prior, tx.Commit(ctx)
	}
	topic, err := collectionTopic(ctx, tx, id, r.ExternalThreadID)
	if err != nil {
		return SendResult{}, err
	}
	event := gc.Event{GroupCoverage: r.GroupCoverage, Attachments: r.Attachments, UnsupportedContent: r.UnsupportedContent, ExternalAuthor: &r.Author, MessageID: uuid.NewString(), Seq: topic.CommittedSeq + 1, Revision: 1, Source: "im", Text: r.Text, Digest: gc.Digest([]byte(r.Text))}
	if err = s.insertCollected(ctx, tx, id, topic, event, r.ExternalMessageID); err != nil {
		return SendResult{}, err
	}
	return SendResult{Event: event, DeliveryState: "not_required"}, tx.Commit(ctx)
}

func validCollection(r CollectRequest) bool {
	if !validCollectionAttachments(r) {
		return false
	}
	if slices.Contains([]string{r.Channel.NamespaceID, r.Channel.InstallationID, r.Channel.ExternalGroupID, r.Author.TenantID, r.Author.AppID, r.Author.Subject, r.ExternalMessageID}, "") {
		return false
	}
	return imgateway.SupportsGroupCollection(r.Channel.Provider) && r.Author.Provider == r.Channel.Provider && len(r.ExternalMessageID) <= 500 && len(r.ExternalThreadID) <= 500 && len(r.Text) <= 64<<10 && strings.TrimSpace(r.Text) != ""
}

func truncateChannelGroupName(raw string) string {
	trimmed := strings.TrimSpace(raw)
	runes := []rune(trimmed)
	if len(runes) > 200 {
		return strings.TrimSpace(string(runes[:200]))
	}
	return trimmed
}

func channelGroupNames(c Channel) (string, string) {
	placeholder := "IM 群 " + c.ExternalGroupID
	if name := truncateChannelGroupName(c.ChatName); name != "" {
		return placeholder, name
	}
	return placeholder, placeholder
}

func upgradePlaceholderGroupName(ctx context.Context, tx pgx.Tx, groupID string, c Channel) error {
	name := truncateChannelGroupName(c.ChatName)
	if name == "" {
		return nil
	}
	placeholder := "IM 群 " + c.ExternalGroupID
	_, err := tx.Exec(ctx, `UPDATE fusion_group_chats SET name=$2 WHERE id=$1 AND (name='' OR name=$3)`, groupID, name, placeholder)
	return err
}

func ensureCollectionChannel(ctx context.Context, tx pgx.Tx, c Channel) (string, error) {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, channelIdentity(c)); err != nil {
		return "", err
	}
	var id string
	err := tx.QueryRow(ctx, `SELECT group_id FROM fusion_group_channels WHERE provider=$1 AND installation_id=$2 AND external_group_id=$3 AND (namespace_id=$4 OR namespace_id='')`, c.Provider, c.InstallationID, c.ExternalGroupID, c.NamespaceID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, `SELECT group_id FROM fusion_group_channel_identities WHERE namespace_id=$1 AND provider=$2 AND external_group_id=$3`, c.NamespaceID, c.Provider, c.ExternalGroupID).Scan(&id)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		id = stableChannelGroupID(c)
		if err = requireLiveGroup(ctx, tx, id); err != nil {
			return "", err
		}
		_, initialName := channelGroupNames(c)
		topic := uuid.NewSHA1(uuid.NameSpaceURL, []byte(id+":default")).String()
		_, err = tx.Exec(ctx, `INSERT INTO fusion_group_chats(id,topic_id,name,owner_id,create_key,create_digest) VALUES($1,$2,$3,'',$4,$5)`, id, topic, initialName, "channel:"+channelIdentity(c), channelIdentity(c))
		if err == nil {
			_, err = tx.Exec(ctx, `INSERT INTO fusion_group_topics(id,group_id,external_thread_id,generation) VALUES($1,$2,'',$3)`, topic, id, uuid.NewString())
		}
	}
	if err != nil {
		return "", err
	}
	if err = upgradePlaceholderGroupName(ctx, tx, id, c); err != nil {
		return "", err
	}
	return id, registerChannel(ctx, tx, id, c)
}

func collectionTopic(ctx context.Context, tx pgx.Tx, group, thread string) (Topic, error) {
	tag, err := tx.Exec(ctx, `INSERT INTO fusion_group_topics(id,group_id,external_thread_id,generation) VALUES($1,$2,$3,$4) ON CONFLICT(group_id,external_thread_id) DO NOTHING`, uuid.NewString(), group, thread, uuid.NewString())
	if err != nil {
		return Topic{}, err
	}
	if tag.RowsAffected() == 1 {
		_, err = tx.Exec(ctx, `INSERT INTO fusion_group_member_history(topic_id,user_id,history_from) SELECT t.id,m.user_id,1 FROM fusion_group_topics t JOIN fusion_group_members m ON m.group_id=t.group_id WHERE t.group_id=$1 AND t.external_thread_id=$2 ON CONFLICT DO NOTHING`, group, thread)
		if err != nil {
			return Topic{}, err
		}
	}
	var topic Topic
	err = tx.QueryRow(ctx, `SELECT id,group_id,external_thread_id,generation,committed_seq FROM fusion_group_topics WHERE group_id=$1 AND external_thread_id=$2 FOR UPDATE`, group, thread).Scan(&topic.ID, &topic.GroupChatID, &topic.ExternalThreadID, &topic.Generation, &topic.CommittedSeq)
	if err != nil {
		return topic, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO fusion_group_collection_topics(topic_id,history_from) VALUES($1,$2) ON CONFLICT DO NOTHING`, topic.ID, topic.CommittedSeq+1)
	return topic, err
}

func (s *Service) collectedReplay(ctx context.Context, tx pgx.Tx, group string, r CollectRequest) (SendResult, bool, error) {
	var key, digest string
	err := tx.QueryRow(ctx, `SELECT body_key,digest FROM fusion_group_events WHERE group_id=$1 AND external_message_id=$2 AND source='im'`, group, r.ExternalMessageID).Scan(&key, &digest)
	if errors.Is(err, pgx.ErrNoRows) {
		return SendResult{}, false, nil
	}
	if err != nil {
		return SendResult{}, false, err
	}
	event, err := s.readEvent(ctx, key, digest)
	if err != nil {
		return SendResult{}, false, err
	}
	if event.ActorID != "" || event.Deleted || event.Text != r.Text {
		return SendResult{}, false, ErrConflict
	}
	if len(event.Attachments) != len(r.Attachments) || len(r.Attachments) > 0 && hash(event.Attachments) != hash(r.Attachments) {
		return SendResult{}, false, ErrConflict
	}
	// 相同应用必须是原作者；跨应用 message_id 由供应商保证稳定，不能用不同 open_id 判为不同原文。
	if a := event.ExternalAuthor; a != nil && !sameExternalAuthor(*a, r.Author) {
		return SendResult{}, false, ErrConflict
	}
	return SendResult{Event: event, DeliveryState: "not_required", Replayed: true}, true, nil
}

func sameExternalAuthor(a, b gc.ExternalAuthor) bool {
	return a.Provider == b.Provider && a.TenantID == b.TenantID && (a.AppID != b.AppID || a.Subject == b.Subject)
}

func (s *Service) insertCollected(ctx context.Context, tx pgx.Tx, group string, topic Topic, event gc.Event, external string) error {
	raw, err := json.Marshal(event)
	if err != nil {
		return err
	}
	digest := gc.Digest(raw)
	key := fmt.Sprintf("org/groupchats/%s/events/%s", group, digest)
	if err = s.putVerified(ctx, key, raw); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO fusion_group_events(group_id,topic_id,seq,message_id,revision,sender_id,actor_id,target_actor_id,reply_to,source,deleted,body_key,digest,request_key,request_digest,delivery_state,external_message_id) VALUES($1,$2,$3,$4,1,'','','','','im',false,$5,$6,$7,$6,'not_required',$8)`, group, topic.ID, event.Seq, event.MessageID, key, digest, hash([]string{"im", hash([]string{group, external})}), external)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE fusion_group_topics SET committed_seq=$2 WHERE id=$1`, topic.ID, event.Seq)
	return err
}

func synthesizeCollectedAttachmentText(attachments []gc.Attachment) string {
	labels := make([]string, 0, len(attachments))
	for _, a := range attachments {
		name := strings.TrimSpace(a.Name)
		if name == "" {
			name = strings.TrimSpace(a.Kind)
		}
		if name == "" {
			name = "attachment"
		}
		labels = append(labels, name)
	}
	return "[群附件: " + strings.Join(labels, ", ") + "]"
}

type recalledEventRow struct {
	topicID string
	seq     int64
	bodyKey string
	digest  string
}

func resolveRecalledGroupID(ctx context.Context, tx pgx.Tx, c Channel) (string, bool, error) {
	var groupID string
	err := pgx.ErrNoRows
	if c.InstallationID != "" {
		err = tx.QueryRow(ctx, `SELECT group_id FROM fusion_group_channels WHERE provider=$1 AND installation_id=$2 AND external_group_id=$3 AND ($4='' OR namespace_id=$4 OR namespace_id='')`, c.Provider, c.InstallationID, c.ExternalGroupID, c.NamespaceID).Scan(&groupID)
	}
	if errors.Is(err, pgx.ErrNoRows) && c.NamespaceID != "" {
		err = tx.QueryRow(ctx, `SELECT group_id FROM fusion_group_channel_identities WHERE namespace_id=$1 AND provider=$2 AND external_group_id=$3`, c.NamespaceID, c.Provider, c.ExternalGroupID).Scan(&groupID)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return groupID, true, nil
}

func loadRecalledTargets(ctx context.Context, tx pgx.Tx, groupID, externalMessageID string) ([]recalledEventRow, error) {
	rows, err := tx.Query(ctx, `SELECT topic_id,seq,body_key,digest FROM fusion_group_events WHERE group_id=$1 AND external_message_id=$2 AND NOT deleted`, groupID, externalMessageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var targets []recalledEventRow
	for rows.Next() {
		var row recalledEventRow
		if err = rows.Scan(&row.topicID, &row.seq, &row.bodyKey, &row.digest); err != nil {
			return nil, err
		}
		targets = append(targets, row)
	}
	return targets, rows.Err()
}

func (s *Service) tombstoneRecalledEvent(ctx context.Context, tx pgx.Tx, groupID string, row recalledEventRow) error {
	ev, readErr := s.readEvent(ctx, row.bodyKey, row.digest)
	if readErr != nil {
		_, err := tx.Exec(ctx, `UPDATE fusion_group_events SET deleted=true WHERE topic_id=$1 AND seq=$2`, row.topicID, row.seq)
		return err
	}
	ev.Deleted = true
	ev.Text = ""
	ev.Attachments = nil
	ev.Digest = gc.Digest([]byte(""))
	raw, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	newDigest := gc.Digest(raw)
	newKey := fmt.Sprintf("org/groupchats/%s/events/%s", groupID, newDigest)
	if err = s.putVerified(ctx, newKey, raw); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE fusion_group_events SET deleted=true,body_key=$3,digest=$4 WHERE topic_id=$1 AND seq=$2`, row.topicID, row.seq, newKey, newDigest)
	return err
}

func (s *Service) MarkExternalMessageRecalled(ctx context.Context, c Channel, externalMessageID string) (bool, error) {
	externalMessageID = strings.TrimSpace(externalMessageID)
	if externalMessageID == "" || c.Provider == "" || c.ExternalGroupID == "" {
		return false, ErrInvalid
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer rollback(ctx, tx)
	groupID, found, err := resolveRecalledGroupID(ctx, tx, c)
	if err != nil {
		return false, err
	}
	if !found {
		return false, tx.Commit(ctx)
	}
	recalled, err := s.lockAndTombstoneRecalledTargets(ctx, tx, groupID, externalMessageID)
	if err != nil {
		return false, err
	}
	return recalled, tx.Commit(ctx)
}

func (s *Service) lockAndTombstoneRecalledTargets(ctx context.Context, tx pgx.Tx, groupID, externalMessageID string) (bool, error) {
	if _, err := tx.Exec(ctx, `SELECT id FROM fusion_group_chats WHERE id=$1 FOR UPDATE`, groupID); err != nil {
		return false, err
	}
	if err := requireLiveGroup(ctx, tx, groupID); err != nil {
		return false, err
	}
	targets, err := loadRecalledTargets(ctx, tx, groupID, externalMessageID)
	if err != nil {
		return false, err
	}
	for _, row := range targets {
		if err = s.tombstoneRecalledEvent(ctx, tx, groupID, row); err != nil {
			return false, err
		}
	}
	return len(targets) > 0, nil
}

func validAgentMessageBounds(agentKind, text, idem, extMsgID, extThreadID string) bool {
	if (agentKind != "managed_agent" && agentKind != "platform_bot") || text == "" || len(text) > 64<<10 {
		return false
	}
	return idem != "" && len(idem) <= 500 && len(extMsgID) <= 500 && len(extThreadID) <= 500
}

func normalizeAgentMessageInput(r AgentGroupMessageRequest) (string, string, string, string, string, error) {
	text := strings.TrimSpace(r.Text)
	groupID := strings.TrimSpace(r.GroupChatID)
	agentID := strings.TrimSpace(r.AgentID)
	agentKind := strings.TrimSpace(r.AgentKind)
	idem := strings.TrimSpace(r.IdempotencyKey)
	if idem == "" {
		idem = strings.TrimSpace(r.ExternalMessageID)
	}
	if groupID == "" || agentID == "" || !validAgentMessageBounds(agentKind, text, idem, r.ExternalMessageID, r.ExternalThreadID) {
		return "", "", "", "", "", ErrInvalid
	}
	reqKey := hash([]string{"agent_resident", groupID, agentKind, agentID, idem})
	return groupID, agentKind, agentID, text, reqKey, nil
}

func (s *Service) findReplayedAgentMessage(ctx context.Context, tx pgx.Tx, groupID, reqKey string) (SendResult, MemorySource, bool, error) {
	var existingTopicID, existingKey, existingDigest string
	err := tx.QueryRow(ctx, `SELECT topic_id,body_key,digest FROM fusion_group_events WHERE group_id=$1 AND request_key=$2`, groupID, reqKey).Scan(&existingTopicID, &existingKey, &existingDigest)
	if errors.Is(err, pgx.ErrNoRows) {
		return SendResult{}, MemorySource{}, false, nil
	}
	if err != nil {
		return SendResult{}, MemorySource{}, false, err
	}
	ev, rErr := s.readEvent(ctx, existingKey, existingDigest)
	if rErr != nil {
		return SendResult{}, MemorySource{}, false, rErr
	}
	src := MemorySource{MessageID: ev.MessageID, TopicID: existingTopicID, Revision: ev.Revision, Seq: ev.Seq, Digest: ev.Digest}
	return SendResult{Event: ev, DeliveryState: "delivered", Replayed: true}, src, true, nil
}

func (s *Service) RecordAgentGroupMessage(ctx context.Context, r AgentGroupMessageRequest) (SendResult, MemorySource, error) {
	groupID, agentKind, agentID, text, reqKey, err := normalizeAgentMessageInput(r)
	if err != nil {
		return SendResult{}, MemorySource{}, err
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return SendResult{}, MemorySource{}, err
	}
	defer rollback(ctx, tx)
	if _, err = tx.Exec(ctx, `SELECT id FROM fusion_group_chats WHERE id=$1 FOR UPDATE`, groupID); err != nil {
		return SendResult{}, MemorySource{}, err
	}
	if err = requireLiveGroup(ctx, tx, groupID); err != nil {
		return SendResult{}, MemorySource{}, err
	}
	replayed, src, found, err := s.findReplayedAgentMessage(ctx, tx, groupID, reqKey)
	if err != nil || found {
		if err != nil {
			return SendResult{}, MemorySource{}, err
		}
		return replayed, src, tx.Commit(ctx)
	}
	return s.appendAgentMessageTx(ctx, tx, groupID, agentKind, agentID, text, reqKey, r)
}

func (s *Service) appendAgentMessageTx(ctx context.Context, tx pgx.Tx, groupID, agentKind, agentID, text, reqKey string, r AgentGroupMessageRequest) (SendResult, MemorySource, error) {
	topic, err := collectionTopic(ctx, tx, groupID, strings.TrimSpace(r.ExternalThreadID))
	if err != nil {
		return SendResult{}, MemorySource{}, err
	}
	ev := gc.Event{
		MessageID: uuid.NewString(),
		Seq:       topic.CommittedSeq + 1,
		Revision:  1,
		ActorID:   agentID,
		Source:    "agent",
		Text:      text,
		Digest:    gc.Digest([]byte(text)),
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return SendResult{}, MemorySource{}, err
	}
	bodyDigest := gc.Digest(raw)
	bodyKey := fmt.Sprintf("org/groupchats/%s/events/%s", groupID, bodyDigest)
	if err = s.putVerified(ctx, bodyKey, raw); err != nil {
		return SendResult{}, MemorySource{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO fusion_group_events(group_id,topic_id,seq,message_id,revision,sender_id,actor_id,target_actor_id,reply_to,source,deleted,body_key,digest,request_key,request_digest,delivery_state,external_message_id,author_kind,author_agent_id) VALUES($1,$2,$3,$4,1,'',$5,'','','agent',false,$6,$7,$8,$7,'delivered',$9,$10,$5)`,
		groupID, topic.ID, ev.Seq, ev.MessageID, agentID, bodyKey, bodyDigest, reqKey, strings.TrimSpace(r.ExternalMessageID), agentKind)
	if err != nil {
		return SendResult{}, MemorySource{}, err
	}
	if _, err = tx.Exec(ctx, `UPDATE fusion_group_topics SET committed_seq=$2 WHERE id=$1`, topic.ID, ev.Seq); err != nil {
		return SendResult{}, MemorySource{}, err
	}
	src := MemorySource{MessageID: ev.MessageID, TopicID: topic.ID, Revision: ev.Revision, Seq: ev.Seq, Digest: ev.Digest}
	return SendResult{Event: ev, DeliveryState: "delivered"}, src, tx.Commit(ctx)
}
