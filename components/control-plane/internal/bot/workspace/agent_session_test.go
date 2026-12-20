package conversationworkspace

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
)

func TestAgentSessionTransportPinsOwnerAndClosesScopedModel(t *testing.T) {
	var modelReleased atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != agentbotv1.RunPath || r.Header.Get("X-Forwarded-User") != "user-1" || r.Header.Get("X-Fusion-Runtime-Generation") != "7" {
			t.Error("session control lost its authorized route")
		}
		var request agentbotv1.RunRequest
		if json.NewDecoder(r.Body).Decode(&request) != nil || request.RuntimeGeneration != 7 || request.Model.APIKey != "bridge-only" || request.Model.BaseURL != "http://control-plane/bridge/v1" || request.Model.ContextWindowTokens != 200000 {
			t.Error("invalid frozen session request")
		}
		encoder := json.NewEncoder(w)
		_ = encoder.Encode(agentbotv1.Event{Sequence: 1, Kind: "message", Text: "local output"})
		w.(http.Flusher).Flush()
		_ = encoder.Encode(agentbotv1.Event{Sequence: 2, Kind: "completed", Text: "local output"})
	}))
	defer server.Close()
	service, err := New(Config{AgentSessionModels: agentModelBridgeFunc(func(ctx context.Context, workspaceID, conversationID, turnID string, model agentbotv1.Model) (agentbotv1.Model, func(), error) {
		if _, bounded := ctx.Deadline(); bounded {
			t.Error("unlimited session received an execution deadline")
		}
		if workspaceID != "workspace-1" || conversationID != "conversation-1" || turnID != "turn-1" || model.APIKey != "fixture-only" || model.ContextWindowTokens != 200000 {
			t.Fatal("model bridge lost frozen Turn authority")
		}
		model.BaseURL, model.APIKey = "http://control-plane/bridge/v1", "bridge-only"
		return model, func() { modelReleased.Store(true) }, nil
	}), ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
		return RuntimeAccess{RuntimeEndpoint: RuntimeEndpoint{BaseURL: server.URL, Generation: 7}}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	var events []agentbotv1.Event
	err = service.RunAgentSession(t.Context(), memberPrincipal(), agentbotv1.RunRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", TurnID: "turn-1", RuntimeID: "codex", TimeoutSeconds: 0, Model: agentbotv1.Model{APIKey: "fixture-only", Capabilities: modelv1.Capabilities{ContextWindowTokens: 200000}}}, func(e agentbotv1.Event) error { events = append(events, e); return nil })
	if err != nil || len(events) != 2 || !modelReleased.Load() {
		t.Fatalf("events=%d modelReleased=%v err=%v", len(events), modelReleased.Load(), err)
	}
}

type agentModelBridgeFunc func(context.Context, string, string, string, agentbotv1.Model) (agentbotv1.Model, func(), error)

func (f agentModelBridgeFunc) Open(ctx context.Context, workspaceID, conversationID, turnID string, model agentbotv1.Model) (agentbotv1.Model, func(), error) {
	return f(ctx, workspaceID, conversationID, turnID, model)
}

func TestAgentSessionTransportRejectsIncompleteAndOutOfOrderStreams(t *testing.T) {
	for _, events := range [][]agentbotv1.Event{
		{{Sequence: 1, Kind: "message", Text: "partial"}},
		{{Sequence: 2, Kind: "completed", Text: "wrong sequence"}},
		{{Sequence: 1, Kind: "completed"}, {Sequence: 2, Kind: "message"}},
		{{Sequence: 1, Kind: "unknown"}},
		{{Sequence: 1, Kind: "configuration", Configuration: &agentbotv1.SessionConfiguration{CurrentWorkMode: "unsafe", WorkModes: []agentbotv1.WorkModeOption{{ID: "default", Name: "Default"}}}}},
		{{Sequence: 1, Kind: "configuration", Configuration: &agentbotv1.SessionConfiguration{CurrentWorkMode: "plan", WorkModes: []agentbotv1.WorkModeOption{{ID: "plan", Name: "Plan"}, {ID: "plan", Name: "Again"}}}}},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, e := range events {
				_ = json.NewEncoder(w).Encode(e)
			}
		}))
		err := newTestService(t, server.URL).RunAgentSession(t.Context(), memberPrincipal(), agentbotv1.RunRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", TurnID: "turn-1", TimeoutSeconds: 5}, func(agentbotv1.Event) error { return nil })
		server.Close()
		if !errors.Is(err, ErrUnavailable) {
			t.Fatalf("accepted invalid stream: %+v err=%v", events, err)
		}
	}
}

