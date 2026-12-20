package application

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	conversationtest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/conversationtest"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

type larkActionIdentityFixture struct{}

func (larkActionIdentityFixture) ResolveActivePrincipal(_ context.Context, id string) (iam.Principal, error) {
	return iam.Principal{SubjectID: id, Status: iam.UserActive, WorkspaceIDs: []string{"w1"}}, nil
}

type larkActionRuntimeFixture struct {
	turn       workspaceagent.Turn
	cancel     workspaceagent.CancelTurnRequest
	permission native.PermissionResponse
	submit     workspaceagent.SubmitTurnRequest
	principal  string
	calls      int
}

func (r *larkActionRuntimeFixture) GetConversation(_ context.Context, p iam.Principal, _, _ string) (workspaceagent.ConversationDetail, error) {
	r.principal = p.SubjectID
	return workspaceagent.ConversationDetail{Turns: []workspaceagent.Turn{r.turn}}, nil
}
func (r *larkActionRuntimeFixture) CancelTurn(_ context.Context, _ iam.Principal, q workspaceagent.CancelTurnRequest) (workspaceagent.Turn, workspaceagent.Event, error) {
	r.cancel = q
	return r.turn, workspaceagent.Event{}, nil
}
func (r *larkActionRuntimeFixture) RespondAgentSessionPermission(_ context.Context, _ iam.Principal, q native.PermissionResponse) error {
	r.permission = q
	return nil
}
func (r *larkActionRuntimeFixture) SubmitTurn(_ context.Context, _ iam.Principal, q workspaceagent.SubmitTurnRequest) (workspaceagent.Acceptance, error) {
	r.submit = q
	r.calls++
	return workspaceagent.Acceptance{Conversation: workspaceagent.Conversation{ID: "c1"}, Turn: workspaceagent.Turn{ID: "new-turn"}}, nil
}

func TestLarkCardExecutionKeepsServiceIdentityAndCurrentRevision(t *testing.T) {
	t.Parallel()
	runtime := &larkActionRuntimeFixture{turn: workspaceagent.Turn{ID: "t1", Status: workspaceagent.TurnRunning, Revision: 9}}
	handler := larkChatActions{identity: larkActionIdentityFixture{}, agent: runtime, repository: conversationtest.NewMemoryRepository()}
	target := conversation.CardTarget{WorkspaceID: "w1", ConversationID: "c1", TurnID: "t1", UserID: "service-user"}
	actor := conversation.AuthorizedActor{UserID: "human-admin"}
	job := conversation.CardActionJob{ID: "operation-1", Event: conversation.CardActionEvent{Action: conversation.CardAction{Action: "cancel"}}}
	if err := handler.ExecuteCardAction(t.Context(), target, actor, job); err != nil {
		t.Fatal(err)
	}
	if runtime.principal != "service-user" || runtime.cancel.ExpectedRevision != 9 || runtime.cancel.TurnID != "t1" {
		t.Fatalf("wrong execution identity/revision: %#v", runtime)
	}
	job.Event.Action = conversation.CardAction{Action: "permission", RequestID: "p1", OptionID: "reject_once"}
	if err := handler.ExecuteCardAction(t.Context(), target, actor, job); err != nil {
		t.Fatal(err)
	}
	if runtime.permission.RequestID != "p1" || runtime.permission.OptionID != "reject_once" || runtime.permission.TurnID != "t1" {
		t.Fatalf("permission=%#v", runtime.permission)
	}
	job.Event.Action.Action = "cancel"
	runtime.turn.Status = workspaceagent.TurnSucceeded
	if err := handler.ExecuteCardAction(t.Context(), target, actor, job); !errors.Is(err, conversation.ErrConflict) {
		t.Fatalf("terminal cancel=%v", err)
	}
}

func TestLarkCardRetryCreatesOneMappedContinuation(t *testing.T) {
	t.Parallel()
	runtime := &larkActionRuntimeFixture{turn: workspaceagent.Turn{ID: "t1", Text: "original request", Status: workspaceagent.TurnFailed}}
	repository := conversationtest.NewMemoryRepository()
	handler := larkChatActions{identity: larkActionIdentityFixture{}, agent: runtime, repository: repository}
	target := conversation.CardTarget{Locator: conversation.ThreadLocator{Provider: "lark", TenantID: "tenant", ExternalChatID: "direct", ExternalThreadID: "thread"}, WorkspaceID: "w1", ConversationID: "c1", TurnID: "t1", UserID: "alice", AgentBotID: "bot"}
	actor := conversation.AuthorizedActor{UserID: "alice", Binding: conversation.ChatBinding{ChatType: conversation.ChatTypeDirect, UserID: "alice", AgentBotID: "bot"}}
	job := conversation.CardActionJob{ID: "operation", Event: conversation.CardActionEvent{SenderExternalID: "ou-alice", Action: conversation.CardAction{Action: "retry"}}}
	for i := 0; i < 2; i++ {
		if err := handler.ExecuteCardAction(t.Context(), target, actor, job); err != nil {
			t.Fatal(err)
		}
	}
	if runtime.calls != 1 || runtime.submit.RetryTurnID != "t1" || runtime.submit.ConversationType != workspaceagent.ConversationTypeAgentSession || runtime.submit.AgentBotID != "bot" || runtime.submit.IdempotencyKey != "operation" {
		t.Fatalf("retry request=%#v calls=%d", runtime.submit, runtime.calls)
	}
	message, err := repository.BeginMessage(t.Context(), conversation.MessageBinding{Provider: "lark", TenantID: "tenant", ExternalMessageID: "operation", EventID: "operation", SubmitKey: "operation"})
	if err != nil || message.TurnID != "new-turn" || message.SenderExternalID != "ou-alice" {
		t.Fatalf("mapped message=%#v %v", message, err)
	}
}

func TestLarkStructuredAnswersUseServerSchema(t *testing.T) {
	t.Parallel()
	schema := json.RawMessage(`{"type":"object","properties":{"count":{"type":"integer","minimum":1},"allow":{"type":"boolean"},"names":{"type":"array","items":{"type":"string"}},"title":{"type":"string"}},"required":["count","allow","names"]}`)
	answer, err := normalizeLarkQuestionAnswers(schema, json.RawMessage(`{"count":"3","allow":"false","names":["a","b"],"title":""}`))
	if err != nil {
		t.Fatal(err)
	}
	var values map[string]any
	if json.Unmarshal(answer, &values) != nil || values["count"] != float64(3) || values["allow"] != false {
		t.Fatalf("answers=%s", answer)
	}
	for _, raw := range []string{`{"count":"3.2","allow":"false","names":[]}`, `{"count":"0","allow":"false","names":[]}`, `{"count":"2","allow":"yes","names":[]}`, `{"count":"2","allow":"true","names":[],"secret":"bad"}`} {
		if _, err = normalizeLarkQuestionAnswers(schema, json.RawMessage(raw)); !errors.Is(err, conversation.ErrInvalid) {
			t.Fatalf("invalid form accepted %s: %v", raw, err)
		}
	}
}
