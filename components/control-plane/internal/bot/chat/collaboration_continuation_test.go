package workspaceagent_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type continuationRepository struct {
	workspaceagent.Repository
	batches []api.CollaborationBatch
	memory  *chattest.MemoryRepository
}

func (r *continuationRepository) PendingCollaboration(_ context.Context, _ string) ([]api.CollaborationBatch, error) {
	return append([]api.CollaborationBatch(nil), r.batches...), nil
}

// The real local Agent Conversation store consumes the batch atomically and
// projects its visible report as a system message while retaining Prompt in the
// Turn. Mirror that boundary here without using a Runner in this unit test.
func (r *continuationRepository) Accept(ctx context.Context, request workspaceagent.AcceptRequest) (workspaceagent.Acceptance, error) {
	batchID := workspaceagent.CollaborationContinuationBatchID(ctx)
	if batchID == "" {
		return r.Repository.Accept(ctx, request)
	}
	for _, batch := range r.batches {
		if batch.ID != batchID {
			continue
		}
		visible := request.Message
		visible.Role = "system"
		visible.Action = "collaboration_receipt"
		visible.Text = batch.MessageText()
		request.Turn.Text = batch.Prompt()
		// MemoryRepository intentionally enforces user messages. Accept through
		// that generic test double, then project the real local-store response.
		// This mirrors the Runner-side, authenticated system-message admission.
		request.Message.Role = "user"
		request.Message.Action = ""
		request.Message.Text = request.Turn.Text
		accepted, err := r.Repository.Accept(ctx, request)
		if err != nil || r.memory == nil {
			return accepted, err
		}
		r.memory.Mu.Lock()
		r.memory.Messages[visible.ID] = visible
		accepted.Message = visible
		accepted.Turn.Text = request.Turn.Text
		r.memory.Acceptances[chattest.AcceptanceKey(accepted.Job.WorkspaceID, accepted.Job.UserID, accepted.Job.IdempotencyKey)] = chattest.CloneAcceptance(accepted)
		r.memory.Mu.Unlock()
		return accepted, nil
	}
	return workspaceagent.Acceptance{}, workspaceagent.ErrNotFound
}

type continuationModels struct {
	locks int
	model modelconfig.FrozenModel
}

func (m *continuationModels) Lock(context.Context) (workspaceagent.ModelLock, error) {
	m.locks++
	return testModelLock, nil
}

func (m *continuationModels) Resolve(context.Context, workspaceagent.ModelLock) (modelconfig.FrozenModel, error) {
	return m.model, nil
}

