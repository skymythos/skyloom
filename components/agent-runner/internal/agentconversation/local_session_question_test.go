package agentconversation

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func questionEndpoints(t *testing.T) (*Store, native.RunRequest, *mcp.ClientSession, *mcp.ClientSession, func(), func(bool)) {
	t.Helper()
	store, server, run, allowed := localSessionToolFixture(t, false)
	run.SessionTools.Tools = append(run.SessionTools.Tools, native.SessionToolAskUser)
	request, closeTools, err := server.openLocalSessionTools(t.Context(), run)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeTools)
	if len(request.MCPServers) != 2 {
		t.Fatalf("endpoints: %+v", request.MCPServers)
	}
	var pure, question native.MCPServer
	for _, endpoint := range request.MCPServers {
		switch endpoint.Name {
		case native.SessionToolsServerName:
			pure = endpoint
		case "skymythos-user-question":
			question = endpoint
		}
	}
	if pure.URL == "" || question.URL == "" || len(question.ReadOnlyTools) != 0 {
		t.Fatalf("invalid endpoint split: %+v", request.MCPServers)
	}
	return store, run, sessionToolClient(t, pure), sessionToolClient(t, question), closeTools, allowed.Store
}

func pendingLocalQuestion(t *testing.T, store *Store, run native.RunRequest) uq.Question {
	t.Helper()
	var out uq.Question
	testConvPollUntil(t, 5*time.Second, 10*time.Millisecond, func() bool {
		questions, err := store.ListQuestions(t.Context(), run.WorkspaceID, run.ConversationID)
		if err != nil {
			t.Fatal(err)
		}
		if len(questions) > 0 {
			out = questions[len(questions)-1]
			return true
		}
		return false
	}, func() {
		t.Fatal("question not persisted")
	})
	return out
}

func askLocalQuestion(ctx context.Context, client *mcp.ClientSession) (*mcp.CallToolResult, error) {
	return client.CallTool(ctx, &mcp.CallToolParams{Name: native.SessionToolAskUser, Arguments: map[string]any{"message": "请选择", "schema": map[string]any{"type": "object", "properties": map[string]any{"choice": map[string]any{"type": "string"}}, "required": []string{"choice"}}}})
}

type questionCall struct {
	result *mcp.CallToolResult
	err    error
}

