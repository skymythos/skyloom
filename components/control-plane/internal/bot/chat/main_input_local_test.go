package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// 只替换传输；新入口必须携带原冻结请求到 Runner 原子决策，不能在 CP 先创建第二个 Turn。
func TestLocalRepositoryMainInputUsesAtomicRunnerOperation(t *testing.T) {
	pg, _, workspaceID, userID := newPostgresFixture(t, "main-input-routing")
	for _, main := range []bool{false, true} {
		q := preparerAcceptRequest(false)
		q.Conversation.WorkspaceID, q.Conversation.UserID = workspaceID, userID
		q.Conversation.RuntimeID, q.Job.IdempotencyKey = "pi", "stable-input-key"
		operations := []string{}
		repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{PostgresRepository: pg, Prepare: func(context.Context, workspaceagent.AcceptRequest) (native.RunRequest, error) {
			return native.RunRequest{RuntimeID: "pi", RuntimeGeneration: 7}, nil
		}, Transport: localTransportFunc(func(_ context.Context, owner string, request api.Request) (api.Response, error) {
			operations = append(operations, request.Operation)
			if owner != q.Conversation.UserID {
				t.Fatal("input lost canonical owner")
			}
			if request.Operation == "locate" {
				data, _ := json.Marshal(q.Conversation)
				return api.Response{Data: data}, nil
			}
			want := "accept"
			if main {
				want = api.OperationMainInputAccept
			}
			if request.Operation != want || request.Accept == nil || request.Native == nil || request.IdempotencyKey != q.Job.IdempotencyKey {
				t.Fatalf("main input did not reuse frozen acceptance: %+v", request)
			}
			out := workspaceagent.Acceptance{Conversation: q.Conversation, Message: q.Message, Turn: q.Turn}
			if main {
				out.MainInput = &api.MainInputReceipt{ID: "input-one", MessageID: "message-one", TurnID: "actual-active-turn", State: api.MainInputReceived}
				out.Message.MainInput, out.Turn.ID = out.MainInput, out.MainInput.TurnID
			}
			data, _ := json.Marshal(out)
			return api.Response{Data: data}, nil
		})})
		ctx := context.WithValue(t.Context(), workspaceagent.MainInputContextKey{}, main)
		out, err := repo.Accept(ctx, q)
		if err != nil || len(operations) != 2 || main && (out.MainInput == nil || out.Turn.ID != "actual-active-turn" || out.Message.MainInput.State != api.MainInputReceived) {
			t.Fatalf("input receipt or atomic routing lost: %+v %v calls=%v", out, err, operations)
		}
	}
}

func TestLocalMainInputUnknownDeliveryDoesNotRetryOrCancel(t *testing.T) {
	q := preparerAcceptRequest(true)
	q.Conversation.RuntimeID = "pi"
	calls := 0
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{Prepare: func(context.Context, workspaceagent.AcceptRequest) (native.RunRequest, error) {
		return native.RunRequest{}, nil
	}, Transport: localTransportFunc(func(context.Context, string, api.Request) (api.Response, error) {
		calls++
		return api.Response{}, context.DeadlineExceeded
	})})
	_, err := repo.Accept(context.WithValue(t.Context(), workspaceagent.MainInputContextKey{}, true), q)
	if !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) || calls != 1 {
		t.Fatalf("unknown input outcome was retried or cancelled: calls=%d error=%v", calls, err)
	}
}

func TestLocalMainInputOldRunnerReportsUnsupportedWithoutMutation(t *testing.T) {
	transport := localTransportFunc(func(context.Context, string, api.Request) (api.Response, error) {
		return api.Response{Error: "unsupported"}, nil
	})
	for _, item := range []struct {
		operation string
		want      error
	}{
		{api.OperationMainInputAccept, workspaceagent.ErrMainInputUnsupported}, {api.OperationMainTurnStop, workspaceagent.ErrCapabilityUnavailable}, {"accept", workspaceagent.ErrInvalid},
	} {
		if err := workspaceagent.CallLocalConversation(t.Context(), transport, "owner", api.Request{Operation: item.operation}, nil); !errors.Is(err, item.want) {
			t.Fatalf("%s unsupported error = %v, want %v", item.operation, err, item.want)
		}
	}
}

func TestLocalMainTurnCancellationOnlyTargetsRequestedTurn(t *testing.T) {
	pg, _, workspaceID, userID := newPostgresFixture(t, "main-input-stop-routing")
	c := preparerAcceptRequest(false).Conversation
	c.WorkspaceID, c.UserID = workspaceID, userID
	var operations []string
	expectedOperation := "cancel"
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{PostgresRepository: pg, Transport: localTransportFunc(func(_ context.Context, owner string, q api.Request) (api.Response, error) {
		operations = append(operations, q.Operation)
		if q.Operation == "locate" {
			data, _ := json.Marshal(c)
			return api.Response{Data: data}, nil
		}
		if q.Operation != expectedOperation || q.TurnID != "current-main-turn" || q.ConversationID != c.ID || owner != c.UserID {
			t.Fatalf("cancel scope escaped main Turn: %+v", q)
		}
		return api.Response{Data: json.RawMessage(`{"turn":{},"event":{}}`)}, nil
	})})
	if _, _, err := repo.Cancel(t.Context(), c.UserID, c.WorkspaceID, c.ID, "current-main-turn", 2, c.UpdatedAt); err != nil || !reflect.DeepEqual(operations, []string{"locate", "cancel"}) {
		t.Fatalf("main cancellation issued unrelated operations: %v, %v", operations, err)
	}
	expectedOperation, operations = api.OperationMainTurnStop, nil
	ctx := context.WithValue(t.Context(), workspaceagent.MainTurnStopContextKey{}, true)
	if _, _, err := repo.Cancel(ctx, c.UserID, c.WorkspaceID, c.ID, "current-main-turn", 2, c.UpdatedAt); err != nil || !reflect.DeepEqual(operations, []string{"locate", api.OperationMainTurnStop}) {
		t.Fatalf("special main stop issued unrelated operations: %v, %v", operations, err)
	}
}
