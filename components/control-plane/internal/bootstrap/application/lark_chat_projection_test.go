package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	userquestionv1 "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

type projectionStore struct {
	values []conversation.PendingChatTurn
	calls  []conversation.PendingChatTurnCursor
}

func (store *projectionStore) ListPendingChatTurns(_ context.Context, provider, tenant string, cursor conversation.PendingChatTurnCursor, limit int) ([]conversation.PendingChatTurn, error) {
	store.calls = append(store.calls, cursor)
	values := []conversation.PendingChatTurn{}
	for _, value := range store.values {
		if value.Locator.Provider != provider || value.Locator.TenantID != tenant || !cursor.CreatedAt.IsZero() && !value.CreatedAt.After(cursor.CreatedAt) {
			continue
		}
		values = append(values, value)
		if len(values) == limit {
			break
		}
	}
	return values, nil
}

type projectionPrincipals struct{ values map[string]iam.Principal }

func (resolver projectionPrincipals) ResolveActivePrincipal(_ context.Context, id string) (iam.Principal, error) {
	return resolver.values[id], nil
}

type projectionReader struct {
	details    map[string]workspaceagent.ConversationDetail
	errors     map[string]error
	questions  map[string][]userquestionv1.Question
	principals []iam.Principal
}

func (reader *projectionReader) ListUserQuestions(_ context.Context, _ iam.Principal, _, conversation string) ([]userquestionv1.Question, error) {
	return reader.questions[conversation], nil
}

func (reader *projectionReader) GetConversation(_ context.Context, principal iam.Principal, _, conversation string) (workspaceagent.ConversationDetail, error) {
	reader.principals = append(reader.principals, principal)
	if err := reader.errors[conversation]; err != nil {
		return workspaceagent.ConversationDetail{}, err
	}
	return reader.details[conversation], nil
}

func TestLarkChatProjectionReadsPersonalAndServiceUserConversations(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC().Truncate(time.Second)
	direct := pendingProjection("feishu", "tenant-a", "message-1", "human", "conversation-direct", "turn-direct", now)
	group := pendingProjection("feishu", "tenant-a", "message-2", "service", "conversation-group", "turn-group", now.Add(time.Second))
	store := &projectionStore{values: []conversation.PendingChatTurn{direct, group}}
	reader := &projectionReader{details: map[string]workspaceagent.ConversationDetail{
		direct.ConversationID: projectionDetail(t, direct, true),
		group.ConversationID:  projectionDetail(t, group, false),
	}}
	source, err := newLarkChatProjectionSource(store, reader, projectionPrincipals{values: map[string]iam.Principal{
		"human":   {SubjectID: "human", WorkspaceIDs: []string{"workspace-a"}},
		"service": {SubjectID: "service", Kind: iam.UserKindService, WorkspaceIDs: []string{"workspace-a"}},
	}}, "feishu", "tenant-a")
	if err != nil {
		t.Fatal(err)
	}
	candidates, err := source.ListProgressCandidates(t.Context(), 10)
	if err != nil || len(candidates) != 2 {
		t.Fatalf("candidates=%#v err=%v", candidates, err)
	}
	if reader.principals[0].SubjectID != "human" || reader.principals[1].SubjectID != "service" || !reader.principals[1].IsService() {
		t.Fatalf("execution principals=%#v", reader.principals)
	}
	first := candidates[0]
	if first.Answer != "最终回答" || first.Question == nil || first.Question.ID != "question-1" || first.Permission == nil || first.Permission.ID != "permission-open" {
		t.Fatalf("interactive projection=%#v", first)
	}
	if first.ActionContext == nil || first.ActionContext.ExternalThreadID != "thread-message-1" || len(first.ToolEvents) != 1 || len(first.PlanEvent) == 0 {
		t.Fatalf("runtime projection=%#v", first)
	}
	if candidates[1].Permission != nil {
		t.Fatalf("resolved permission must disappear: %#v", candidates[1].Permission)
	}
	if snapshot, ok := candidates[1].Snapshot(now.Add(time.Minute)); !ok || !snapshot.Card.Terminal() {
		t.Fatalf("every terminal conversation needs a final card: %#v ok=%v", snapshot, ok)
	}
}

func TestLarkChatProjectionKeepsHealthyCandidatesWhenOneReadFails(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	broken := pendingProjection("lark", "tenant-a", "broken", "human", "broken", "turn-broken", now)
	healthy := pendingProjection("lark", "tenant-a", "healthy", "human", "healthy", "turn-healthy", now.Add(time.Second))
	store := &projectionStore{values: []conversation.PendingChatTurn{broken, healthy}}
	reader := &projectionReader{details: map[string]workspaceagent.ConversationDetail{"healthy": projectionDetail(t, healthy, false)}, errors: map[string]error{"broken": errors.New("environment offline")}}
	source, _ := newLarkChatProjectionSource(store, reader, projectionPrincipals{values: map[string]iam.Principal{"human": {SubjectID: "human", WorkspaceIDs: []string{"workspace-a"}}}}, "lark", "tenant-a")
	candidates, err := source.ListProgressCandidates(t.Context(), 10)
	if err == nil || len(candidates) != 1 || candidates[0].TurnID != healthy.TurnID {
		t.Fatalf("healthy candidates=%#v err=%v", candidates, err)
	}
}

