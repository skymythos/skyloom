package agentsession

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"testing"

	acpbot "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/acp"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/port"
	harness "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness/acp"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	acp "github.com/coder/acp-go-sdk"
)

type steeringAgent struct {
	acp.Agent
	mu    sync.Mutex
	calls []map[string]any
	reply map[string]any
	fail  bool
}

func (a *steeringAgent) HandleExtensionMethod(_ context.Context, method string, body json.RawMessage) (any, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var fields map[string]any
	if err := json.Unmarshal(body, &fields); err != nil {
		return nil, err
	}
	fields["method"] = method
	a.calls = append(a.calls, fields)
	if a.fail {
		return nil, errors.New("controlled lost response")
	}
	return a.reply, nil
}
func steeringFixture(t *testing.T) (*Manager, *runtime, *steeringAgent, native.InputRequest) {
	t.Helper()
	a := &steeringAgent{reply: map[string]any{"inputId": "input-1", "state": "accepted"}}
	cr, aw := io.Pipe()
	ar, cw := io.Pipe()
	acp.NewAgentSideConnection(a, aw, ar)
	rt := &runtime{runtimeID: "pi", sessionID: "native-1", current: &activeTurn{id: "turn-1"}}
	conn := acp.NewClientSideConnection(steeringCallbacks(rt), cw, cr)
	t.Cleanup(func() { _ = cw.Close(); _ = aw.Close(); _ = cr.Close(); _ = ar.Close() })
	rt.session = steeringPort{runtime: rt, connection: conn}
	m := &Manager{cfg: Config{OwnerID: "owner", Generation: 7}, live: map[string]*runtime{key("ws", "conv"): rt}}
	in := native.InputRequest{WorkspaceID: "ws", ConversationID: "conv", TurnID: "turn-1", InputID: "input-1", Text: "next direction", RuntimeGeneration: 7}
	return m, rt, a, in
}
func TestSteeringTargetsCurrentPiWithoutCreatingOrCancellingPrompt(t *testing.T) {
	t.Parallel()
	m, _, a, in := steeringFixture(t)
	got, err := m.Steer(t.Context(), "owner", 7, in)
	if err != nil || got.InputID != in.InputID || got.State != "accepted" {
		t.Fatal(got, err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.calls) != 1 || a.calls[0]["method"] != "_fusion/steer" || a.calls[0]["turnId"] != "turn-1" || a.calls[0]["sessionId"] != "native-1" {
		t.Fatal(a.calls)
	}
}

func TestSteeringRejectsForeignOrInactiveTargetsBeforeCallingCLI(t *testing.T) {
	for _, scenario := range []string{"owner", "generation", "runtime-generation", "invalid-id", "old-turn", "not-running", "unsupported", "closed", "cancelled-context", "authorization"} {
		t.Run(scenario, func(t *testing.T) {
			m, rt, a, in := steeringFixture(t)
			owner, generation := "owner", uint64(7)
			switch scenario {
			case "owner":
				owner = "foreign"
			case "generation":
				generation++
			case "runtime-generation":
				in.RuntimeGeneration++
			case "invalid-id":
				in.WorkspaceID = "../foreign"
			case "old-turn":
				in.TurnID = "old-turn"
			case "not-running":
				rt.current = nil
			case "unsupported":
				rt.runtimeID = "codex"
			case "closed":
				m.closed = true
			case "cancelled-context":
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				rt.current.ctx = ctx
			case "authorization":
				m.cfg.AuthorizeConversation = func(context.Context, string, string) error { return errors.New("forbidden") }
			}
			if _, err := m.Steer(t.Context(), owner, generation, in); err == nil {
				t.Fatal("foreign input admitted")
			}
			a.mu.Lock()
			defer a.mu.Unlock()
			if len(a.calls) != 0 {
				t.Fatalf("rejected request touched CLI: %+v", a.calls)
			}
		})
	}
}
func TestSteeringUnknownReceiptRetainsIdentityAndQueryOnlyCannotSubmit(t *testing.T) {
	for _, scenario := range []string{"lost-response", "wrong-input", "invalid-state", "query-only"} {
		t.Run(scenario, func(t *testing.T) {
			m, _, a, in := steeringFixture(t)
			switch scenario {
			case "lost-response":
				a.fail = true
			case "wrong-input":
				a.reply["inputId"] = "foreign"
			case "invalid-state":
				a.reply["state"] = "succeeded"
			case "query-only":
				in.QueryOnly = true
				in.Text = ""
				a.reply["state"] = "unknown"
			}
			got, err := m.Steer(t.Context(), "owner", 7, in)
			if err != nil || got.InputID != in.InputID || got.State != "unknown" {
				t.Fatal(got, err)
			}
			a.mu.Lock()
			defer a.mu.Unlock()
			if len(a.calls) != 1 || a.calls[0]["queryOnly"] != in.QueryOnly {
				t.Fatal(a.calls)
			}
		})
	}
}
func TestSteeringReceiptEventRequiresCurrentNativeSessionAndTurn(t *testing.T) {
	for _, scenario := range []string{"delivered", "old-turn", "old-session", "foreign-runtime", "malformed", "invalid-state"} {
		t.Run(scenario, func(t *testing.T) {
			_, rt, _, _ := steeringFixture(t)
			var events []native.Event
			rt.current.emit = func(event native.Event) error { events = append(events, event); return nil }
			receipt := map[string]any{"inputId": "input-1", "state": "delivered", "turnId": "turn-1"}
			n := acp.SessionNotification{SessionId: "native-1", Update: acp.SessionUpdate{UserMessageChunk: &acp.SessionUpdateUserMessageChunk{Content: acp.TextBlock(""), Meta: map[string]any{"fusion.io/steering": receipt}}}}
			switch scenario {
			case "old-turn":
				receipt["turnId"] = "old-turn"
			case "old-session":
				n.SessionId = "old-session"
			case "foreign-runtime":
				rt.runtimeID = "codex"
			case "malformed":
				receipt["inputId"] = 12
			case "invalid-state":
				receipt["state"] = "finished"
			}
			c := steeringCallbacks(rt)
			if err := c.SessionUpdate(t.Context(), n); err != nil {
				t.Fatal(err)
			}
			if scenario == "delivered" {
				if len(events) != 1 || events[0].Kind != "input" || events[0].InputID != "input-1" || events[0].InputState != "delivered" {
					t.Fatal(events)
				}
			} else if len(events) != 0 {
				t.Fatalf("stale receipt changed current Turn: %+v", events)
			}
		})
	}
}

// 与生产 ACP Driver 一样，由真正的协议 Client 解码，再交给业务 observer。
func steeringCallbacks(rt *runtime) *acpbot.Client {
	return acpbot.NewClient(rt.runtimeID, &harness.Configuration{}, rt.observer(), func() string { return rt.sessionID })
}

func TestSteeringPromptNotReadyProofAllowsUnsubmittedRetry(t *testing.T) {
	t.Parallel()
	m, _, a, in := steeringFixture(t)
	a.reply = map[string]any{"inputId": in.InputID, "turnId": in.TurnID, "state": "not_ready", "code": "prompt_not_ready", "unsubmitted": true}
	got, err := m.Steer(t.Context(), "owner", 7, in)
	if !errors.Is(err, native.ErrInputNotRunning) || got.State != "unknown" {
		t.Fatalf("known preflight refusal became uncertain delivery: %+v %v", got, err)
	}
	a.reply = map[string]any{"inputId": in.InputID, "state": "accepted"}
	got, err = m.Steer(t.Context(), "owner", 7, in)
	if err != nil || got.State != "accepted" {
		t.Fatal(got, err)
	}
}

func TestSteeringNotReadyRequiresExactProofAndNoTransportUncertainty(t *testing.T) {
	for _, scenario := range []string{"wrong-input", "wrong-turn", "wrong-code", "not-proven", "wrong-state", "malformed-proof", "query-only", "transport-unknown"} {
		t.Run(scenario, func(t *testing.T) {
			m, _, a, in := steeringFixture(t)
			a.reply = map[string]any{"inputId": in.InputID, "turnId": in.TurnID, "state": "not_ready", "code": "prompt_not_ready", "unsubmitted": true}
			switch scenario {
			case "wrong-input":
				a.reply["inputId"] = "other-input"
			case "wrong-turn":
				a.reply["turnId"] = "other-turn"
			case "wrong-code":
				a.reply["code"] = "native_result_unknown"
			case "not-proven":
				a.reply["unsubmitted"] = false
			case "wrong-state":
				a.reply["state"] = "unknown"
			case "malformed-proof":
				a.reply["unsubmitted"] = "true"
			case "query-only":
				in.QueryOnly = true
			case "transport-unknown":
				a.fail = true
			}
			got, err := m.Steer(t.Context(), "owner", 7, in)
			if err != nil || got.State != "unknown" || got.InputID != in.InputID {
				t.Fatalf("uncertain delivery granted unsubmitted retry: %+v %v", got, err)
			}
		})
	}
}

type steeringPort struct {
	port.Session
	runtime    *runtime
	connection *acp.ClientSideConnection
}

func (s steeringPort) CanSteer() bool { return s.runtime.runtimeID == "pi" }
func (s steeringPort) Steer(ctx context.Context, in native.InputRequest) native.InputReceipt {
	return acpbot.CallSteering(ctx, s.connection, s.runtime.sessionID, in)
}
