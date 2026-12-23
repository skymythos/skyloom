package workspaceagent_test

import (
	"context"
	"errors"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	"testing"
)

type pausedReplayRepository struct {
	*chattest.MemoryRepository
	read   chan struct{}
	resume chan struct{}
}

func (r *pausedReplayRepository) FindAcceptance(ctx context.Context, workspace, user, key string, kind workspaceagent.ConversationType) (workspaceagent.Acceptance, error) {
	accepted, err := r.MemoryRepository.FindAcceptance(ctx, workspace, user, key, kind)
	if key == "concurrent-answer" && errors.Is(err, workspaceagent.ErrNotFound) {
		close(r.read)
		<-r.resume
	}
	return accepted, err
}

// 后到请求先读到不存在，先到请求随后提交；恢复时引用变化必须冲突，同引用应重放。
func TestQuestionResponseConcurrentReplayChecksReference(t *testing.T) {
	for _, same := range []bool{true, false} {
		t.Run(map[bool]string{true: "same-reference", false: "changed-reference"}[same], func(t *testing.T) {
			app, _, repo, principal := questionApplication(t)
			source := seedCompletedQuestion(t, app, repo, principal, "race-reference")
			response := &workspaceagent.QuestionResponse{TurnID: source.Turn.ID, QuestionID: "question-race-reference", Action: workspaceagent.QuestionResponseDecline}
			winning := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", ConversationID: source.Conversation.ID, IdempotencyKey: "concurrent-answer", QuestionResponse: response, ReferencedMessageID: source.Message.ID}
			losing := winning
			if !same {
				losing.ReferencedMessageID = "assistant-race-reference"
			}
			paused := &pausedReplayRepository{MemoryRepository: repo, read: make(chan struct{}), resume: make(chan struct{})}
			service, err := workspaceagent.New(paused)
			if err != nil {
				t.Fatal(err)
			}
			other := *app
			(*other.TurnsPtrForTest()) = service
			type outcome struct {
				accepted workspaceagent.Acceptance
				err      error
			}
			result := make(chan outcome, 1)
			go func() {
				accepted, err := other.SubmitTurn(t.Context(), principal, losing)
				result <- outcome{accepted, err}
			}()
			<-paused.read
			accepted, err := app.SubmitTurn(t.Context(), principal, winning)
			close(paused.resume)
			if err != nil {
				t.Fatal(err)
			}
			got := <-result
			if same && (got.err != nil || got.accepted.Turn.ID != accepted.Turn.ID) {
				t.Fatalf("same request: %+v %v", got.accepted, got.err)
			}
			if !same && !errors.Is(got.err, workspaceagent.ErrIdempotencyConflict) {
				t.Fatalf("changed reference error = %v", got.err)
			}
		})
	}
}