func TestLarkChatProjectionStreamsMessagesAndProjectsDurableQuestion(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	binding := pendingProjection("lark", "tenant-a", "message", "human", "conversation", "turn", now)
	messageOne, _ := json.Marshal(agentbotv1.Event{Sequence: 1, Kind: "message", Text: "正在"})
	thought, _ := json.Marshal(agentbotv1.Event{Sequence: 2, Kind: "thought", Text: "不可见推理"})
	messageTwo, _ := json.Marshal(agentbotv1.Event{Sequence: 3, Kind: "message", Text: "处理"})
	detail := workspaceagent.ConversationDetail{Conversation: workspaceagent.Conversation{Type: workspaceagent.ConversationTypeAgentSession}, Turns: []workspaceagent.Turn{{ID: binding.TurnID, Status: workspaceagent.TurnRunning, CreatedAt: now}}, Events: []workspaceagent.Event{
		{Cursor: 1, TurnID: binding.TurnID, Type: workspaceagent.EventAgentACP, Data: messageOne},
		{Cursor: 2, TurnID: binding.TurnID, Type: workspaceagent.EventAgentACP, Data: thought},
		{Cursor: 3, TurnID: binding.TurnID, Type: workspaceagent.EventAgentACP, Data: messageTwo},
	}}
	reader := &projectionReader{details: map[string]workspaceagent.ConversationDetail{binding.ConversationID: detail}, questions: map[string][]userquestionv1.Question{binding.ConversationID: {
		{ID: "answered", TurnID: binding.TurnID, Message: "旧问题", State: userquestionv1.StateAnswered, Revision: 2, CreatedAt: now},
		{ID: "durable", ParentTurnID: binding.TurnID, Message: "请选择环境", Schema: json.RawMessage(`{"type":"object","properties":{"environment":{"type":"string"}}}`), State: userquestionv1.StatePending, Revision: 7, CreatedAt: now.Add(time.Second)},
	}}}
	source, _ := newLarkChatProjectionSource(&projectionStore{values: []conversation.PendingChatTurn{binding}}, reader, projectionPrincipals{values: map[string]iam.Principal{"human": {SubjectID: "human", WorkspaceIDs: []string{"workspace-a"}}}}, "lark", "tenant-a")
	candidates, err := source.ListProgressCandidates(t.Context(), 10)
	if err != nil || len(candidates) != 1 {
		t.Fatalf("candidates=%#v err=%v", candidates, err)
	}
	candidate := candidates[0]
	if candidate.Answer != "正在处理" || candidate.Question == nil || candidate.Question.ID != "durable" || candidate.Question.Source != "durable" || candidate.Question.Revision != 7 || len(candidate.Question.Schema) == 0 {
		t.Fatalf("candidate=%#v", candidate)
	}
	if strings.Contains(candidate.Answer, "不可见") {
		t.Fatalf("thought leaked into answer: %q", candidate.Answer)
	}
}

func TestLarkChatProjectionClosesNativeQuestionAfterAcceptedResponse(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	binding := pendingProjection("lark", "tenant-a", "message", "human", "conversation", "turn-question", now)
	question, _ := json.Marshal(agentruntime.NativeQuestion{ID: "question-1", Message: "继续吗？"})
	accepted, _ := json.Marshal(struct {
		QuestionResponse *workspaceagent.QuestionResponse `json:"questionResponse"`
	}{QuestionResponse: &workspaceagent.QuestionResponse{TurnID: binding.TurnID, QuestionID: "question-1", Action: workspaceagent.QuestionResponseAccept, Answer: "继续"}})
	detail := workspaceagent.ConversationDetail{Turns: []workspaceagent.Turn{{ID: binding.TurnID, Status: workspaceagent.TurnSucceeded, CreatedAt: now, CompletedAt: &now}}, Events: []workspaceagent.Event{
		{Cursor: 1, TurnID: binding.TurnID, Type: workspaceagent.EventQuestionRequested, Data: question},
		{Cursor: 2, TurnID: "turn-answer", Type: workspaceagent.EventTurnAccepted, Data: accepted},
	}}
	candidate, ok := projectLarkChatTurn(binding, detail)
	if !ok || candidate.Question != nil {
		t.Fatalf("answered question candidate=%#v ok=%v", candidate, ok)
	}
	snapshot, ok := candidate.Snapshot(now.Add(time.Second))
	if !ok || !snapshot.Card.Terminal() {
		t.Fatalf("answered question snapshot=%#v ok=%v", snapshot, ok)
	}

	detail.Events = detail.Events[:1]
	candidate, ok = projectLarkChatTurn(binding, detail)
	if !ok || candidate.Question == nil {
		t.Fatalf("pending question candidate=%#v ok=%v", candidate, ok)
	}
	snapshot, ok = candidate.Snapshot(now.Add(time.Second))
	if !ok || snapshot.Card.Terminal() {
		t.Fatalf("pending question must keep polling: %#v ok=%v", snapshot, ok)
	}
}

