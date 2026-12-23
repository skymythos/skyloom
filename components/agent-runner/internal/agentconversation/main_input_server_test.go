package agentconversation

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc/metadata"
)

type inputExecutorFixture struct {
	mu                   sync.Mutex
	started              chan struct{}
	emit                 func(native.Event) error
	sequence             uint64
	submissions, queries int
	unknown              bool
	inputs               []native.InputRequest
}

func (e *inputExecutorFixture) Run(ctx context.Context, _ native.RunRequest, emit func(native.Event) error) error {
	e.mu.Lock()
	e.emit = emit
	e.sequence = 1
	e.mu.Unlock()
	if err := emit(native.Event{Sequence: 1, Kind: "session", NativeSessionID: "native-controlled"}); err != nil {
		return err
	}
	close(e.started)
	<-ctx.Done()
	return ctx.Err()
}
func (*inputExecutorFixture) Permission(context.Context, native.PermissionResponse) error { return nil }
func (e *inputExecutorFixture) Steer(_ context.Context, q native.InputRequest) (native.InputReceipt, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.inputs = append(e.inputs, q)
	if q.QueryOnly {
		e.queries++
	} else {
		e.submissions++
	}
	state := api.MainInputAccepted
	if e.unknown {
		state = api.MainInputUnknown
	}
	return native.InputReceipt{InputID: q.InputID, State: state}, nil
}
func (e *inputExecutorFixture) consume(id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.sequence++
	return e.emit(native.Event{Sequence: e.sequence, Kind: "input", InputID: id, InputState: api.MainInputDelivered})
}

func mainServerFixture(t *testing.T, unknown bool) (*Server, *inputExecutorFixture, api.Conversation, api.Acceptance) {
	t.Helper()
	s := openTest(t)
	p := createProjectFixture(t, s, "server-main-project")
	c := fixture("server-main").Conversation
	c.ProjectID, c.ProjectRole, c.RuntimeID, c.EnvironmentGeneration = p.ID, "main", "pi", 7
	var err error
	c, err = s.Prepare(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	e := &inputExecutorFixture{started: make(chan struct{}), unknown: unknown}
	server, err := NewServer(t.Context(), s, 7, e)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	a := callMainInput(t, server, c, "original")
	select {
	case <-e.started:
	case <-time.After(3 * time.Second):
		t.Fatal("native execution did not start")
	}
	return server, e, c, a
}
func mainServerContext(t *testing.T) context.Context {
	return metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
}
func callMainInput(t *testing.T, s *Server, c api.Conversation, id string) api.Acceptance {
	t.Helper()
	q := mainInputCandidate(c, id)
	n := native.RunRequest{WorkspaceID: c.WorkspaceID, ConversationID: c.ID, TurnID: q.Turn.ID, RuntimeID: c.RuntimeID, RuntimeGeneration: 7, Prompt: q.Message.Text, ActionMode: c.ActionMode}
	response, err := s.Call(mainServerContext(t), &api.Request{Operation: api.OperationMainInputAccept, WorkspaceID: c.WorkspaceID, IdempotencyKey: id, Accept: &q, Native: &n})
	if err != nil || response.Error != "" {
		t.Fatalf("main input RPC: %+v %v", response, err)
	}
	var accepted api.Acceptance
	if err = json.Unmarshal(response.Data, &accepted); err != nil {
		t.Fatal(err)
	}
	return accepted
}

func testConvPollUntil(t *testing.T, timeout, interval time.Duration, check func() bool, onTimeout func()) {
	t.Helper()
	if check() {
		return
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if check() {
				return
			}
		case <-timer.C:
			if check() {
				return
			}
			onTimeout()
			return
		}
	}
}

func waitMainInputState(t *testing.T, s *Store, c api.Conversation, id, want string) api.MainInputReceipt {
	t.Helper()
	var receipt api.MainInputReceipt
	testConvPollUntil(t, 4*time.Second, 10*time.Millisecond, func() bool {
		r, _, _, err := s.mainInput(t.Context(), c.WorkspaceID, c.ID, id)
		if err == nil && r.State == want {
			receipt = r
			return true
		}
		return false
	}, func() {
		r, _, _, err := s.mainInput(t.Context(), c.WorkspaceID, c.ID, id)
		t.Fatalf("input state want=%s got=%+v error=%v", want, r, err)
	})
	return receipt
}

