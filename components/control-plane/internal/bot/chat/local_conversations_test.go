package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type localTransportFunc func(context.Context, string, api.Request) (api.Response, error)

func (f localTransportFunc) CallAgentConversation(ctx context.Context, user string, q api.Request) (api.Response, error) {
	return f(ctx, user, q)
}
func TestLocalAgentConversationNeverCreatesPostgresMessagesOrJobs(t *testing.T) {
	pg, pool, ws, user := newPostgresFixture(t, "local-agent-storage")
	service, _ := workspaceagent.New(pg)
	legacy, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: ws, UserID: user, Text: "legacy pending", IdempotencyKey: "legacy", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	pg.AssistantOnly = true
	calls := 0
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{PostgresRepository: pg, Prepare: func(context.Context, workspaceagent.AcceptRequest) (native.RunRequest, error) {
		return native.RunRequest{}, nil
	}, Transport: localTransportFunc(func(_ context.Context, owner string, q api.Request) (api.Response, error) {
		calls++
		if owner != user || q.WorkspaceID != ws || q.Operation != "accept" || q.Accept == nil {
			t.Fatalf("unexpected RPC %+v", q)
		}
		if q.Accept.Turn.WorkMode != "plan" {
			t.Fatal("lost work mode")
		}
		data, _ := json.Marshal(api.Acceptance{Conversation: q.Accept.Conversation, Message: q.Accept.Message, Turn: q.Accept.Turn, Job: q.Accept.Job})
		return api.Response{Data: data}, nil
	})})
	routed, _ := workspaceagent.New(repo)
	accepted, err := routed.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: ws, UserID: user, Text: "local only", WorkMode: workspaceagent.WorkModePlan, RuntimeID: "codex", ConversationType: workspaceagent.ConversationTypeAgentSession, IdempotencyKey: "local", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{`SELECT count(*) FROM workspace_chat_conversations WHERE id=$1`, `SELECT count(*) FROM workspace_chat_messages WHERE conversation_id=$1`, `SELECT count(*) FROM workspace_agent_turns WHERE conversation_id=$1`} {
		var count int
		if err = pool.QueryRow(t.Context(), query, accepted.Conversation.ID).Scan(&count); err != nil || count != 0 {
			t.Fatalf("AgentBot leaked into PG: %s count=%d err=%v", query, count, err)
		}
	}
	if calls != 1 {
		t.Fatal(calls)
	}
	assistant, err := routed.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: ws, UserID: user, Text: "assistant remains PG", ConversationType: workspaceagent.ConversationTypeAssistantChat, IdempotencyKey: "assistant", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = routed.FindAcceptance(t.Context(), user, ws, "assistant", workspaceagent.ConversationTypeAssistantChat); err != nil {
		t.Fatal(err)
	}
	lease, err := repo.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "assistant-worker", LeaseTTL: time.Minute})
	if err != nil || lease.Turn.ID != assistant.Turn.ID || lease.Turn.ID == legacy.Turn.ID {
		t.Fatalf("PG worker selected AgentBot: %+v %v", lease, err)
	}
	if calls != 1 {
		t.Fatal("Assistant depends on Agent Server")
	}
	(*repo.TransportPtrForTest()) = localTransportFunc(func(context.Context, string, api.Request) (api.Response, error) {
		return api.Response{}, errors.New("offline")
	})
	if _, err = repo.ListConversations(t.Context(), user, ws, workspaceagent.ConversationTypeAssistantChat); err != nil {
		t.Fatal("offline Agent Server broke Assistant", err)
	}
	if _, err = repo.FindAcceptance(t.Context(), ws, user, "new", workspaceagent.ConversationTypeAgentSession); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatal(err)
	}
}

func TestLocalAcceptCarriesMessageModeAndCapsExecution(t *testing.T) {
	pg, _, workspace, user := newPostgresFixture(t, "local-message-mode")
	c := workspaceagent.Conversation{ID: "local-mode", UserID: user, WorkspaceID: workspace, Type: workspaceagent.ConversationTypeAgentSession, RuntimeID: "codex", ActionMode: workspaceagent.ActionModeConfirmEach, ActionModeRevision: 1}
	acceptCalls := 0
	transport := localTransportFunc(func(_ context.Context, _ string, q api.Request) (api.Response, error) {
		var value any
		switch q.Operation {
		case "locate":
			value = c
		case "get", api.OperationConversationState:
			value = workspaceagent.ConversationDetail{Conversation: c}
		case "accept":
			acceptCalls++
			if q.Accept.ActionMode != "automatic" || q.Accept.Conversation.ActionMode != "automatic" || q.Native.ActionMode != "smart_approval" {
				t.Fatalf("lost requested mode or workspace cap: %+v %+v", q.Accept, q.Native)
			}
			value = api.Acceptance{Conversation: q.Accept.Conversation, Message: q.Accept.Message, Turn: q.Accept.Turn}
		default:
			t.Fatalf("unexpected mutation: %s", q.Operation)
		}
		data, _ := json.Marshal(value)
		return api.Response{Data: data}, nil
	})
	modes := &preparerActionModes{maximum: workspaceagent.ActionModeSmartApproval}
	preparer := newPreparerFixture(t, &preparerTransport{}, modes)
	(*preparer.TransportPtrForTest()) = transport
	(*preparer.PrincipalsPtrForTest()) = workerPrincipalResolver{principal: identity.Principal{SubjectID: user, WorkspaceIDs: []string{workspace}}}
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{PostgresRepository: pg, Transport: transport, Prepare: preparer.Prepare})
	service, _ := workspaceagent.New(repo)
	q := workspaceagent.StartTurnRequest{WorkspaceID: workspace, UserID: user, ConversationID: c.ID, Text: "change mode", IdempotencyKey: "mode", RuntimeID: "codex", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock, ActionMode: workspaceagent.ActionModeAutomatic}
	if _, err := service.StartTurn(t.Context(), q); err != nil {
		t.Fatal(err)
	}
	modes.err = workspaceagent.ErrConflict
	q.IdempotencyKey = "failed-preparation"
	if _, err := service.StartTurn(t.Context(), q); !errors.Is(err, workspaceagent.ErrConflict) || acceptCalls != 1 {
		t.Fatalf("preparation failure accepted/mutated: calls=%d %v", acceptCalls, err)
	}
}

