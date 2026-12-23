package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// 三个 RPC 均由 owner 路由；ACK 必须用同一来源版本并把工作区、会话和 Turn 放在请求作用域。
func TestLocalObservabilityRPCScopeAndVersionedAck(t *testing.T) {
	item := api.ObservabilitySnapshot{SchemaVersion: 1, SourceEpoch: "epoch", Revision: 7,
		WorkspaceID: "ws", ConversationID: "conv", TurnID: "turn", RunID: api.ObservabilityRunID("ws", "turn"),
		Status: "queued", CreatedAt: time.Now().UTC()}
	binding := api.ObservabilityBinding{WorkspaceID: "ws", ConversationID: "conv", UserID: "owner", Type: "agent_session", Deleted: true}
	operations := []string{}
	repository := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{Transport: localTransportFunc(func(_ context.Context, owner string, request api.Request) (api.Response, error) {
		if owner != "owner" {
			t.Fatalf("RPC routed to %q", owner)
		}
		operations = append(operations, request.Operation)
		switch request.Operation {
		case api.OperationObservabilityPending:
			if request.WorkspaceID != "" || request.ConversationID != "" || request.TurnID != "" {
				t.Fatalf("pending unexpectedly scoped to one turn: %+v", request)
			}
			data, _ := json.Marshal([]api.ObservabilitySnapshot{item})
			return api.Response{Data: data}, nil
		case api.OperationObservabilityBinding:
			if request.WorkspaceID != "ws" || request.ConversationID != "conv" || request.TurnID != "" {
				t.Fatalf("binding scope=%+v", request)
			}
			data, _ := json.Marshal(binding)
			return api.Response{Data: data}, nil
		case api.OperationObservabilityAck:
			if request.WorkspaceID != item.WorkspaceID || request.ConversationID != item.ConversationID || request.TurnID != item.TurnID {
				t.Fatalf("ACK scope=%+v", request)
			}
			var ack api.ObservabilityAck
			if err := json.Unmarshal(request.Value, &ack); err != nil || ack.SourceEpoch != item.SourceEpoch || ack.Revision != item.Revision {
				t.Fatalf("ACK value=%s err=%v", request.Value, err)
			}
			return api.Response{}, nil
		default:
			t.Fatalf("unexpected RPC=%q", request.Operation)
			return api.Response{}, nil
		}
	})})
	items, err := repository.PendingObservability(t.Context(), "owner")
	if err != nil || len(items) != 1 || items[0].RunID != item.RunID {
		t.Fatalf("pending=%+v err=%v", items, err)
	}
	got, err := repository.GetObservabilityBinding(t.Context(), "owner", "ws", "conv")
	if err != nil || got != binding {
		t.Fatalf("binding=%+v err=%v", got, err)
	}
	if err = repository.AckObservability(t.Context(), "owner", item); err != nil {
		t.Fatal(err)
	}
	if len(operations) != 3 {
		t.Fatalf("operations=%v", operations)
	}
}

func TestLocalObservabilityRPCForbiddenIsNotEmptyPending(t *testing.T) {
	repository := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{Transport: localTransportFunc(func(context.Context, string, api.Request) (api.Response, error) {
		return api.Response{Error: "forbidden"}, nil
	})})
	if _, err := repository.PendingObservability(t.Context(), "owner"); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("forbidden pending appeared empty: %v", err)
	}
}