// 正式Server/SQLite准入、投递与回执链；受控Executor只替代原生进程。
func TestMainInputServerPersistsBeforeNativeAcknowledgementAndNeverStartsSecondTurn(t *testing.T) {
	t.Parallel()
	s, e, c, original := mainServerFixture(t, false)
	a := callMainInput(t, s, c, "supplement")
	if a.MainInput == nil || a.Turn.ID != original.Turn.ID {
		t.Fatalf("separate execution: %+v", a)
	}
	waitMainInputState(t, s.store, c, a.MainInput.ID, api.MainInputAccepted)
	callMainInput(t, s, c, "supplement")
	if err := e.consume(a.MainInput.ID); err != nil {
		t.Fatal(err)
	}
	waitMainInputState(t, s.store, c, a.MainInput.ID, api.MainInputDelivered)
	d, err := s.store.Detail(t.Context(), c.WorkspaceID, c.ID)
	if err != nil || len(d.Turns) != 1 || len(d.Messages) != 2 {
		t.Fatalf("duplicate execution: %+v %v", d, err)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.submissions != 1 {
		t.Fatalf("replayed native input: %d", e.submissions)
	}
}

func TestMainInputServerUnknownDeliveryOnlyQueriesOriginalIdentity(t *testing.T) {
	t.Parallel()
	s, e, c, _ := mainServerFixture(t, true)
	a := callMainInput(t, s, c, "uncertain")
	waitMainInputState(t, s.store, c, a.MainInput.ID, api.MainInputUnknown)
	testConvPollUntil(t, 3*time.Second, 10*time.Millisecond, func() bool {
		e.mu.Lock()
		q, n := e.queries, e.submissions
		e.mu.Unlock()
		if q > 0 {
			if n != 1 {
				t.Fatalf("unknown resent %d times", n)
			}
			return true
		}
		return false
	}, func() {
		t.Fatal("no status query")
	})
	r, _, turn, err := s.store.mainInput(t.Context(), c.WorkspaceID, c.ID, a.MainInput.ID)
	if err != nil || r.State != api.MainInputUnknown || turn.Status != "running" {
		t.Fatalf("unknown altered execution: %+v %+v %v", r, turn, err)
	}
}

func TestMainInputServerDedicatedStopPersistsScopeAndUnconsumedInput(t *testing.T) {
	t.Parallel()
	s, _, c, original := mainServerFixture(t, false)
	a := callMainInput(t, s, c, "pending")
	waitMainInputState(t, s.store, c, a.MainInput.ID, api.MainInputAccepted)
	_, _, turn, err := s.store.mainInput(t.Context(), c.WorkspaceID, c.ID, a.MainInput.ID)
	if err != nil {
		t.Fatal(err)
	}
	response, err := s.Call(mainServerContext(t), &api.Request{Operation: api.OperationMainTurnStop, WorkspaceID: c.WorkspaceID, ConversationID: c.ID, TurnID: original.Turn.ID, ExpectedRevision: turn.Revision})
	if err != nil || response.Error != "" {
		t.Fatalf("main stop: %+v %v", response, err)
	}
	waitMainInputState(t, s.store, c, a.MainInput.ID, api.MainInputUnknown)
	d, err := s.store.Detail(t.Context(), c.WorkspaceID, c.ID)
	if err != nil || !d.Turns[0].MainInputStop || d.Turns[0].Status != "canceled" {
		t.Fatalf("stop scope: %+v %v", d.Turns, err)
	}
	if _, err = s.Call(metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "other", "x-fusion-runtime-generation", "7")), &api.Request{Operation: api.OperationMainTurnStop, WorkspaceID: c.WorkspaceID, ConversationID: c.ID, TurnID: turn.ID}); err == nil {
		t.Fatal("foreign stop accepted")
	}
}