func TestAgentSessionConfigurationAcceptsOnlyKnownUniqueCurrentMode(t *testing.T) {
	valid := agentbotv1.Event{Kind: "configuration", Configuration: &agentbotv1.SessionConfiguration{CurrentWorkMode: "plan", WorkModes: []agentbotv1.WorkModeOption{{ID: "default", Name: "Default"}, {ID: "plan", Name: "Plan"}}}}
	if !validAgentEvent(valid) {
		t.Fatal("valid work mode snapshot was rejected")
	}
	for _, event := range []agentbotv1.Event{
		{Kind: "configuration", Configuration: &agentbotv1.SessionConfiguration{CurrentWorkMode: "unsafe", WorkModes: []agentbotv1.WorkModeOption{{ID: "default", Name: "Default"}}}},
		{Kind: "configuration", Configuration: &agentbotv1.SessionConfiguration{CurrentWorkMode: "plan", WorkModes: []agentbotv1.WorkModeOption{{ID: "plan", Name: "Plan"}, {ID: "plan", Name: "Again"}}}},
	} {
		if validAgentEvent(event) {
			t.Fatalf("accepted invalid configuration: %#v", event.Configuration)
		}
	}
}

func TestAgentSessionCancellationClosesNativeStream(t *testing.T) {
	closed := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(agentbotv1.Event{Sequence: 1, Kind: "message", Text: "running"})
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(closed)
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(t.Context())
	err := newTestService(t, server.URL).RunAgentSession(ctx, memberPrincipal(), agentbotv1.RunRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", TurnID: "turn-1", TimeoutSeconds: 0}, func(agentbotv1.Event) error { cancel(); return nil })
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("native execution stream remained alive")
	}
}

func TestAgentSessionRejectsCrossWorkspaceBeforeResolvingRuntime(t *testing.T) {
	called := false
	s, _ := New(Config{ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
		called = true
		return RuntimeAccess{}, ErrUnavailable
	}})
	err := s.RunAgentSession(t.Context(), memberPrincipal(), agentbotv1.RunRequest{WorkspaceID: "foreign", ConversationID: "conversation-1", TurnID: "turn-1", TimeoutSeconds: 5}, func(agentbotv1.Event) error { return nil })
	if !errors.Is(err, ErrForbidden) || called {
		t.Fatalf("authorization err=%v called=%v", err, called)
	}
}

func TestAgentSessionRejectsInvalidExecutionTimeouts(t *testing.T) {
	for _, seconds := range []int{-1, 3601} {
		called := false
		s, err := New(Config{ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
			called = true
			return RuntimeAccess{}, ErrUnavailable
		}})
		if err != nil {
			t.Fatal(err)
		}
		err = s.RunAgentSession(t.Context(), memberPrincipal(), agentbotv1.RunRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", TurnID: "turn-1", TimeoutSeconds: seconds}, func(agentbotv1.Event) error { return nil })
		if !errors.Is(err, ErrInvalid) || called {
			t.Fatalf("timeout=%d: err=%v resolved=%v", seconds, err, called)
		}
	}
}

func TestAgentSidecarUsesShortLivedBridgeAndClosesOnCancellation(t *testing.T) {
	closed := make(chan struct{})
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != agentbotv1.SidecarRunPath || r.Header.Get("X-Forwarded-User") != "user-1" {
			t.Error("sidecar lost private route or owner")
		}
		var request agentbotv1.SidecarRunRequest
		if json.NewDecoder(r.Body).Decode(&request) != nil || request.RuntimeGeneration != 7 || request.Model.APIKey != "bridge-only" || len(request.History) != 1 {
			t.Error("sidecar lost frozen request")
		}
		_ = json.NewEncoder(w).Encode(agentbotv1.Event{Sequence: 1, Kind: "message", Text: "partial"})
		w.(http.Flusher).Flush()
		close(started)
		<-r.Context().Done()
		close(closed)
	}))
	defer server.Close()
	var modelClosed atomic.Bool
	service, _ := New(Config{AgentSessionModels: agentModelBridgeFunc(func(_ context.Context, _, _, requestID string, model agentbotv1.Model) (agentbotv1.Model, func(), error) {
		if requestID != "sidecar-1" {
			t.Fatalf("bridge request id=%q", requestID)
		}
		model.APIKey = "bridge-only"
		return model, func() { modelClosed.Store(true) }, nil
	}), ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
		return RuntimeAccess{RuntimeEndpoint: RuntimeEndpoint{BaseURL: server.URL, Generation: 7}}, nil
	}})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := service.RunAgentSidecar(ctx, memberPrincipal(), agentbotv1.SidecarRunRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", RequestID: "sidecar-1", RuntimeID: "codex", Prompt: "explain", TimeoutSeconds: 5, History: []agentbotv1.SidecarMessage{{Role: "user", Text: "parent"}}})
		done <- err
	}()
	<-started
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("sidecar cancellation=%v", err)
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("native sidecar remained alive")
	}
	if !modelClosed.Load() {
		t.Fatal("scoped model bridge was not closed")
	}
}

func TestAgentSidecarRejectsUnavailableModelBridge(t *testing.T) {
	service, _ := New(Config{ResolveRuntime: func(context.Context, iam.Principal) (RuntimeAccess, error) {
		return RuntimeAccess{RuntimeEndpoint: RuntimeEndpoint{BaseURL: "http://127.0.0.1:1", Generation: 1}}, nil
	}})
	_, err := service.RunAgentSidecar(t.Context(), memberPrincipal(), agentbotv1.SidecarRunRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", RequestID: "sidecar-1", RuntimeID: "codex", Prompt: "explain", TimeoutSeconds: 5})
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err=%v", err)
	}
}
