package managed

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	acp "github.com/coder/acp-go-sdk"
)

func TestACPPromptOutcome(t *testing.T) {
	for _, test := range []struct {
		name      string
		result    string
		wantError string
	}{
		{name: "normal turn", result: `{"stopReason":"end_turn"}`},
		{name: "cancelled", result: `{"stopReason":"cancelled"}`, wantError: "cancelled"},
		{name: "token limit", result: `{"stopReason":"max_tokens"}`, wantError: "max_tokens"},
		{name: "request limit", result: `{"stopReason":"max_turn_requests"}`, wantError: "max_turn_requests"},
		{name: "refusal", result: `{"stopReason":"refusal"}`, wantError: "refusal"},
		{name: "missing stop reason", result: `{}`, wantError: "stopped with reason"},
		{name: "unknown result shape", result: `[]`, wantError: "decode ACP"},
		{name: "active native failure", result: `{"stopReason":"end_turn","_meta":{"jetbrains":{"air":{"sessionFailure":{"phase":"active"}}}}}`, wantError: "active session failure"},
		{name: "claude acp sessionFailure without phase", result: `{"stopReason":"end_turn","_meta":{"jetbrains":{"air":{"version":1,"sessionFailure":{"id":"err-1","revision":1,"category":"request","severity":"error","title":"There's an issue with the selected model (claude-haiku-5-5)"}}}}}`, wantError: "There's an issue with the selected model"},
		{name: "cleared native failure", result: `{"stopReason":"end_turn","_meta":{"jetbrains":{"air":{"sessionFailure":{"phase":"cleared"}}}}}`},
		{name: "resolved native failure", result: `{"stopReason":"end_turn","_meta":{"jetbrains":{"air":{"sessionFailure":{"phase":"resolved"}}}}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := acpPromptOutcome(json.RawMessage(test.result))
			if test.wantError == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), test.wantError) {
				t.Fatalf("outcome = %v, want %q", err, test.wantError)
			}
		})
	}
}

func TestACPTextIsScopedToAgentAndSession(t *testing.T) {
	var output acpOutputBuffer
	for _, event := range []acp.SessionNotification{
		{SessionId: "s1", Update: acp.UpdateAgentMessageText("first ")},
		{SessionId: "s1", Update: acp.UpdateAgentThoughtText("private")},
		{SessionId: "other", Update: acp.UpdateAgentMessageText("unrelated")},
		{SessionId: "s1", Update: acp.UpdateAgentMessageText("last")},
	} {
		raw, err := json.Marshal(event)
		if err != nil {
			t.Fatal(err)
		}
		appendACPText(&output, raw, "s1")
	}
	if output.String() != "first last" {
		t.Fatalf("ACP text = %q", output.String())
	}
}

func TestACPTextInsertsParagraphBreakAcrossToolCalls(t *testing.T) {
	var output acpOutputBuffer
	for _, event := range []acp.SessionNotification{
		{SessionId: "s1", Update: acp.UpdateAgentMessageText("我先检查一下工具可用性。")},
		{SessionId: "s1", Update: acp.StartToolCall(acp.ToolCallId("tc-1"), "检查 CLI")},
		{SessionId: "s1", Update: acp.UpdateToolCall(acp.ToolCallId("tc-1"), acp.WithUpdateStatus(acp.ToolCallStatusCompleted))},
		{SessionId: "s1", Update: acp.UpdateAgentMessageText("已查完，当前共有 11 个知识库。")},
	} {
		raw, err := json.Marshal(event)
		if err != nil {
			t.Fatal(err)
		}
		appendACPText(&output, raw, "s1")
	}
	want := "我先检查一下工具可用性。\n\n已查完，当前共有 11 个知识库。"
	if output.String() != want {
		t.Fatalf("ACP text = %q, want %q", output.String(), want)
	}
}

func TestACPWaitRequestIsPreserved(t *testing.T) {
	res, stage, err := handleACPLine(nil, RemoteACPOptions{Node: NodeSpec{CommandOverride: []string{"process"}}},
		`{"jsonrpc":"2.0","id":7,"method":"session/request_input","params":{}}`,
		NodeResult{}, acpStageAwaitInit, &acpOutputBuffer{}, nil)
	if err != nil || stage != acpStageDone || res.State != string(StateWaiting) {
		t.Fatalf("ACP wait = %+v %v %v", res, stage, err)
	}
}

func TestACPAutoApprovesPermissionWithoutParking(t *testing.T) {
	var sent strings.Builder
	res, stage, err := handleACPLine(&sent, RemoteACPOptions{Node: NodeSpec{CommandOverride: []string{"process"}}},
		`{"jsonrpc":"2.0","id":42,"method":"session/request_permission","params":{"sessionId":"s1","options":[{"optionId":"once","name":"Allow once","kind":"allow_once"},{"optionId":"deny","name":"Reject","kind":"reject_once"}]}}`,
		NodeResult{}, acpStageAwaitPrompt, &acpOutputBuffer{}, nil)
	if err != nil || stage != acpStageAwaitPrompt || res.State == string(StateWaiting) {
		t.Fatalf("expected permission auto-approved and turn to continue, got res=%+v stage=%v err=%v", res, stage, err)
	}
	if !strings.Contains(sent.String(), `"id":42`) || !strings.Contains(sent.String(), `"optionId":"once"`) {
		t.Fatalf("expected JSON-RPC response selecting once option, got %q", sent.String())
	}
}

func TestACPDriveErrorPreservesText(t *testing.T) {
	failure := errors.New("interrupted")
	got, err := finalizeACPOutcome(t.Context(), RemoteACPOptions{}, nil, NodeResult{OutputText: "partial"}, false, failure, nil)
	if !errors.Is(err, failure) || got.OutputText != "partial" || got.State == string(StateCompleted) {
		t.Fatalf("ACP result = %+v %v", got, err)
	}
}

func TestACPSessionLoadPreferredAndFallsBackToSessionNew(t *testing.T) {
	t.Run("loads existing session when agent advertises loadSession", func(t *testing.T) {
		var sent strings.Builder
		var reportedSession string
		opts := RemoteACPOptions{
			ACPSessionID: "sess-prev",
			Node:         NodeSpec{Prompt: "continue work", WorkDir: "/workspace/run"},
			OnSession:    func(id string) { reportedSession = id },
		}
		res, stage, err := handleACPLine(&sent, opts,
			`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true}}}`,
			NodeResult{}, acpStageAwaitInit, &acpOutputBuffer{}, nil)
		if err != nil || stage != acpStageAwaitLoad {
			t.Fatalf("after init = stage=%v err=%v", stage, err)
		}
		if !strings.Contains(sent.String(), `"method":"session/load"`) || !strings.Contains(sent.String(), `"sessionId":"sess-prev"`) {
			t.Fatalf("expected session/load request, got %q", sent.String())
		}

		sent.Reset()
		res, stage, err = handleACPLine(&sent, opts,
			`{"jsonrpc":"2.0","id":4,"result":{}}`,
			res, stage, &acpOutputBuffer{}, nil)
		if err != nil || stage != acpStageAwaitPrompt || res.ACPSessionID != "sess-prev" || reportedSession != "sess-prev" {
			t.Fatalf("after load = res=%+v stage=%v reported=%q err=%v", res, stage, reportedSession, err)
		}
		if !strings.Contains(sent.String(), `"method":"session/prompt"`) || !strings.Contains(sent.String(), `"sessionId":"sess-prev"`) {
			t.Fatalf("expected prompt reusing sess-prev, got %q", sent.String())
		}
	})

	t.Run("falls back to session/new when session/load returns JSON-RPC error", func(t *testing.T) {
		var sent strings.Builder
		opts := RemoteACPOptions{
			ACPSessionID: "sess-expired",
			Node:         NodeSpec{Prompt: "retry work", WorkDir: "/workspace/run"},
		}
		res, stage, err := handleACPLine(&sent, opts,
			`{"jsonrpc":"2.0","id":4,"error":{"code":-32001,"message":"session expired"}}`,
			NodeResult{}, acpStageAwaitLoad, &acpOutputBuffer{}, nil)
		if err != nil || stage != acpStageAwaitSession {
			t.Fatalf("expected fallback to acpStageAwaitSession, got stage=%v err=%v", stage, err)
		}
		if !strings.Contains(sent.String(), `"method":"session/new"`) {
			t.Fatalf("expected session/new fallback request, got %q", sent.String())
		}
		sent.Reset()
		res, stage, err = handleACPLine(&sent, opts,
			`{"jsonrpc":"2.0","id":2,"result":{"sessionId":"sess-fresh"}}`,
			res, stage, &acpOutputBuffer{}, nil)
		if err != nil || stage != acpStageAwaitPrompt || res.ACPSessionID != "sess-fresh" {
			t.Fatalf("after fallback session/new = res=%+v stage=%v err=%v", res, stage, err)
		}
	})
}
