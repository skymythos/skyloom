package workspaceagent_test

import (
	"context"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

type skillSnapshotResolver struct{ calls int }

func (r *skillSnapshotResolver) ResolveChatSkills(_ context.Context, _ identity.Principal, _ string, refs []workspaceagent.SkillReference) ([]workspaceagent.SkillReference, error) {
	r.calls++
	return []workspaceagent.SkillReference{{CapabilityID: refs[0].CapabilityID, ReleaseVersion: refs[0].ReleaseVersion, Name: "冻结技能", Content: "原始版本正文"}}, nil
}
func TestChatSkillAcceptanceFreezesReferenceAndRetriedQueueEdit(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	memory := &fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}}
	contexts, _ := workspaceagent.NewContextAssembler(memory)
	app, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "test", Model: testModelLock.ModelID}})
	resolver := &skillSnapshotResolver{}
	_ = app.SetSkillReferenceResolver(resolver)
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	q := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "请审查", IdempotencyKey: "skill-request", SkillReferences: []workspaceagent.SkillReference{{CapabilityID: "skill-one", ReleaseVersion: "1.0.0"}}}
	first, err := app.SubmitTurn(t.Context(), principal, q)
	if err != nil {
		t.Fatal(err)
	}
	if first.Message.SkillReferences[0].Content != "原始版本正文" {
		t.Fatal("not frozen")
	}
	if _, err = app.EditQueuedMessage(t.Context(), principal, workspaceagent.EditQueuedMessageRequest{WorkspaceID: "workspace-a", ConversationID: first.Conversation.ID, TurnID: first.Turn.ID, Text: "只审查接口", ExpectedRevision: first.Turn.Revision}); err != nil {
		t.Fatal(err)
	}
	retry, err := app.SubmitTurn(t.Context(), principal, q)
	if err != nil || retry.Turn.ID != first.Turn.ID || resolver.calls != 1 {
		t.Fatalf("retry %+v %v calls=%d", retry, err, resolver.calls)
	}
	detail, err := app.GetConversation(t.Context(), principal, "workspace-a", first.Conversation.ID)
	if err != nil || len(detail.Messages) != 0 || len(detail.Turns) != 1 || detail.Turns[0].Text != "只审查接口" || retry.Message.SkillReferences[0].Content != "原始版本正文" {
		t.Fatalf("edit lost snapshot %+v %v", detail, err)
	}
	q.SkillReferences[0].ReleaseVersion = "2.0.0"
	if _, err = app.SubmitTurn(t.Context(), principal, q); !errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
		t.Fatalf("changed release %v", err)
	}
}
