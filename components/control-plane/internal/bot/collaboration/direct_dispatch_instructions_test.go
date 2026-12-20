package collaboration_test

import (
	"context"
	"testing"
	"time"

	collaboration "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type directInstructionPreview struct {
	snapshot *api.InstructionSnapshot
	calls    int
}

func (preview *directInstructionPreview) PreviewInstructions(_ context.Context, principal identity.Principal, workspaceID, conversationID, projectID string) (*api.InstructionSnapshot, error) {
	preview.calls++
	if principal.SubjectID != "user-a" || workspaceID != "workspace-a" || conversationID != "conversation-a" || projectID != "" {
		return nil, collaboration.ErrForbidden
	}
	return preview.snapshot, nil
}

func TestDirectDispatchFreezesOnlyMemberReadableInstructionSources(t *testing.T) {
	service, principal, assetID := newManagedExecutionTestService(t)
	repository := &directRepositoryStub{Repository: collaboration.GetRepository(service), values: map[string]api.DirectDispatchReceipt{}, digests: map[string]string{}}
	collaboration.SetRepository(service, repository)
	collaboration.SetValidateExecutionBinding(service, func(context.Context, identity.Principal, string, collaboration.ExecutionBinding) error { return nil })
	collaboration.SetInvoker(service, &fakeInvoker{value: collaboration.InvokeOutput{Status: collaboration.SessionReady, Text: "完成"}})
	preview := &directInstructionPreview{snapshot: &api.InstructionSnapshot{CapturedAt: time.Now().UTC(), Sources: []api.InstructionSource{
		{Kind: "personal", ID: "user-a", Version: "1", Content: "旧个人规则", Enabled: true},
		{Kind: "project", ID: "project-a", Version: "3", Content: "旧项目规则", Enabled: true},
		{Kind: "system_skill", ID: "skill-a", Content: "requires system_skill_read__v1", Enabled: true, Files: []api.InstructionFile{{Path: "SKILL.md", Content: []byte("secret")}}},
	}}}
	collaboration.SetDirectInstructions(service, preview)
	recommendation, err := service.RecommendByUser(t.Context(), principal, collaboration.RecommendRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AssetID: assetID, ReleaseVersion: "1.0.0", Reason: "prepare", IdempotencyKey: "prepare-direct-rules"})
	if err != nil {
		t.Fatal(err)
	}
	_, session, err := service.Decide(t.Context(), principal, collaboration.DecisionRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", RecommendationID: recommendation.ID, Decision: collaboration.RecommendationConfirmed, ExpectedRevision: 1, ExecutionBinding: &collaboration.ExecutionBinding{RuntimeID: "codex", GatewayID: "gateway", Model: "model"}})
	if err != nil {
		t.Fatal(err)
	}
	request := collaboration.DirectDispatchRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AgentAssetID: assetID, ReleaseVersion: "1.0.0", SessionID: session.ID, Instruction: "检查合同", IdempotencyKey: "direct-rules"}
	if _, err = service.DispatchDirect(t.Context(), principal, request); err != nil {
		t.Fatal(err)
	}
	if len(repository.dispatches) != 1 || repository.dispatches[0].Instructions == nil || len(repository.dispatches[0].Instructions.Sources) != 2 {
		t.Fatalf("direct instruction sources = %+v", repository.dispatches)
	}
	preview.snapshot.Sources[0].Content = "新个人规则"
	if _, err = service.DispatchDirect(t.Context(), principal, request); err != nil {
		t.Fatal(err)
	}
	if len(repository.dispatches) != 1 || repository.dispatches[0].Instructions.Sources[0].Content != "旧个人规则" {
		t.Fatalf("replay replaced frozen snapshot: %+v", repository.dispatches)
	}
}
