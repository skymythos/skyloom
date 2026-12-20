package agentconversation

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const executionPrivateText = `private-turn-body-{"status":"running","stopped":true,"usage":[{"inputTokens":999999}]}`

func executionGetRequest(conversation, turn string) api.Request {
	return api.Request{Operation: api.OperationTurnExecutionGet, WorkspaceID: "workspace", ConversationID: conversation, TurnID: turn}
}

func executionRPCThread(t *testing.T, runner *projectGRPCFixture) (api.Thread, api.Acceptance) {
	t.Helper()
	project, parent, _ := threadFixture(t, runner.store)
	source := parentThreadSource(t, runner.store, parent)
	thread := createThreadFixture(t, runner.store, threadCreateRequest(project, parent, "execution-child"))
	request := threadAcceptance(t, runner.store, thread, "first")
	request.ThreadSourceTurnID, request.Message.Text = source.ID, executionPrivateText
	accepted, _, err := runner.store.Accept(t.Context(), request, "first")
	if err != nil {
		t.Fatal(err)
	}
	return thread, accepted
}

func appendExecutionEvent(t *testing.T, runner *projectGRPCFixture, turn api.Turn, event native.Event) {
	t.Helper()
	if err := runner.store.AppendNative(t.Context(), turn.WorkspaceID, turn.ConversationID, turn.ID, event); err != nil {
		t.Fatal(err)
	}
}

func TestTurnExecutionRPCProjectsOnlyActualUsageWithoutPrivateBodies(t *testing.T) {
	t.Parallel()
	runner := openProjectGRPCFixture(t, &memberContextExecutor{})
	thread, accepted := executionRPCThread(t, runner)
	if err := runner.store.Start(t.Context(), "workspace", thread.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	cost, zero := 0.037, 0.0
	usage := native.Event{Sequence: 1, Kind: "usage", UsageScope: "session", InputTokens: 11, OutputTokens: 7, ReasoningTokens: 3, CacheReadTokens: 5, CacheWriteTokens: 2, ReportedCostUSD: &cost, ReasoningIncludedInOutput: true, Text: executionPrivateText, ToolID: "private-tool-id", ErrorCode: "private-error-code", Data: json.RawMessage(`{"input":"private-tool-input","output":"private-tool-output"}`)}
	appendExecutionEvent(t, runner, accepted.Turn, usage)
	appendExecutionEvent(t, runner, accepted.Turn, native.Event{Sequence: 2, Kind: "tool", InputTokens: 999999, Text: executionPrivateText})
	completed := native.Event{Sequence: 3, Kind: "completed", UsageScope: "turn", OutputTokens: 9, ReportedCostUSD: &zero, Text: executionPrivateText}
	appendExecutionEvent(t, runner, accepted.Turn, completed)
	appendOtherExecutionUsage(t, runner, thread, accepted.Turn.ThreadSourceTurnID)
	request := executionGetRequest(thread.ID, accepted.Turn.ID)
	response, err := api.Call(runner.ctx, runner.client, request)
	if err != nil || response.Error != "" {
		t.Fatalf("projection=%+v %v", response, err)
	}
	var value api.TurnExecution
	if err = json.Unmarshal(response.Data, &value); err != nil {
		t.Fatal(err)
	}
	if value.UserID != "owner" || value.WorkspaceID != "workspace" || value.ConversationID != thread.ID || value.TurnID != accepted.Turn.ID || value.Status != "succeeded" || value.Revision != 5 || value.RuntimeGeneration != 7 {
		t.Fatalf("unbound observation=%+v", value)
	}
	if value.ThreadID != thread.ID || value.ParentConversationID != thread.ParentConversationID || value.ThreadSourceTurnID != accepted.Turn.ThreadSourceTurnID {
		t.Fatalf("thread provenance lost=%+v", value)
	}
	want := []api.TurnUsage{{Sequence: 1, Kind: "usage", Scope: "session", InputTokens: 11, OutputTokens: 7, ReasoningTokens: 3, CacheReadTokens: 5, CacheWriteTokens: 2, ReportedCostUSD: &cost, ReasoningIncludedInOutput: true}, {Sequence: 3, Kind: "completed", Scope: "turn", OutputTokens: 9, ReportedCostUSD: &zero}}
	if !reflect.DeepEqual(value.Usage, want) {
		t.Fatalf("mixed or invented usage=%+v", value.Usage)
	}
	assertExecutionProjectionPrivate(t, response.Data)
}

func appendOtherExecutionUsage(t *testing.T, runner *projectGRPCFixture, thread api.Thread, source string) {
	t.Helper()
	request := threadAcceptance(t, runner.store, thread, "other")
	request.ThreadSourceTurnID = source
	accepted, _, err := runner.store.Accept(t.Context(), request, "other")
	if err != nil {
		t.Fatal(err)
	}
	if err = runner.store.Start(t.Context(), "workspace", thread.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	appendExecutionEvent(t, runner, accepted.Turn, native.Event{Sequence: 1, Kind: "usage", InputTokens: 123456, Text: "other-turn-private"})
	appendExecutionEvent(t, runner, accepted.Turn, native.Event{Sequence: 2, Kind: "failed", OutputTokens: 654321, Text: "other-turn-private"})
}

func assertExecutionProjectionPrivate(t *testing.T, raw []byte) {
	t.Helper()
	for _, forbidden := range []string{executionPrivateText, "private-turn-body-", "private-tool-id", "private-error-code", "private-tool-input", "private-tool-output", "other-turn-private", `"text"`, `"data"`, `"messages"`, `"events"`, `"stopped"`, `"model"`, `"failureMessage"`} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("private field leaked: %s in %s", forbidden, raw)
		}
	}
}

