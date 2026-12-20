package acpdriver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	dag "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func memberBridgeFixture(t *testing.T, reply func(string) string) (*native.MCPServer, *[]string, *sync.Mutex) {
	t.Helper()
	calls := []string{}
	mu := &sync.Mutex{}
	server := mcp.NewServer(&mcp.Implementation{Name: "member-fixture", Version: "v1"}, nil)
	server.AddTool(&mcp.Tool{Name: "skymythos_task_members__v1", InputSchema: json.RawMessage(`{"type":"object"}`)}, func(_ context.Context, q *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args struct{ Action, MessageID, Text string }
		if json.Unmarshal(q.Params.Arguments, &args) != nil {
			t.Error("invalid member request")
		}
		mu.Lock()
		calls = append(calls, args.Action)
		mu.Unlock()
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: reply(args.Action)}}}, nil
	})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer private-member-token" {
			t.Error("member grant missing")
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(httpServer.Close)
	return &native.MCPServer{Name: "members", URL: httpServer.URL, Headers: []native.HTTPHeader{{Name: "Authorization", Value: "Bearer private-member-token"}}}, &calls, mu
}
func TestIndependentMemberBridgeObservesReceiptsWithoutLeakingGrant(t *testing.T) {
	server, calls, mu := memberBridgeFixture(t, func(action string) string {
		if action == "start" {
			return `{"status":"working","members":[]}`
		}
		return `{"status":"ready","members":[{"name":"Reviewer","status":"ready","text":"checked"}]}`
	})
	events := []dag.Event{}
	d := &Driver{config: Config{Emit: func(e dag.Event) { events = append(events, e) }}}
	active := &activeSession{id: "primary"}
	text, err := d.executeComposerMembers(t.Context(), active, dag.StageRequest{TaskID: "task", Stage: dag.Stage{ID: "code"}, Attempt: 2, SessionMessageID: "one"}, server, "user text")
	if err != nil || !strings.Contains(text, "checked") || len(events) != 2 || events[0].SessionID != "primary" || events[1].Type != "session.members.completed" {
		t.Fatal(text, events, err)
	}
	raw, _ := json.Marshal(events)
	if strings.Contains(string(raw), "private-member-token") || strings.Contains(string(raw), server.URL) {
		t.Fatal("transient member grant leaked into journal")
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(*calls, ",") != "start,observe" {
		t.Fatal(*calls)
	}
}
func TestInvalidMemberReceiptCancelsThroughFreshAuthenticatedConnection(t *testing.T) {
	server, calls, mu := memberBridgeFixture(t, func(action string) string {
		if action == "cancel" {
			return `{"status":"ready","members":[]}`
		}
		return `not-json`
	})
	d := &Driver{}
	if _, err := d.executeComposerMembers(t.Context(), &activeSession{id: "primary"}, dag.StageRequest{SessionMessageID: "one"}, server, "text"); err == nil {
		t.Fatal("invalid receipt was accepted")
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(*calls, ",") != "start,cancel" {
		t.Fatal("failed members were not canceled", *calls)
	}
}
func TestMemberResultParserRejectsOversizeAndUnsupportedStatus(t *testing.T) {
	result := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: strings.Repeat("x", (128<<10)+1)}}}
	if _, _, err := memberResultBody(result); err == nil {
		t.Fatal("oversized receipt accepted")
	}
	d := &Driver{}
	if text, err := d.executeComposerMembers(t.Context(), nil, dag.StageRequest{}, nil, "text"); err != nil || text != "" {
		t.Fatal(text, err)
	}
}

func TestComposerMemberContextHonorsUpstreamDeadlineAndGenerousFallback(t *testing.T) {
	t.Run("inherits long upstream deadline", func(t *testing.T) {
		parent, parentCancel := context.WithTimeout(context.Background(), 45*time.Minute)
		defer parentCancel()
		wantDeadline, _ := parent.Deadline()

		callCtx, cancel, httpTimeout := composerMemberContext(parent)
		defer cancel()

		gotDeadline, ok := callCtx.Deadline()
		if !ok || !gotDeadline.Equal(wantDeadline) {
			t.Fatalf("deadline = %v (%v), want %v", gotDeadline, ok, wantDeadline)
		}
		if httpTimeout < 44*time.Minute || httpTimeout > 45*time.Minute {
			t.Fatalf("httpTimeout = %v, want ~45m", httpTimeout)
		}
		if got := memberHTTPClient(nil, httpTimeout).Timeout; got != httpTimeout {
			t.Fatalf("client timeout = %v, want %v", got, httpTimeout)
		}
		cancel()
		if callCtx.Err() == nil || parent.Err() != nil {
			t.Fatalf("cancel should only cancel callCtx: call=%v parent=%v", callCtx.Err(), parent.Err())
		}
	})

	t.Run("falls back to generous default without deadline", func(t *testing.T) {
		before := time.Now()
		callCtx, cancel, httpTimeout := composerMemberContext(context.Background())
		defer cancel()

		deadline, ok := callCtx.Deadline()
		if !ok {
			t.Fatal("expected fallback deadline")
		}
		remaining := time.Until(deadline)
		if remaining < defaultComposerMemberTimeout-time.Minute || deadline.Sub(before) > defaultComposerMemberTimeout+time.Minute {
			t.Fatalf("fallback remaining = %v, want ~%v", remaining, defaultComposerMemberTimeout)
		}
		if httpTimeout != defaultComposerMemberTimeout {
			t.Fatalf("httpTimeout = %v, want %v", httpTimeout, defaultComposerMemberTimeout)
		}
		if got := memberHTTPClient(nil, httpTimeout).Timeout; got < defaultComposerMemberTimeout {
			t.Fatalf("client timeout = %v, want >= %v", got, defaultComposerMemberTimeout)
		}
	})
}
