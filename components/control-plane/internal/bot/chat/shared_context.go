package workspaceagent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// 这是显式的无私人记忆上下文引用，不能当作个人记忆仓储中的快照。
const SharedContextSnapshotID = "shared-context-v1:no-private-memory"

func sharedContextDigest() string {
	sum := sha256.Sum256([]byte(SharedContextSnapshotID))
	return hex.EncodeToString(sum[:])
}

func (a *Application) turnContext(ctx context.Context, p identity.Principal, q SubmitTurnRequest, request AssembleContextRequest) (PersonalContext, error) {
	if _, shared := sharedGroupContext(ctx); shared {
		if err := validSharedGroupScope(ctx, p, q.WorkspaceID, q.ConversationID); err != nil {
			return PersonalContext{}, err
		}
		return PersonalContext{SnapshotID: SharedContextSnapshotID, SHA256: sharedContextDigest(), Paused: true}, nil
	}
	if a.IsSharedConversation != nil && q.ConversationID != "" {
		shared, err := a.IsSharedConversation(ctx, p, q.WorkspaceID, q.ConversationID)
		if err != nil {
			return PersonalContext{}, err
		}
		if shared {
			return PersonalContext{SnapshotID: SharedContextSnapshotID, SHA256: sharedContextDigest(), Paused: true}, nil
		}
	}
	return a.contexts.Assemble(ctx, request)
}

func (p *LocalRequestPreparer) contextSummary(ctx context.Context, principal identity.Principal, q AcceptRequest) (string, error) {
	_, shared := sharedGroupContext(ctx)
	if !shared && p.IsSharedConversation != nil {
		var err error
		shared, err = p.IsSharedConversation(ctx, principal, q.Conversation.WorkspaceID, q.Conversation.ID)
		if err != nil {
			return "", err
		}
	}
	if shared {
		if q.Turn.PersonalMemorySnapshotID != SharedContextSnapshotID || q.Turn.PersonalMemorySnapshotSHA256 != sharedContextDigest() {
			return "", ErrInvalid
		}
		return "", nil
	}
	if q.Turn.PersonalMemorySnapshotID == SharedContextSnapshotID {
		return "", ErrInvalid
	}
	snapshot, err := p.memory.GetSnapshot(ctx, principal, q.Turn.PersonalMemorySnapshotID)
	if err != nil || snapshot.SHA256 != q.Turn.PersonalMemorySnapshotSHA256 {
		return "", ErrInvalid
	}
	return snapshot.Summary, nil
}
