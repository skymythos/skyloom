package showcase

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"
)

// reply scripts one HTTP response of the stub gateway.
type reply struct {
	code   int
	state  string
	errMsg string
	result string
}

type stub struct {
	mu      sync.Mutex
	create  []reply
	get     []reply
	creates int
	gets    int
	keys    []string
}

func (s *stub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var script []reply
	var n int
	switch r.URL.Path {
	case CreatePath:
		var request struct {
			WorkspaceID  string         `json:"workspaceId"`
			DefinitionID string         `json:"definitionId"`
			Revision     uint64         `json:"revision"`
			Inputs       map[string]any `json:"inputs"`
		}
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if r.Method != http.MethodPost || decoder.Decode(&request) != nil || request.WorkspaceID != "ws" || request.DefinitionID != "flow" || request.Revision != 1 || request.Inputs["prompt"] != "demo prompt" {
			http.Error(w, "invalid Fusion create contract", 400)
			return
		}
		n, script = s.creates, s.create
		s.creates++
		s.keys = append(s.keys, r.Header.Get("Idempotency-Key"))
	case GetPath:
		if r.Method != http.MethodGet || r.URL.Query().Get("workspaceId") != "ws" || r.URL.Query().Get("runId") != "run-1" || r.URL.Query().Has("id") {
			http.Error(w, "invalid Fusion get contract", 400)
			return
		}
		n, script = s.gets, s.get
		s.gets++
	default:
		http.NotFound(w, r)
		return
	}
	rep := reply{code: http.StatusOK, state: "running"}
	if r.URL.Path == CreatePath {
		rep.state = "queued"
	}
	if n < len(script) {
		rep = script[n]
	}
	if rep.code != http.StatusOK {
		w.WriteHeader(rep.code)
		return
	}
	payload := map[string]any{
		"code": "ok",
		"data": map[string]string{
			"id": "run-1", "status": rep.state, "failure": rep.errMsg,
		},
	}
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == CreatePath {
		w.WriteHeader(http.StatusAccepted)
	}
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		panic(err)
	}
}

func (s *stub) counts() (int, int, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.creates, s.gets, append([]string(nil), s.keys...)
}

func newStub(t *testing.T, s *stub) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	return srv
}

func newEnv(t *testing.T) *testsuite.TestWorkflowEnvironment {
	t.Helper()
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	env.RegisterActivity(CreateRun)
	env.RegisterActivity(GetRun)
	return env
}

func isCanceled(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, workflow.ErrCanceled) || temporal.IsCanceledError(err) ||
		strings.Contains(strings.ToLower(err.Error()), "cancel")
}

func TestWorkflowSuccess(t *testing.T) {
	cases := []struct {
		name     string
		get      []reply
		wantGets int
	}{
		{"queued running succeeded", []reply{
			{code: http.StatusOK, state: "queued"},
			{code: http.StatusOK, state: "running"},
			{code: http.StatusOK, state: "succeeded", result: "final-payload"},
		}, 3},
		{"queued succeeded", []reply{
			{code: http.StatusOK, state: "queued"},
			{code: http.StatusOK, state: "succeeded", result: "final-payload"},
		}, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &stub{create: []reply{{code: http.StatusOK, state: "queued"}}, get: tc.get}
			srv := newStub(t, s)
			env := newEnv(t)
			env.ExecuteWorkflow(CoworkWorkflow, CreateInput{BaseURL: srv.URL, WorkspaceID: "ws", DefinitionID: "flow", Revision: 1, Inputs: map[string]any{"prompt": "demo prompt"}})
			if err := env.GetWorkflowError(); err != nil {
				t.Fatalf("workflow error: %v", err)
			}
			var result string
			if err := env.GetWorkflowResult(&result); err != nil {
				t.Fatalf("result: %v", err)
			}
			if result != "run-1" {
				t.Fatalf("result = %q, want run-1", result)
			}
			creates, gets, keys := s.counts()
			if creates != 1 || gets != tc.wantGets {
				t.Fatalf("creates=%d gets=%d, want 1/%d", creates, gets, tc.wantGets)
			}
			if len(keys) != 1 || keys[0] != IdempotencyKey("default-test-workflow-id:default-test-run-id") {
				t.Fatalf("idempotency keys = %v", keys)
			}
		})
	}
}

