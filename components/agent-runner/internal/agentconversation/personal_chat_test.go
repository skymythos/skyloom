package agentconversation

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc/metadata"
)

type personalChatCloudProbe struct{ calls atomic.Int32 }

func (e *personalChatCloudProbe) Run(context.Context, native.RunRequest, func(native.Event) error) error {
	e.calls.Add(1)
	return nil
}

func (*personalChatCloudProbe) Permission(context.Context, native.PermissionResponse) error {
	return nil
}

func TestPersonalChatPersistsCanonicalAssistantReplyAndReservesOriginalTurn(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	probe := &personalChatCloudProbe{}
	server, err := NewServer(t.Context(), store, 7, probe)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	input := fixture("personal-chat")
	input.Conversation.RuntimeID = "pi"
	input.Turn.Model = personalTestModel
	accept := api.Request{Operation: api.OperationPersonalChatAccept, WorkspaceID: "workspace", IdempotencyKey: "submit-personal", Accept: &input}
	first := personalChatRPC(t, server, ctx, accept)
	var accepted api.Acceptance
	if err := json.Unmarshal(first.Data, &accepted); err != nil || accepted.Turn.Status != "running" || len(accepted.Events) != 2 {
		t.Fatalf("acceptance: %s (%v)", first.Data, err)
	}
	replay := personalChatRPC(t, server, ctx, accept)
	if string(replay.Data) != string(first.Data) {
		t.Fatal("same key did not preserve original acceptance")
	}
	if err := store.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	next := mainInputCandidate(accepted.Conversation, "new-native")
	newRun := native.RunRequest{WorkspaceID: "workspace", ConversationID: accepted.Conversation.ID, RuntimeID: "pi", RuntimeGeneration: 7, TurnID: next.Turn.ID}
	blocked, err := server.Call(ctx, &api.Request{Operation: "accept", WorkspaceID: "workspace", IdempotencyKey: "native-while-busy", Accept: &next, Native: &newRun})
	if err != nil || blocked.Error != "turn_active" {
		t.Fatalf("cloud run was not blocked while personal turn active: %+v, %v", blocked, err)
	}
	complete := api.Request{Operation: api.OperationPersonalChatComplete, WorkspaceID: "workspace", ConversationID: accepted.Conversation.ID, TurnID: accepted.Turn.ID, Value: encode(api.PersonalChatCompletion{Reply: "设备完成的回答"})}
	personalChatRPC(t, server, ctx, complete)
	personalChatRPC(t, server, ctx, complete)
	detail, err := store.Detail(ctx, "workspace", accepted.Conversation.ID)
	if err != nil || len(detail.Turns) != 1 || detail.Turns[0].Status != "succeeded" || len(detail.Messages) != 2 ||
		detail.Messages[1].Text != "设备完成的回答" || detail.Messages[1].TurnID != accepted.Turn.ID || probe.calls.Load() != 0 {
		t.Fatalf("canonical transcript did not record device-only response: %+v, %v", detail, err)
	}
}

var personalTestModel = json.RawMessage(`{"source":"subscription","modelId":"gpt-personal","logicalModel":"gpt-personal","providerId":"chatgpt","protocol":"openai-responses"}`)

func personalChatRPC(t *testing.T, s *Server, ctx context.Context, request api.Request) *api.Response {
	t.Helper()
	response, err := s.Call(ctx, &request)
	if err != nil || response.Error != "" {
		t.Fatalf("%s: %+v, %v", request.Operation, response, err)
	}
	return response
}
