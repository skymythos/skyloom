package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type historicalGroupContextRepo struct {
	*profileRepo
	conversationID, messageID, version, digest string
	err                                        error
}

func (r historicalGroupContextRepo) GroupShareRef(context.Context, string) (string, string, string, string, error) {
	return r.conversationID, r.messageID, r.version, r.digest, r.err
}

func TestHistoricalGroupContextReadsVerifiedMessage(t *testing.T) {
	t.Parallel()
	version, text := "selected@2026-10-01T00:00:00Z", "选中的结论"
	sum := sha256.Sum256([]byte(version + "\n" + text))
	store := historicalGroupContextRepo{profileRepo: &profileRepo{contextText: "旧正文", contextDigest: "old"}, conversationID: "group", messageID: "snapshot", version: version, digest: hex.EncodeToString(sum[:])}
	contextStart := time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC)
	detail := workspaceagent.ConversationDetail{
		Conversation: workspaceagent.Conversation{ID: "group", UserID: "owner", WorkspaceID: "ws", ContextStartAt: &contextStart},
		Messages:     []workspaceagent.Message{{ID: "snapshot", ConversationID: "group", Role: "assistant", Action: "share_snapshot", Text: text, CreatedAt: contextStart.Add(-time.Hour)}},
	}
	conversations := &imWebConversationCatalog{details: map[string]workspaceagent.ConversationDetail{"group": detail}}
	owner := func(_ context.Context, user, ws string) (identity.Principal, error) {
		if user != "owner" || ws != "ws" {
			return identity.Principal{}, collaborationrun.ErrForbidden
		}
		return identity.Principal{SubjectID: user, WorkspaceIDs: []string{ws}}, nil
	}
	execution := roleAutoExecution{repo: store, conversations: conversations, owner: owner}
	root := collaborationrun.Root{ID: "old-root", OwnerUserID: "owner", WorkspaceID: "ws"}
	got, digest, err := execution.groupContext(t.Context(), root)
	if err != nil || got != text || digest != store.digest {
		t.Fatalf("verified context = %q %q %v", got, digest, err)
	}

	tampered := detail
	tampered.Messages = append([]workspaceagent.Message(nil), detail.Messages...)
	tampered.Messages[0].Text = "被替换的正文"
	conversations.details["group"] = tampered
	if _, _, err := execution.groupContext(t.Context(), root); !errors.Is(err, collaborationrun.ErrExecutionUnverifiable) {
		t.Fatalf("changed digest accepted: %v", err)
	}
	conversations.details["group"] = detail
	wrongAction := detail
	wrongAction.Messages = append([]workspaceagent.Message(nil), detail.Messages...)
	wrongAction.Messages[0].Action = "collaboration_receipt"
	conversations.details["group"] = wrongAction
	if _, _, err := execution.groupContext(t.Context(), root); !errors.Is(err, collaborationrun.ErrExecutionUnverifiable) {
		t.Fatalf("non-snapshot message accepted: %v", err)
	}
	conversations.details["group"] = detail
	foreign := detail
	foreign.Conversation.UserID = "other"
	conversations.details["group"] = foreign
	if _, _, err := execution.groupContext(t.Context(), root); !errors.Is(err, collaborationrun.ErrExecutionUnverifiable) {
		t.Fatalf("foreign conversation accepted: %v", err)
	}
	conversations.details["group"] = detail
	if _, _, err := execution.groupContext(t.Context(), collaborationrun.Root{ID: root.ID, OwnerUserID: "other", WorkspaceID: "ws"}); !errors.Is(err, collaborationrun.ErrForbidden) {
		t.Fatalf("foreign owner accepted: %v", err)
	}
	delete(conversations.details, "group")
	if _, _, err := execution.groupContext(t.Context(), root); !errors.Is(err, collaborationrun.ErrNotFound) {
		t.Fatalf("missing conversation accepted: %v", err)
	}
	conversations.details["group"] = detail
	store.messageID = "missing"
	execution.repo = store
	if _, _, err := execution.groupContext(t.Context(), root); !errors.Is(err, collaborationrun.ErrExecutionUnverifiable) {
		t.Fatalf("missing snapshot accepted: %v", err)
	}
	store.messageID = "snapshot"
	store.err = errors.New("database unavailable")
	execution.repo = store
	if _, _, err := execution.groupContext(t.Context(), root); !errors.Is(err, store.err) {
		t.Fatalf("database error hidden: %v", err)
	}

	store.messageID = ""
	store.err = nil
	execution.repo = store
	got, digest, err = execution.groupContext(t.Context(), root)
	if err != nil || got != "旧正文" || digest != "old" {
		t.Fatalf("legacy context fallback = %q %q %v", got, digest, err)
	}
}