func TestLocalPreparedConversationCanBeReadWithoutLocalRoute(t *testing.T) {
	pg, _, workspaceID, userID := newPostgresFixture(t, "local-prepared-read")
	now := time.Now().UTC()
	var prepared api.Conversation
	operations := []string{}
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{PostgresRepository: pg, Transport: localTransportFunc(func(_ context.Context, owner string, request api.Request) (api.Response, error) {
		if owner != userID {
			t.Fatalf("owner=%q", owner)
		}
		operations = append(operations, request.Operation)
		switch request.Operation {
		case "prepare":
			if err := json.Unmarshal(request.Value, &prepared); err != nil {
				t.Fatal(err)
			}
			data, _ := json.Marshal(prepared)
			return api.Response{Data: data}, nil
		case "locate":
			if request.ConversationID != prepared.ID {
				t.Fatalf("locate=%#v", request)
			}
			data, _ := json.Marshal(prepared)
			return api.Response{Data: data}, nil
		case "get":
			if request.WorkspaceID != workspaceID || request.ConversationID != prepared.ID {
				t.Fatalf("get=%#v", request)
			}
			data, _ := json.Marshal(api.Detail{Conversation: prepared, Messages: []api.Message{}, Turns: []api.Turn{}, Events: []api.Event{}})
			return api.Response{Data: data}, nil
		default:
			t.Fatalf("unexpected RPC=%#v", request)
			return api.Response{}, nil
		}
	})})
	conversation := workspaceagent.Conversation{ID: "prepared-local", UserID: userID, WorkspaceID: workspaceID, Type: workspaceagent.ConversationTypeAgentSession, Title: "新会话", RuntimeID: "codex", ActionMode: workspaceagent.ActionModeAutomatic, ActionModeRevision: 1, AgentBotID: "assistant", AgentBotRevision: 1, EnvironmentGeneration: 7, CreatedAt: now, UpdatedAt: now}
	if _, err := repo.PrepareConversation(t.Context(), conversation); err != nil {
		t.Fatal(err)
	}
	detail, err := repo.GetConversation(t.Context(), userID, workspaceID, conversation.ID)
	if err != nil || detail.Conversation.ID != conversation.ID || len(detail.Messages) != 0 || len(detail.Turns) != 0 || len(detail.Events) != 0 {
		t.Fatalf("prepared detail=%#v err=%v", detail, err)
	}
	if got, want := operations, []string{"prepare", "locate", "get"}; len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("operations=%#v want=%#v", got, want)
	}
}

func TestLocalConversationAcceptMarksOnlyInternalCollaborationContinuation(t *testing.T) {
	var sent api.Accept
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{
		Prepare: func(_ context.Context, q workspaceagent.AcceptRequest) (native.RunRequest, error) {
			return native.RunRequest{WorkspaceID: q.Conversation.WorkspaceID, ConversationID: q.Conversation.ID, TurnID: q.Turn.ID, RuntimeID: q.Conversation.RuntimeID}, nil
		},
		Transport: localTransportFunc(func(_ context.Context, _ string, q api.Request) (api.Response, error) {
			if q.Operation != "accept" || q.Accept == nil {
				t.Fatalf("unexpected request: %#v", q)
			}
			sent = *q.Accept
			data, _ := json.Marshal(api.Acceptance{Conversation: q.Accept.Conversation, Message: q.Accept.Message, Turn: q.Accept.Turn, Job: q.Accept.Job})
			return api.Response{Data: data}, nil
		}),
	})
	request := workspaceagent.AcceptRequest{
		Conversation: workspaceagent.Conversation{ID: "chat-a", UserID: "user-a", WorkspaceID: "workspace-a", Type: workspaceagent.ConversationTypeAgentSession, RuntimeID: "codex"}, CreateConversation: true,
		Message: workspaceagent.Message{ID: "message-a", ConversationID: "chat-a", TurnID: "turn-a", Role: "user", Text: "ordinary message"},
		Turn:    workspaceagent.Turn{ID: "turn-a", ConversationID: "chat-a", WorkspaceID: "workspace-a", UserID: "user-a", MessageID: "message-a"},
		Job:     workspaceagent.Job{IdempotencyKey: "collaboration-batch-a"},
	}
	if _, err := repo.Accept(workspaceagent.CollaborationContinuation(t.Context(), "batch-a"), request); err != nil {
		t.Fatal(err)
	}
	if sent.CollaborationBatchID != "batch-a" || sent.Message.Role != "system" || sent.Message.Action != "collaboration_receipt" {
		t.Fatalf("internal receipt accept = %#v", sent)
	}
	if _, err := repo.Accept(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	if sent.CollaborationBatchID != "" || sent.Message.Role != "user" || sent.Message.Action != "" {
		t.Fatalf("ordinary accept was marked as receipt = %#v", sent)
	}
}