func seedExecutionStatus(t *testing.T, runner *projectGRPCFixture, desired string) api.Turn {
	t.Helper()
	input := fixture("observe-" + desired)
	accepted, _, err := runner.store.Accept(t.Context(), input, desired)
	if err != nil {
		t.Fatal(err)
	}
	if desired == "queued" {
		return accepted.Turn
	}
	if err = runner.store.Start(t.Context(), "workspace", input.Conversation.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	switch desired {
	case "succeeded":
		appendExecutionEvent(t, runner, accepted.Turn, native.Event{Sequence: 1, Kind: "completed", Text: executionPrivateText})
	case "failed":
		appendExecutionEvent(t, runner, accepted.Turn, native.Event{Sequence: 1, Kind: "failed", InputTokens: 4, Text: executionPrivateText})
	case "canceled":
		cancelDrainTurn(t, runner, input.Conversation.ID, accepted.Turn.ID)
	}
	return accepted.Turn
}

func TestTurnExecutionRPCObservesQueuedRunningAndTerminalWithoutStopProof(t *testing.T) {
	t.Parallel()
	for _, desired := range []string{"queued", "running", "succeeded", "failed", "canceled"} {
		t.Run(desired, func(t *testing.T) {
			runner := openProjectGRPCFixture(t, &memberContextExecutor{})
			turn := seedExecutionStatus(t, runner, desired)
			var value api.TurnExecution
			runner.call(t, executionGetRequest(turn.ConversationID, turn.ID), &value)
			if value.Status != desired || value.RuntimeGeneration != 7 || value.Revision == 0 || value.Usage == nil {
				t.Fatalf("wrong observation=%+v", value)
			}
			if value.ThreadID != "" || value.ParentConversationID != "" || value.ThreadSourceTurnID != "" {
				t.Fatal("ordinary turn acquired Thread provenance", value)
			}
			if desired == "failed" && (len(value.Usage) != 1 || value.Usage[0].Kind != "failed" || value.Usage[0].InputTokens != 4) {
				t.Fatal("failed native usage not retained", value)
			}
			data, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			assertExecutionProjectionPrivate(t, data)
		})
	}
}

func TestTurnExecutionRPCCanceledObservationIsNotExecutorExit(t *testing.T) {
	t.Parallel()
	runner, _, conversation := openTurnDrain(t)
	cancelDrainTurn(t, runner, conversation.ID, "drain-turn")
	request := executionGetRequest(conversation.ID, "drain-turn")
	response, err := api.Call(runner.ctx, runner.client, request)
	if err != nil || response.Error != "" {
		t.Fatalf("observation=%+v %v", response, err)
	}
	var value api.TurnExecution
	if err = json.Unmarshal(response.Data, &value); err != nil || value.Status != "canceled" {
		t.Fatalf("canceled state not observable=%+v %v", value, err)
	}
	assertExecutionProjectionPrivate(t, response.Data)
	runner.server.mu.Lock()
	_, alive := runner.server.running["drain-turn"]
	runner.server.mu.Unlock()
	if !alive {
		t.Fatal("fixture executor exited before its cleanup barrier")
	}
}

func TestTurnExecutionRPCScopesAndIdentifierValidation(t *testing.T) {
	t.Parallel()
	runner := openProjectGRPCFixture(t, &memberContextExecutor{})
	turn := seedExecutionStatus(t, runner, "queued")
	other := seedExecutionStatus(t, runner, "running")
	for _, test := range []struct {
		name, workspace, conversation, turn, want string
		code                                      codes.Code
	}{
		{name: "workspace", workspace: "foreign", conversation: turn.ConversationID, turn: turn.ID, want: ErrNotFound.Error()},
		{name: "conversation", workspace: "workspace", conversation: other.ConversationID, turn: turn.ID, want: ErrNotFound.Error()},
		{name: "missing-turn", workspace: "workspace", conversation: turn.ConversationID, turn: "missing", want: ErrNotFound.Error()},
		{name: "empty-turn", workspace: "workspace", conversation: turn.ConversationID, want: ErrInvalid.Error()},
		{name: "invalid-turn", workspace: "workspace", conversation: turn.ConversationID, turn: "../outside", want: ErrInvalid.Error()},
		{name: "empty-conversation", workspace: "workspace", turn: turn.ID, want: ErrInvalid.Error()},
		{name: "empty-workspace", conversation: turn.ConversationID, turn: turn.ID, code: codes.InvalidArgument},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := executionGetRequest(test.conversation, test.turn)
			request.WorkspaceID = test.workspace
			response, err := api.Call(runner.ctx, runner.client, request)
			if status.Code(err) != test.code || response.Error != test.want || len(response.Data) != 0 {
				t.Fatalf("scope leak=%+v %v", response, err)
			}
		})
	}
	for _, pair := range [][2]string{{"foreign-owner", "7"}, {"owner", "8"}} {
		ctx := metadata.NewOutgoingContext(t.Context(), metadata.Pairs("x-fusion-user-id", pair[0], "x-fusion-runtime-generation", pair[1]))
		if _, err := api.Call(ctx, runner.client, executionGetRequest(turn.ConversationID, turn.ID)); status.Code(err) != codes.PermissionDenied {
			t.Fatal("owner/generation fence accepted", err)
		}
	}
}

