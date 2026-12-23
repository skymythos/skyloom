package groupchat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ClaimedDelivery 是一次已围栏的外部发送，检查点正文仍只保存于对象存储。
type ClaimedDelivery struct {
	Delivery
	Token      string
	Checkpoint json.RawMessage
}

// ClaimDelivery 在当前 Principal 授权后将 pending 变为 unknown，再允许网络副作用。
// 并发只有一名发送者取得 token；崩溃或超时保留 unknown，不自行重发。
func (s *Service) ClaimDelivery(ctx context.Context, p iam.Principal, groupID string, seq int64, topicIDs ...string) (ClaimedDelivery, error) {
	topicID, topicErr := s.deliveryTopic(ctx, groupID, topicIDs)
	if topicErr != nil {
		return ClaimedDelivery{}, topicErr
	}
	tx, e := s.db.Begin(ctx)
	if e != nil {
		return ClaimedDelivery{}, e
	}
	defer rollback(ctx, tx)
	g, e := s.authorized(ctx, tx, p, groupID, false)
	if e != nil {
		return ClaimedDelivery{}, e
	}
	g, e = s.selectTopic(ctx, tx, g, topicID)
	if e != nil {
		return ClaimedDelivery{}, e
	}
	var d ClaimedDelivery
	var key, digest, sender string
	d.GroupChatID = g.ID
	d.TopicID = g.TopicID
	d.Seq = seq
	e = tx.QueryRow(ctx, `SELECT e.sender_id,e.body_key,e.digest,o.provider,o.installation_id,o.external_group_id,o.external_thread_id FROM fusion_group_events e JOIN fusion_group_topics t ON t.id=e.topic_id JOIN fusion_group_outbox o ON o.topic_id=e.topic_id AND o.seq=e.seq WHERE e.topic_id=$1 AND e.seq=$2`, g.TopicID, seq).Scan(&sender, &key, &digest, &d.Channel.Provider, &d.Channel.InstallationID, &d.Channel.ExternalGroupID, &d.ExternalThreadID)
	if e != nil {
		return d, e
	}
	if sender != p.SubjectID || seq < g.Membership.HistoryFrom {
		return d, ErrForbidden
	}
	d.Token = uuid.NewString()
	tag, e := tx.Exec(ctx, `UPDATE fusion_group_outbox SET state='unknown',claim_token=$3 WHERE topic_id=$1 AND seq=$2 AND state='pending'`, g.TopicID, seq, d.Token)
	if e != nil {
		return d, e
	}
	if tag.RowsAffected() != 1 {
		return d, ErrConflict
	}
	d.Event, e = s.readEvent(ctx, key, digest)
	if e != nil {
		return d, e
	}
	d.DeliveryID = fmt.Sprintf("groupchat:%s:%s:%d", g.ID, g.TopicID, seq)
	d.State = "unknown"
	// 修订继续更新原外部卡片；已知完整检查点才复用，不据时间/正文猜测消息身份。
	if d.Event.Revision > 1 {
		var checkpointKey, checkpointDigest string
		e = tx.QueryRow(ctx, `SELECT o.checkpoint_key,o.checkpoint_digest FROM fusion_group_outbox o JOIN fusion_group_events e ON e.topic_id=o.topic_id AND e.seq=o.seq WHERE o.topic_id=$1 AND e.message_id=$2 AND e.seq<$3 AND o.state='delivered' AND o.checkpoint_key<>'' ORDER BY e.seq DESC LIMIT 1`, g.TopicID, d.Event.MessageID, seq).Scan(&checkpointKey, &checkpointDigest)
		if errors.Is(e, pgx.ErrNoRows) {
			return d, ErrWaitingContext
		}
		if e != nil {
			return d, e
		}
		d.Checkpoint, e = s.bodies.Get(ctx, checkpointKey, 256<<10)
		if e != nil || gc.Digest(d.Checkpoint) != checkpointDigest {
			return d, ErrWaitingContext
		}
	}
	_, e = tx.Exec(ctx, `UPDATE fusion_group_events SET delivery_state='unknown' WHERE topic_id=$1 AND seq=$2`, g.TopicID, seq)
	if e != nil {
		return d, e
	}
	return d, tx.Commit(ctx)
}