func TestLarkChatProjectionCursorWrapsWithoutCrossingTenant(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	value := pendingProjection("lark", "tenant-a", "message-1", "human", "conversation", "turn", now)
	store := &projectionStore{values: []conversation.PendingChatTurn{value, pendingProjection("lark", "tenant-b", "other", "human", "other", "other", now)}}
	reader := &projectionReader{details: map[string]workspaceagent.ConversationDetail{"conversation": projectionDetail(t, value, false)}}
	source, _ := newLarkChatProjectionSource(store, reader, projectionPrincipals{values: map[string]iam.Principal{"human": {SubjectID: "human", WorkspaceIDs: []string{"workspace-a"}}}}, "lark", "tenant-a")
	first, err := source.ListProgressCandidates(t.Context(), 1)
	if err != nil || len(first) != 1 {
		t.Fatalf("first=%#v err=%v", first, err)
	}
	second, err := source.ListProgressCandidates(t.Context(), 1)
	if err != nil || len(second) != 1 || len(store.calls) != 3 || store.calls[1].CreatedAt.IsZero() || !store.calls[2].CreatedAt.IsZero() {
		// The second poll first reaches the end, then wraps with a zero cursor.
		t.Fatalf("second=%#v calls=%#v err=%v", second, store.calls, err)
	}
}

func pendingProjection(provider, tenant, message, user, conversationID, turn string, created time.Time) conversation.PendingChatTurn {
	return conversation.PendingChatTurn{Locator: conversation.ThreadLocator{Provider: provider, TenantID: tenant, ExternalChatID: "chat", ExternalThreadID: "thread-" + message}, ExternalMessageID: message, UserID: user, WorkspaceID: "workspace-a", ConversationID: conversationID, TurnID: turn, CreatedAt: created}
}

func projectionDetail(t *testing.T, binding conversation.PendingChatTurn, unresolved bool) workspaceagent.ConversationDetail {
	t.Helper()
	question, _ := json.Marshal(agentruntime.NativeQuestion{ID: "question-1", Message: "请选择", Options: []string{"A", "B"}})
	plan := json.RawMessage(`{"entries":[{"id":"one","content":"执行步骤","status":"in_progress","priority":"high"}]}`)
	tool, _ := json.Marshal(agentbotv1.Event{Sequence: 3, Kind: "tool", ToolID: "tool-1", Title: "执行测试"})
	permission, _ := json.Marshal(agentbotv1.Event{Sequence: 4, Kind: "permission", Permission: &agentbotv1.Permission{ID: "permission-open", Title: "允许写入？", Options: []agentbotv1.PermissionOption{{ID: "allow", Name: "允许", Kind: "allow_once"}}}})
	events := []workspaceagent.Event{{Cursor: 1, TurnID: binding.TurnID, Type: workspaceagent.EventPlanUpdated, Data: plan}, {Cursor: 2, TurnID: binding.TurnID, Type: workspaceagent.EventQuestionRequested, Data: question}, {Cursor: 3, TurnID: binding.TurnID, Type: workspaceagent.EventAgentACP, Data: tool}, {Cursor: 4, TurnID: binding.TurnID, Type: workspaceagent.EventAgentACP, Data: permission}}
	status := workspaceagent.TurnRunning
	var completed *time.Time
	if !unresolved {
		resolved, _ := json.Marshal(agentbotv1.Event{Sequence: 5, Kind: "permission_resolved", Permission: &agentbotv1.Permission{ID: "permission-open"}})
		events = append(events, workspaceagent.Event{Cursor: 5, TurnID: binding.TurnID, Type: workspaceagent.EventAgentACP, Data: resolved})
		accepted, _ := json.Marshal(struct {
			QuestionResponse *workspaceagent.QuestionResponse `json:"questionResponse"`
		}{QuestionResponse: &workspaceagent.QuestionResponse{TurnID: binding.TurnID, QuestionID: "question-1", Action: workspaceagent.QuestionResponseAccept, Answer: "A"}})
		events = append(events, workspaceagent.Event{Cursor: 6, TurnID: "answer-" + binding.TurnID, Type: workspaceagent.EventTurnAccepted, Data: accepted})
		status, completed = workspaceagent.TurnSucceeded, &binding.CreatedAt
	}
	return workspaceagent.ConversationDetail{Turns: []workspaceagent.Turn{{ID: binding.TurnID, Status: status, CreatedAt: binding.CreatedAt, CompletedAt: completed}}, Messages: []workspaceagent.Message{{TurnID: binding.TurnID, Role: "assistant", Text: "最终回答"}}, Events: events}
}