func TestTurnExecutionSharedOwnerGuardAndUnavailableDependency(t *testing.T) {
	t.Parallel()
	runner := openProjectGRPCFixture(t, &memberContextExecutor{})
	turn := seedExecutionStatus(t, runner, "queued")
	request := executionGetRequest(turn.ConversationID, turn.ID)
	for _, field := range []string{"userId", "workspaceId", "conversationId", "id"} {
		corrupt := turn
		raw := map[string]any{}
		if err := json.Unmarshal(encode(corrupt), &raw); err != nil {
			t.Fatal(err)
		}
		raw[field] = "foreign"
		if _, err := runner.store.db.Exec(`UPDATE turns SET document=? WHERE id=?`, encode(raw), turn.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := runner.server.turnExecution(t.Context(), request); !errors.Is(err, ErrForbidden) {
			t.Fatalf("corrupt %s binding accepted=%v", field, err)
		}
	}
	if err := runner.store.Close(); err != nil {
		t.Fatal(err)
	}
	if response, err := api.Call(runner.ctx, runner.client, request); status.Code(err) != codes.Unavailable || len(response.Data) != 0 {
		t.Fatalf("unavailable dependency produced observation=%+v %v", response, err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := runner.server.turnExecution(canceled, request); err == nil {
		t.Fatal("canceled dependency produced observation")
	}
}