// SaveDeliveryCheckpoint 由 SDK 在副作用前后回调；lease token 不符则阻止继续发送。
func (s *Service) SaveDeliveryCheckpoint(ctx context.Context, groupID string, seq int64, token string, checkpoint json.RawMessage, providerID string, topicIDs ...string) error {
	return s.saveDeliveryCheckpoint(ctx, groupID, seq, token, checkpoint, providerID, "", topicIDs...)
}

// SaveDeliveryReceipt 单独记录供应商受理回执，不把它当成可更新外部消息的位置。
func (s *Service) SaveDeliveryReceipt(ctx context.Context, groupID string, seq int64, token string, checkpoint json.RawMessage, providerID, receiptID string, topicIDs ...string) error {
	if len(receiptID) > 512 {
		return ErrInvalid
	}
	return s.saveDeliveryCheckpoint(ctx, groupID, seq, token, checkpoint, providerID, receiptID, topicIDs...)
}

func (s *Service) saveDeliveryCheckpoint(ctx context.Context, groupID string, seq int64, token string, checkpoint json.RawMessage, providerID, receiptID string, topicIDs ...string) error {
	topicID, topicErr := s.deliveryTopic(ctx, groupID, topicIDs)
	if topicErr != nil {
		return topicErr
	}
	if token == "" || !json.Valid(checkpoint) || len(checkpoint) > 256<<10 {
		return ErrInvalid
	}
	key := fmt.Sprintf("org/groupchats/%s/delivery/%s", groupID, gc.Digest(checkpoint))
	if e := s.putVerified(ctx, key, checkpoint); e != nil {
		return e
	}
	tag, e := s.db.Exec(ctx, `UPDATE fusion_group_outbox SET checkpoint_key=$4,checkpoint_digest=$5,provider_message_id=CASE WHEN $6<>'' THEN $6 ELSE provider_message_id END,delivery_receipt_id=CASE WHEN $7<>'' AND provider IN ('wecom','dingtalk') THEN $7 ELSE delivery_receipt_id END WHERE topic_id=$1 AND seq=$2 AND claim_token=$3 AND state='unknown'`, topicID, seq, token, key, gc.Digest(checkpoint), providerID, receiptID)
	if e != nil {
		return e
	}
	if tag.RowsAffected() != 1 {
		return ErrConflict
	}
	return nil
}

// CompleteDelivery 仅在 SDK 成功且检查点已持久记录真实消息位置或受理回执后确认投递。
func (s *Service) CompleteDelivery(ctx context.Context, groupID string, seq int64, token string, topicIDs ...string) error {
	topicID, topicErr := s.deliveryTopic(ctx, groupID, topicIDs)
	if topicErr != nil {
		return topicErr
	}
	tx, e := s.db.Begin(ctx)
	if e != nil {
		return e
	}
	defer rollback(ctx, tx)
	tag, e := tx.Exec(ctx, `UPDATE fusion_group_outbox SET state='delivered' WHERE topic_id=$1 AND seq=$2 AND claim_token=$3 AND state='unknown' AND checkpoint_key<>'' AND (provider_message_id<>'' OR (provider IN ('wecom','dingtalk') AND delivery_receipt_id<>''))`, topicID, seq, token)
	if e != nil {
		return e
	}
	if tag.RowsAffected() != 1 {
		return ErrConflict
	}
	_, e = tx.Exec(ctx, `UPDATE fusion_group_events SET delivery_state='delivered' WHERE topic_id=$1 AND seq=$2`, topicID, seq)
	if e != nil {
		return e
	}
	return tx.Commit(ctx)
}

// MarkDeliveryAttempt 轮转尚未发送的瞬态失败项；不修改pending/unknown事实或发送token。
func (s *Service) MarkDeliveryAttempt(ctx context.Context, groupID, topicID string, seq int64) error {
	_, err := s.db.Exec(ctx, `UPDATE fusion_group_outbox SET last_attempt_at=clock_timestamp() WHERE group_id=$1 AND topic_id=$2 AND seq=$3 AND state='pending'`, groupID, topicID, seq)
	return err
}