func TestHTTP503RetryPolicy(t *testing.T) {
	unavailable := reply{code: http.StatusServiceUnavailable}
	queued := reply{code: http.StatusOK, state: "queued"}
	succeeded := reply{code: http.StatusOK, state: "succeeded", result: "r"}
	cases := []struct {
		name     string
		get      []reply
		wantGets int
		wantErr  string
	}{
		{"single 503 then succeeded", []reply{unavailable, succeeded}, 2, ""},
		{"two 503s then succeeded", []reply{unavailable, unavailable, succeeded}, 3, ""},
		{"three 503s exhaust max attempts", []reply{unavailable, unavailable, unavailable}, 3, "http 503"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &stub{create: []reply{queued}, get: tc.get}
			srv := newStub(t, s)
			env := newEnv(t)
			env.ExecuteWorkflow(CoworkWorkflow, CreateInput{BaseURL: srv.URL, WorkspaceID: "ws", DefinitionID: "flow", Revision: 1, Inputs: map[string]any{"prompt": "demo prompt"}})
			creates, gets, keys := s.counts()
			if creates != 1 {
				t.Fatalf("POST count = %d, want 1", creates)
			}
			if gets != tc.wantGets {
				t.Fatalf("gets=%d, want %d", gets, tc.wantGets)
			}
			for _, k := range keys {
				if k != IdempotencyKey("default-test-workflow-id:default-test-run-id") {
					t.Fatalf("unstable idempotency key %q", k)
				}
			}
			err := env.GetWorkflowError()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("workflow error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestWorkflowFailedStatus(t *testing.T) {
	cases := []struct {
		name     string
		get      []reply
		wantErr  string
		wantGets int
	}{
		{"failed stops polling", []reply{
			{code: http.StatusOK, state: "running"},
			{code: http.StatusOK, state: "failed", errMsg: "run crashed: boom"},
		}, "boom", 2},
		{"canceled run status", []reply{
			{code: http.StatusOK, state: "canceled", errMsg: "user canceled"},
		}, "user canceled", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &stub{create: []reply{{code: http.StatusOK, state: "queued"}}, get: tc.get}
			srv := newStub(t, s)
			env := newEnv(t)
			env.ExecuteWorkflow(CoworkWorkflow, CreateInput{BaseURL: srv.URL, WorkspaceID: "ws", DefinitionID: "flow", Revision: 1, Inputs: map[string]any{"prompt": "demo prompt"}})
			err := env.GetWorkflowError()
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want containing %q", err, tc.wantErr)
			}
			creates, gets, _ := s.counts()
			if creates != 1 || gets != tc.wantGets {
				t.Fatalf("creates=%d gets=%d, want 1/%d", creates, gets, tc.wantGets)
			}
		})
	}
}

func TestWorkflowCancelDuringPoll(t *testing.T) {
	s := &stub{
		create: []reply{{code: http.StatusOK, state: "queued"}},
		get:    []reply{{code: http.StatusOK, state: "running"}},
	}
	srv := newStub(t, s)
	env := newEnv(t)
	env.RegisterDelayedCallback(func() { env.CancelWorkflow() }, 2500*time.Millisecond)
	env.ExecuteWorkflow(CoworkWorkflow, CreateInput{BaseURL: srv.URL, WorkspaceID: "ws", DefinitionID: "flow", Revision: 1, Inputs: map[string]any{"prompt": "demo prompt"}})
	if !env.IsWorkflowCompleted() {
		t.Fatal("workflow did not complete after cancellation")
	}
	if err := env.GetWorkflowError(); !isCanceled(err) {
		t.Fatalf("error = %v, want cancellation", err)
	}
	creates, gets, _ := s.counts()
	if creates != 1 {
		t.Fatalf("creates=%d, want 1", creates)
	}
	if gets < 1 || gets > 4 {
		t.Fatalf("gets=%d, want 1..4 (polling stops on cancel)", gets)
	}
}
