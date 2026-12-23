package workspaceagent_test

import (
	"context"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

type evidenceInstructionResolver struct {
	read  func(context.Context, iam.Principal, string) error
	calls int
}

func (r *evidenceInstructionResolver) ResolveInstructions(ctx context.Context, p iam.Principal, ws string, _ workspaceagent.ConversationType) ([]workspaceagent.InstructionSource, error) {
	r.calls++
	if r.calls > 1 {
		return nil, errors.New("recursive source recall")
	}
	return nil, r.read(ctx, p, ws)
}

func TestConversationEvidenceDoesNotRecallItsOwnSource(t *testing.T) {
	service, _ := workspaceagent.New(chattest.NewMemoryRepository())
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "ws", UserID: "owner", Text: "remember", IdempotencyKey: "remember", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock})
	if err != nil {
		t.Fatal(err)
	}
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: service})
	resolver := &evidenceInstructionResolver{}
	resolver.read = func(ctx context.Context, p iam.Principal, ws string) error {
		detail, err := app.GetConversationEvidence(ctx, p, ws, accepted.Conversation.ID)
		if err == nil && (len(detail.Turns) != 1 || detail.Turns[0].Text != "remember" || detail.Conversation.UserID != p.SubjectID) {
			t.Fatal("source history was not preserved")
		}
		return err
	}
	(*app.InstructionsPtrForTest()) = resolver
	owner := iam.Principal{SubjectID: "owner", WorkspaceIDs: []string{"ws"}}
	if _, err = app.GetConversation(t.Context(), owner, "ws", accepted.Conversation.ID); err != nil || resolver.calls != 1 {
		t.Fatalf("source recall: calls=%d err=%v", resolver.calls, err)
	}
	for _, p := range []iam.Principal{{SubjectID: "other", WorkspaceIDs: []string{"ws"}}, {SubjectID: "owner"}} {
		if _, err = app.GetConversationEvidence(t.Context(), p, "ws", accepted.Conversation.ID); err == nil {
			t.Fatalf("foreign source accessible: %v", err)
		}
	}
}
