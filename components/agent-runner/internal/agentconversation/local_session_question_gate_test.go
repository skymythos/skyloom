package agentconversation

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type interactionProbe struct {
	mu              sync.Mutex
	owner           string
	revoked         bool
	rejectRelease   bool
	releaseStarted  chan struct{}
	releaseContinue chan struct{}
	calls           []native.SessionToolAuthorization
}

func (p *interactionProbe) handle(input native.SessionToolAuthorization) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, input)
	if p.revoked {
		return false
	}
	if p.rejectRelease && input.Phase == "release" {
		return false
	}
	if input.ToolName != native.SessionToolAskUser {
		return input.Phase == "" && p.owner == ""
	}
	if input.InteractionID == "" {
		return false
	}
	switch input.Phase {
	case "acquire":
		if p.owner != "" && p.owner != input.InteractionID {
			return false
		}
		p.owner = input.InteractionID
		return true
	case "check":
		return p.owner == input.InteractionID
	case "release":
		if p.owner != "" && p.owner != input.InteractionID {
			return false
		}
		p.owner = ""
		return true
	}
	return false
}
func (p *interactionProbe) snapshot() []native.SessionToolAuthorization {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]native.SessionToolAuthorization(nil), p.calls...)
}
func (p *interactionProbe) revoke() { p.mu.Lock(); defer p.mu.Unlock(); p.revoked = true }

func sessionGateAuthorization(t *testing.T, probe *interactionProbe) native.MCPServer {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "test-gate", Version: "1"}, nil)
	server.AddTool(&mcp.Tool{Name: native.SessionToolsAuthorizeToolName, InputSchema: json.RawMessage(`{"type":"object","required":["toolName"],"properties":{"toolName":{"type":"string"},"phase":{"type":"string"},"interactionId":{"type":"string"}}}`)}, func(_ context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var input native.SessionToolAuthorization
		_ = json.Unmarshal(request.Params.Arguments, &input)
		if input.Phase == "release" && probe.releaseStarted != nil {
			close(probe.releaseStarted)
			<-probe.releaseContinue
		}
		allowed := probe.handle(input)
		output := map[string]bool{"allowed": allowed}
		return &mcp.CallToolResult{StructuredContent: output, Content: []mcp.Content{&mcp.TextContent{Text: `{}`}}}, nil
	})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true})
	httpServer := httptest.NewServer(handler)
	t.Cleanup(httpServer.Close)
	return native.MCPServer{Name: native.SessionToolsAuthorizationServerName, URL: httpServer.URL, Headers: []native.HTTPHeader{{Name: "Authorization", Value: "Bearer test"}}}
}

func assertInteractionPhases(t *testing.T, calls []native.SessionToolAuthorization, expectCheck bool) {
	t.Helper()
	if len(calls) < 2 || calls[0].Phase != "acquire" || calls[len(calls)-1].Phase != "release" || calls[0].InteractionID == "" {
		t.Fatalf("bad phases: %+v", calls)
	}
	id := calls[0].InteractionID
	checked := false
	for _, call := range calls {
		if call.ToolName != native.SessionToolAskUser || call.InteractionID != id {
			t.Fatalf("mismatched interaction: %+v", calls)
		}
		if call.Phase == "check" {
			checked = true
		}
	}
	if expectCheck && !checked {
		t.Fatalf("missing heartbeat check: %+v", calls)
	}
}

func TestLocalQuestionInteractionReleasePaths(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"answer", "cancel", "revoke", "create-failure", "release-failure"} {
		t.Run(mode, func(t *testing.T) {
			store, server, run, _ := localSessionToolFixture(t, false)
			probe := &interactionProbe{rejectRelease: mode == "release-failure"}
			run.SessionTools.Tools = []string{native.SessionToolAskUser}
			run.SessionTools.Authorization = sessionGateAuthorization(t, probe)
			request, closeTools, err := server.openLocalSessionTools(t.Context(), run)
			if err != nil {
				t.Fatal(err)
			}
			defer closeTools()
			client := sessionToolClient(t, request.MCPServers[0])
			if mode == "create-failure" {
				out, e := client.CallTool(t.Context(), &mcp.CallToolParams{Name: native.SessionToolAskUser, Arguments: map[string]any{"message": " ", "schema": map[string]any{"type": "object", "properties": map[string]any{"choice": map[string]any{"type": "string"}}}}})
				if e != nil || out == nil || !out.IsError {
					t.Fatalf("invalid question accepted: %+v %v", out, e)
				}
				assertInteractionPhases(t, probe.snapshot(), false)
				return
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			result := make(chan questionCall, 1)
			go func() { value, e := askLocalQuestion(ctx, client); result <- questionCall{value, e} }()
			pending := pendingLocalQuestion(t, store, run)
			switch mode {
			case "answer", "release-failure":
				_, err = store.RespondQuestion(t.Context(), run.WorkspaceID, run.ConversationID, uq.RespondRequest{QuestionID: pending.ID, Action: uq.ActionAccept, Answers: json.RawMessage(`{"choice":"a"}`), ExpectedRevision: pending.Revision, IdempotencyKey: "answer-gate"})
				if err != nil {
					t.Fatal(err)
				}
			case "cancel":
				cancel()
			case "revoke":
				probe.revoke()
			}
			select {
			case got := <-result:
				if mode == "answer" && (got.err != nil || got.result == nil || got.result.IsError) {
					t.Fatalf("answer failed %+v %v", got.result, got.err)
				}
				if mode != "answer" && got.err == nil && got.result != nil && !got.result.IsError {
					t.Fatal("interrupted call succeeded")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("question did not finish")
			}
			testConvPollUntil(t, 3*time.Second, 10*time.Millisecond, func() bool {
				calls := probe.snapshot()
				if len(calls) > 0 && calls[len(calls)-1].Phase == "release" {
					assertInteractionPhases(t, calls, mode == "answer" || mode == "revoke" || mode == "release-failure")
					return true
				}
				return false
			}, func() {
				t.Fatal("release not attempted")
			})
		})
	}
}

func TestInteractionProbeRejectsWrongOwner(t *testing.T) {
	t.Parallel()
	p := &interactionProbe{}
	if !p.handle(native.SessionToolAuthorization{ToolName: native.SessionToolAskUser, InteractionID: "one", Phase: "acquire"}) || p.handle(native.SessionToolAuthorization{ToolName: native.SessionToolAskUser, InteractionID: "other", Phase: "release"}) || p.handle(native.SessionToolAuthorization{ToolName: native.SessionToolAskUser, InteractionID: "other", Phase: "check"}) {
		t.Fatal("interaction identity not fenced")
	}
}