func TestLocalQuestionEndpointsAnswerAndConcurrency(t *testing.T) {
	t.Parallel()
	store, run, pure, question, _, _ := questionEndpoints(t)
	for client, want := range map[*mcp.ClientSession]string{pure: native.SessionToolPresentUI, question: native.SessionToolAskUser} {
		listed, err := client.ListTools(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, tool := range listed.Tools {
			if tool.Name == want {
				found = true
			}
			if client == pure && tool.Name == native.SessionToolAskUser || client == question && tool.Name != native.SessionToolAskUser {
				t.Fatalf("wrong endpoint tools: %+v", listed.Tools)
			}
		}
		if !found {
			t.Fatalf("tool %s missing", want)
		}
	}
	result := make(chan questionCall, 1)
	go func() { value, err := askLocalQuestion(t.Context(), question); result <- questionCall{value, err} }()
	pending := pendingLocalQuestion(t, store, run)
	callLocalSessionTool(t, pure, native.SessionToolPresentUI, map[string]any{"schemaVersion": "fusion.ui/1", "catalogVersion": "fusion.console/1", "spec": map[string]any{"root": map[string]any{"component": "Summary", "key": "x", "props": map[string]any{"title": "a", "text": "b"}}}}, true)
	second, err := askLocalQuestion(t.Context(), question)
	if err != nil || second == nil || !second.IsError {
		t.Fatalf("concurrent question accepted: %+v %v", second, err)
	}
	_, err = store.RespondQuestion(t.Context(), run.WorkspaceID, run.ConversationID, uq.RespondRequest{QuestionID: pending.ID, Action: uq.ActionAccept, Answers: json.RawMessage(`{"choice":"a"}`), ExpectedRevision: pending.Revision, IdempotencyKey: "answer"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-result:
		if got.err != nil || got.result == nil || got.result.IsError {
			t.Fatalf("answer: %+v %v", got.result, got.err)
		}
		raw, _ := json.Marshal(got.result.StructuredContent)
		if !strings.Contains(string(raw), `"action":"accept"`) || !strings.Contains(string(raw), `"choice":"a"`) {
			t.Fatalf("answer mismatch %s", raw)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("answer not returned")
	}
	saved, err := store.GetQuestion(t.Context(), run.WorkspaceID, run.ConversationID, pending.ID)
	if err != nil || saved.WaitState != uq.WaitReturned {
		t.Fatalf("wait not returned: %+v %v", saved, err)
	}
}

func TestLocalQuestionInterruptOnCancelAndRevoke(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"cancel", "revoke"} {
		t.Run(mode, func(t *testing.T) {
			store, run, _, question, _, setAllowed := questionEndpoints(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			result := make(chan questionCall, 1)
			go func() { value, err := askLocalQuestion(ctx, question); result <- questionCall{value, err} }()
			pending := pendingLocalQuestion(t, store, run)
			if mode == "cancel" {
				cancel()
			} else {
				setAllowed(false)
			}
			select {
			case got := <-result:
				if got.err == nil && (got.result == nil || !got.result.IsError) {
					t.Fatalf("expected interruption: %+v", got.result)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("question did not stop")
			}
			testConvPollUntil(t, 3*time.Second, 10*time.Millisecond, func() bool {
				saved, err := store.GetQuestion(t.Context(), run.WorkspaceID, run.ConversationID, pending.ID)
				if err != nil {
					t.Fatal(err)
				}
				if saved.WaitState == uq.WaitInterrupted {
					if saved.State != uq.StatePending {
						t.Fatalf("question lost: %+v", saved)
					}
					return true
				}
				return false
			}, func() {
				t.Fatal("wait interruption not persisted")
			})
		})
	}
}

func TestLocalQuestionOnlyGrantAndRestart(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	store, err := Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	input := fixture("question-restart")
	if _, _, err = store.Accept(t.Context(), input, "key"); err != nil {
		t.Fatal(err)
	}
	if err = store.Start(t.Context(), input.Conversation.WorkspaceID, input.Conversation.ID, input.Turn.ID); err != nil {
		t.Fatal(err)
	}
	var allowed atomic.Bool
	allowed.Store(true)
	run := native.RunRequest{WorkspaceID: input.Conversation.WorkspaceID, ConversationID: input.Conversation.ID, TurnID: input.Turn.ID, RuntimeGeneration: 7, SessionTools: &native.SessionTools{Version: native.SessionToolsVersion, Tools: []string{native.SessionToolAskUser}, Authorization: sessionToolAuthorization(t, &allowed)}}
	server := &Server{store: store, generation: 7}
	request, closeTools, err := server.openLocalSessionTools(t.Context(), run)
	if err != nil {
		t.Fatal(err)
	}
	if len(request.MCPServers) != 1 || request.MCPServers[0].Name != "skymythos-user-question" {
		t.Fatalf("ask-only endpoints: %+v", request.MCPServers)
	}
	client := sessionToolClient(t, request.MCPServers[0])
	result := make(chan questionCall, 1)
	go func() { value, e := askLocalQuestion(t.Context(), client); result <- questionCall{value, e} }()
	pending := pendingLocalQuestion(t, store, run)
	closeTools()
	select {
	case <-result:
	case <-time.After(5 * time.Second):
		t.Fatal("closed question did not stop")
	}
	testConvPollUntil(t, 3*time.Second, 10*time.Millisecond, func() bool {
		value, e := store.GetQuestion(t.Context(), run.WorkspaceID, run.ConversationID, pending.ID)
		if e != nil {
			t.Fatal(e)
		}
		return value.WaitState == uq.WaitInterrupted
	}, func() {})
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if err = store.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	saved, err := store.GetQuestion(t.Context(), run.WorkspaceID, run.ConversationID, pending.ID)
	if err != nil || saved.State != uq.StatePending || saved.WaitState != uq.WaitInterrupted {
		t.Fatalf("restart question: %+v %v", saved, err)
	}
	_, err = store.RespondQuestion(t.Context(), run.WorkspaceID, run.ConversationID, uq.RespondRequest{QuestionID: saved.ID, Action: uq.ActionAccept, Answers: json.RawMessage(`{"choice":"later"}`), ExpectedRevision: saved.Revision, IdempotencyKey: "after-restart"})
	if err != nil {
		t.Fatal(err)
	}
}
