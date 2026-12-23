package application

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
)

type memberModelBridgeFunc func(context.Context, string, string, string, agentbotv1.Model) (agentbotv1.Model, func(), error)

func (f memberModelBridgeFunc) Open(ctx context.Context, w, c, t string, m agentbotv1.Model) (agentbotv1.Model, func(), error) {
	return f(ctx, w, c, t, m)
}
func TestMemberModelGrantClosesScopedModelAtTerminal(t *testing.T) {
	t.Parallel()
	var opened, closed atomic.Int32
	var executionCtx context.Context
	grants := newMemberModelGrants(memberModelBridgeFunc(func(ctx context.Context, w, c, id string, model agentbotv1.Model) (agentbotv1.Model, func(), error) {
		opened.Add(1)
		executionCtx = ctx
		if w != "w" || c != "c" || id != "invoke" || model.APIKey != "upstream-private" || model.ContextWindowTokens != 200000 {
			t.Fatal("scope not frozen")
		}
		model.APIKey = "scoped-token"
		model.BaseURL = "http://control-plane/internal/model"
		return model, func() { closed.Add(1) }, nil
	}))
	wire := managedrole.StartRequest{WorkspaceID: "w", ConversationID: "c", InvocationID: "invoke", Model: managedrole.Model{APIKey: "upstream-private", Capabilities: modelv1.Capabilities{ContextWindowTokens: 200000}}}
	access := runtimeAccess{Generation: 7}
	model, retained, close, err := grants.open("user", wire, access)
	if err != nil || !retained || model.APIKey == wire.Model.APIKey {
		t.Fatal("bridge not retained")
	}
	defer close()
	same, retained, _, err := grants.open("user", wire, access)
	if err != nil || retained || same.APIKey != model.APIKey || opened.Load() != 1 {
		t.Fatal("idempotent grant not reused")
	}
	grants.bind(wire, managedrole.Execution{ExecutionID: "execution", State: managedrole.StateWorking})
	grants.bind(wire, managedrole.Execution{ExecutionID: "execution", State: managedrole.StateInputRequired})
	if executionCtx.Err() != nil || closed.Load() != 0 {
		t.Fatal("approval waiting closed active model grant")
	}
	grants.terminal("foreign", "c", "execution")
	if executionCtx.Err() != nil {
		t.Fatal("foreign scope revoked grant")
	}
	grants.terminal("w", "c", "execution")
	close()
	if executionCtx.Err() == nil || closed.Load() != 1 {
		t.Fatalf("bridge=%d", closed.Load())
	}
}

func TestMemberGrantRevocationCancelsExecutionWithOwnerAndGeneration(t *testing.T) {
	t.Parallel()
	canceled := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request managedrole.GetRequest
		if r.Method != "POST" || r.URL.Path != managedrole.CancelPath || r.Header.Get("X-Forwarded-User") != "user" || r.Header.Get("X-Fusion-Runtime-Generation") != "7" || json.NewDecoder(r.Body).Decode(&request) != nil || request.ExecutionID != "execution" || request.ConversationID != "c" {
			t.Error("cancellation lost scope")
		}
		canceled <- struct{}{}
		w.WriteHeader(202)
	}))
	defer server.Close()
	grants := newMemberModelGrants(memberModelBridgeFunc(func(ctx context.Context, _, _, _ string, model agentbotv1.Model) (agentbotv1.Model, func(), error) {
		return model, func() {}, nil
	}))
	grants.authorize = func(context.Context, string, string, string, string) error { return errors.New("permission revoked") }
	wire := managedrole.StartRequest{WorkspaceID: "w", ConversationID: "c", InvocationID: "invoke", ActionMode: "automatic"}
	_, _, close, err := grants.open("user", wire, runtimeAccess{BaseURL: server.URL, Generation: 7})
	if err != nil {
		t.Fatal(err)
	}
	defer close()
	grants.bind(wire, managedrole.Execution{ExecutionID: "execution", State: managedrole.StateWorking})
	select {
	case <-canceled:
	case <-time.After(4 * time.Second):
		t.Fatal("revoked member kept running")
	}
}

func TestMemberLearningKeepsBoundedGrantAndStillHonorsCancellation(t *testing.T) {
	t.Parallel()
	var closed atomic.Int32
	grants := newMemberModelGrants(memberModelBridgeFunc(func(_ context.Context, _, _, _ string, m agentbotv1.Model) (agentbotv1.Model, func(), error) {
		return m, func() { closed.Add(1) }, nil
	}))
	wire := managedrole.StartRequest{WorkspaceID: "w", ConversationID: "c", InvocationID: "i"}
	_, _, close, err := grants.open("user", wire, runtimeAccess{Generation: 7})
	if err != nil {
		t.Fatal(err)
	}
	defer close()
	grants.bind(wire, managedrole.Execution{ExecutionID: "e", State: managedrole.StateCompleted, LearningPending: true})
	grants.learningTerminal("w", "c", "e")
	if closed.Load() != 0 {
		t.Fatal("learning lost its model grant before completion")
	}
	grants.mu.Lock()
	scheduled := grants.grants["w\x00c\x00i"].learningCloseScheduled
	grants.mu.Unlock()
	if !scheduled {
		t.Fatal("terminal learning did not schedule bounded grant closure")
	}
	grants.terminal("w", "c", "e")
	if closed.Load() != 1 {
		t.Fatal("explicit cancellation did not close learning grant")
	}
}
