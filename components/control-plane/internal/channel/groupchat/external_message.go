package groupchat

import (
	"context"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

// ExternalMessage 读取原消息自身，不把父群整段历史复制进子话题；仍核对父话题可见水位。
func (s *Service) ExternalMessage(ctx context.Context, p iam.Principal, groupID, externalID string) (gc.Event, string, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return gc.Event{}, "", err
	}
	defer rollback(ctx, tx)
	group, err := s.authorized(ctx, tx, p, groupID, false)
	if err != nil {
		return gc.Event{}, "", err
	}
	var key, digest, topic string
	var seq int64
	err = tx.QueryRow(ctx, `SELECT body_key,digest,topic_id,seq FROM fusion_group_events WHERE group_id=$1 AND external_message_id=$2 AND source='im' ORDER BY seq LIMIT 1`, groupID, externalID).Scan(&key, &digest, &topic, &seq)
	if err != nil {
		return gc.Event{}, "", err
	}
	parent, err := s.selectTopic(ctx, tx, group, topic)
	if err != nil {
		return gc.Event{}, "", err
	}
	if seq < parent.Membership.HistoryFrom {
		return gc.Event{}, "", ErrForbidden
	}
	event, err := s.readEvent(ctx, key, digest)
	if err != nil {
		return event, "", err
	}
	return event, topic, tx.Commit(ctx)
}
