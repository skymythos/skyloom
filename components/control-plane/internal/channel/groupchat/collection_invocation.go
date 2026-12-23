package groupchat

import (
	"context"
	"errors"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/jackc/pgx/v5"
)

// invokeCollected 仅追加由当前真人身份验证过的调用引用，不改写外部作者或固定输入话题。
func (s *Service) invokeCollected(ctx context.Context, p iam.Principal, id string, r IngressRequest) (SendResult, error) {
	if !validCollectedInvocation(r) {
		return SendResult{}, ErrInvalid
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return SendResult{}, err
	}
	defer rollback(ctx, tx)
	g, err := s.authorized(ctx, tx, p, id, true)
	if err != nil {
		return SendResult{}, err
	}
	var key, digest, topic string
	err = tx.QueryRow(ctx, `SELECT body_key,digest,topic_id FROM fusion_group_events WHERE group_id=$1 AND external_message_id=$2 AND source='im'`, id, r.ExternalMessageID).Scan(&key, &digest, &topic)
	if errors.Is(err, pgx.ErrNoRows) {
		return SendResult{}, ErrNotFound
	}
	if err != nil {
		return SendResult{}, err
	}
	g, err = s.selectTopic(ctx, tx, g, topic)
	if err != nil {
		return SendResult{}, err
	}
	event, err := s.readEvent(ctx, key, digest)
	if err != nil {
		return SendResult{}, err
	}
	if !collectedVisible(event, p, r, g.Membership.HistoryFrom) {
		return SendResult{}, ErrForbidden
	}
	event.TargetActorID = r.TargetActorID
	if err = enqueueInvocation(ctx, tx, g, event, r.Invocation); err != nil {
		return SendResult{}, err
	}
	return SendResult{Event: event, DeliveryState: "not_required", Replayed: true}, tx.Commit(ctx)
}

func collectedVisible(event gc.Event, p iam.Principal, r IngressRequest, history int64) bool {
	return event.Seq >= history && collectedInvoker(event, p, r)
}

func validCollectedInvocation(r IngressRequest) bool {
	if r.Invocation == nil || r.ExternalAuthor == nil {
		return false
	}
	return r.Invocation.SenderID == r.ExternalAuthor.Subject && r.Invocation.AppID == r.ExternalAuthor.AppID && r.Invocation.TenantID == r.ExternalAuthor.TenantID && r.TargetActorID != ""
}

func collectedInvoker(event gc.Event, p iam.Principal, r IngressRequest) bool {
	if event.Text != r.Text || event.Deleted || event.ActorID != "" {
		return false
	}
	if event.ExternalAuthor == nil {
		return event.SenderID == p.SubjectID
	}
	return sameExternalAuthor(*event.ExternalAuthor, *r.ExternalAuthor)
}
