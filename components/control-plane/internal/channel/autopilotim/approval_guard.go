package autopilotim

import (
	"context"
	"slices"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func (b *Bridge) checkTextApprovalAuthority(ctx context.Context, conn autopilot.IMConnection, sess autopilot.Session, existingCard *cardRecord, ev imgateway.InboundEvent, actor string) bool {
	if existingCard != nil {
		existingCard.mu.Lock()
		originOpenID := strings.TrimSpace(existingCard.OriginOpenID)
		existingCard.mu.Unlock()
		if originOpenID != "" && strings.TrimSpace(ev.SenderExternalID) != originOpenID {
			return false
		}
	}
	originActor := b.resolvePersistedApprovalOriginActor(ctx, conn.WorkspaceID, sess)
	if originActor != "" && strings.TrimSpace(actor) != originActor {
		return false
	}
	return true
}

func (b *Bridge) resolvePersistedApprovalOriginActor(ctx context.Context, workspaceID string, sess autopilot.Session) string {
	if b != nil && b.service != nil && b.service.Store != nil {
		if actor := latestUserMessageActor(ctx, b.service.Store, workspaceID, sess.ID); actor != "" {
			return actor
		}
	}
	return firstNonEmpty(strings.TrimSpace(sess.CallerID), strings.TrimSpace(sess.CreatedBy))
}

func latestUserMessageActor(ctx context.Context, store autopilot.Store, workspaceID, sessionID string) string {
	events, err := store.ListEvents(ctx, workspaceID, sessionID)
	if err != nil {
		return ""
	}
	for _, ev := range slices.Backward(events) {
		if ev.Kind == "user.message" && strings.TrimSpace(ev.ActorID) != "" {
			return strings.TrimSpace(ev.ActorID)
		}
	}
	return ""
}
