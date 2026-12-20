package collaboration_test

import (
	"context"
	"errors"
	collaboration "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"testing"
)

type automaticTargetFixture struct{ target collaboration.ExecutionTarget }

func (f *automaticTargetFixture) ResolveExecutionTarget(context.Context, identity.Principal, string, string) (collaboration.ExecutionTarget, error) {
	return f.target, nil
}

func TestAutomaticTargetRechecksConfirmedMemberAndOriginalMachine(t *testing.T) {
	s, p, asset := newManagedExecutionTestService(t)
	f := &automaticTargetFixture{collaboration.ExecutionTarget{Kind: collaboration.ExecutionTargetCloud, OwnerID: p.SubjectID, EnvironmentID: "original", Generation: 3}}
	collaboration.SetExecutionTargets(s, f)
	collaboration.SetValidateExecutionBinding(s, func(ctx context.Context, _ identity.Principal, _ string, _ collaboration.ExecutionBinding) error {
		if target, ok := collaboration.PinnedExecutionTarget(ctx); ok && target != f.target {
			t.Fatal("binding validated at another target")
		}
		return nil
	})
	rec, err := s.RecommendByUser(t.Context(), p, collaboration.RecommendRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AssetID: asset, Reason: "review", IdempotencyKey: "automatic"})
	if err != nil {
		t.Fatal(err)
	}
	_, member, err := s.Decide(t.Context(), p, collaboration.DecisionRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", RecommendationID: rec.ID, Decision: collaboration.RecommendationConfirmed, ExpectedRevision: 1, ExecutionBinding: &collaboration.ExecutionBinding{RuntimeID: "codex", GatewayID: "gateway", Model: "model"}})
	if err != nil {
		t.Fatal(err)
	}
	member.ExecutionTarget = &f.target
	member.Revision++
	saved, err := collaboration.GetRepository(s).UpdateSession(t.Context(), *member, member.Revision-1, collaboration.Event{})
	if err != nil {
		t.Fatal(err)
	}
	if _, target, err := s.AutomaticTarget(t.Context(), p, "workspace-a", "conversation-a", saved.ID); err != nil || target != f.target {
		t.Fatalf("target: %+v %v", target, err)
	}
	f.target.Generation++
	if _, _, err := s.AutomaticTarget(t.Context(), p, "workspace-a", "conversation-a", saved.ID); !errors.Is(err, collaboration.ErrConflict) {
		t.Fatalf("retargeted old member: %v", err)
	}
	f.target.Generation--
	p.SubjectID = "another-owner"
	if _, _, err := s.AutomaticTarget(t.Context(), p, "workspace-a", "conversation-a", saved.ID); !errors.Is(err, collaboration.ErrForbidden) {
		t.Fatalf("borrowed another owner: %v", err)
	}
}