func TestReconcileCollaborationContinuesIndependentBatchesThroughSubmitTurn(t *testing.T) {
	base := chattest.NewMemoryRepository()
	seed, err := workspaceagent.New(base)
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	first, err := seed.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		WorkspaceID: "workspace-a", UserID: principal.SubjectID, ConversationType: workspaceagent.ConversationTypeAgentSession, RuntimeID: "codex",
		Text: "协调交付", IdempotencyKey: "source", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256,
		Model: testModelLock, WorkMode: workspaceagent.WorkModePlan, SkillReferences: []workspaceagent.SkillReference{{CapabilityID: "skill-one", ReleaseVersion: "1.0.0"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := base.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "seed", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	lease, _, err = base.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Checkpoint: lease.Job.Checkpoint, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = base.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Complete, ExpectedRevision: lease.Turn.Revision, Checkpoint: lease.Job.Checkpoint, Event: workspaceagent.Event{Type: workspaceagent.EventTurnSucceeded}, AssistantMessage: &workspaceagent.Message{ID: "source-answer", Role: "assistant", Text: "已开始协调"}}); err != nil {
		t.Fatal(err)
	}

	repository := &continuationRepository{Repository: base, memory: base, batches: []api.CollaborationBatch{
		{ID: "denied", WorkspaceID: "workspace-denied", ConversationID: first.Conversation.ID, Receipts: []api.CollaborationReceipt{{ID: "receipt-denied"}}},
		{ID: "batch-one", WorkspaceID: "workspace-a", ConversationID: first.Conversation.ID, Receipts: []api.CollaborationReceipt{{ID: "receipt-one", Kind: "project_thread", SessionID: "thread-one", SourceTurnID: first.Turn.ID, Status: "ready", Text: "产物已完成，尚未验收。"}}},
	}}
	turns, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}})
	models := &continuationModels{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "new-secret", Model: testModelLock.ModelID}}
	application, _ := workspaceagent.NewApplication(turns, contexts, models)
	resolver := &skillSnapshotResolver{}
	_ = application.SetSkillReferenceResolver(resolver)

	err = application.ReconcileCollaboration(t.Context(), principal)
	if !errors.Is(err, workspaceagent.ErrForbidden) || errors.Is(err, workspaceagent.ErrConflict) || errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("ReconcileCollaboration() error = %v, want only isolated forbidden batch", err)
	}
	detail, detailErr := application.GetConversation(t.Context(), principal, "workspace-a", first.Conversation.ID)
	if detailErr != nil || len(detail.Turns) != 2 {
		t.Fatalf("continuation detail = %#v, error = %v", detail, detailErr)
	}
	continued := detail.Turns[1]
	acceptedContinuation, acceptanceErr := turns.FindAcceptance(t.Context(), principal.SubjectID, "workspace-a", "collaboration-batch-one", workspaceagent.ConversationTypeAgentSession)
	base.Mu.Lock()
	visible := base.Messages[acceptedContinuation.Message.ID]
	base.Mu.Unlock()
	if acceptanceErr != nil || continued.WorkMode != workspaceagent.WorkModePlan || acceptedContinuation.Turn.Text != repository.batches[1].Prompt() || len(continued.SkillReferences) != 1 || continued.SkillReferences[0].CapabilityID != "skill-one" || models.locks != 1 || resolver.calls != 1 || visible.Role != "system" || visible.Action != "collaboration_receipt" || visible.Text != repository.batches[1].MessageText() {
		t.Fatalf("continued turn = %#v, model locks=%d, skill resolves=%d", continued, models.locks, resolver.calls)
	}
	if !strings.Contains(acceptedContinuation.Turn.Text, "内部回执只供后台协调") || strings.Contains(visible.Text, "JSON 数据") || !strings.Contains(visible.Text, "执行完成，尚未验收") {
		t.Fatal("Thread短摘要、真实状态或自动续轮汇报合同丢失")
	}
	if err = application.ReconcileCollaboration(t.Context(), principal); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("idempotent reconciliation error = %v", err)
	}
	detail, detailErr = application.GetConversation(t.Context(), principal, "workspace-a", first.Conversation.ID)
	if detailErr != nil || len(detail.Turns) != 2 || models.locks != 1 {
		t.Fatalf("duplicate batch created a turn: detail=%#v error=%v locks=%d", detail, detailErr, models.locks)
	}
}

func TestReconcileCollaborationNeverContinuesAnEmptyPreparedConversation(t *testing.T) {
	base := chattest.NewMemoryRepository()
	prepared, err := base.PrepareConversation(t.Context(), workspaceagent.Conversation{ID: "prepared", UserID: "user-a", WorkspaceID: "workspace-a", Type: workspaceagent.ConversationTypeAgentSession, Title: "新会话", RuntimeID: "codex", ActionMode: workspaceagent.ActionModeAutomatic, ActionModeRevision: 1, AgentBotID: "assistant", AgentBotRevision: 1, EnvironmentGeneration: 7, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	repository := &continuationRepository{Repository: base, memory: base, batches: []api.CollaborationBatch{{ID: "batch-empty", WorkspaceID: prepared.WorkspaceID, ConversationID: prepared.ID, Receipts: []api.CollaborationReceipt{{ID: "receipt-empty", Status: "ready", Text: "成员结果"}}}}}
	turns, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}})
	models := &continuationModels{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "new-secret", Model: testModelLock.ModelID}}
	application, _ := workspaceagent.NewApplication(turns, contexts, models)
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}

	err = application.ReconcileCollaboration(t.Context(), principal)
	if !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("empty preparation continuation error=%v", err)
	}
	detail, detailErr := application.GetConversation(t.Context(), principal, prepared.WorkspaceID, prepared.ID)
	if detailErr != nil || len(detail.Messages) != 0 || len(detail.Turns) != 0 || len(detail.Events) != 0 || models.locks != 0 {
		t.Fatalf("empty preparation was continued: detail=%#v err=%v modelLocks=%d", detail, detailErr, models.locks)
	}
}
