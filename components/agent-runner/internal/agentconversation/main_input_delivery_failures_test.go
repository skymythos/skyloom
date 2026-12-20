package agentconversation

import (
	"context"
	"errors"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type mainInputDeliveryProbe struct {
	calls  []native.InputRequest
	result func(native.InputRequest, int) (native.InputReceipt, error)
}

func (p *mainInputDeliveryProbe) Steer(_ context.Context, q native.InputRequest) (native.InputReceipt, error) {
	p.calls = append(p.calls, q)
	return p.result(q, len(p.calls))
}

func assertPersistedMainInputState(t *testing.T, s *Store, c api.Conversation, id, state string) {
	t.Helper()
	r, message, _, err := s.mainInput(t.Context(), c.WorkspaceID, c.ID, id)
	if err != nil || r.State != state || message.MainInput.State != state {
		t.Fatalf("receipt/message disagreement: %+v %+v %v", r, message, err)
	}
}

// 只有明确未入队才允许再次投递；恢复 received 不能换身份或偷偷开始第二轮。
func TestMainInputKnownUnsubmittedRetriesOriginalIdentity(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	c, _ := mainInputFixture(t, s)
	a, _, err := s.AcceptMainInput(t.Context(), mainInputCandidate(c, "waiting"), "waiting")
	if err != nil {
		t.Fatal(err)
	}
	e := &mainInputDeliveryProbe{result: func(q native.InputRequest, n int) (native.InputReceipt, error) {
		if n == 1 {
			return native.InputReceipt{}, native.ErrInputNotRunning
		}
		return native.InputReceipt{InputID: q.InputID, State: api.MainInputAccepted}, nil
	}}
	server := &Server{store: s, generation: 7}
	server.tryMainInput(t.Context(), c, a.MainInput.ID, native.RunRequest{}, e)
	assertPersistedMainInputState(t, s, c, a.MainInput.ID, api.MainInputReceived)
	server.tryMainInput(t.Context(), c, a.MainInput.ID, native.RunRequest{}, e)
	assertPersistedMainInputState(t, s, c, a.MainInput.ID, api.MainInputAccepted)
	if len(e.calls) != 2 || e.calls[0].InputID != e.calls[1].InputID || e.calls[0].QueryOnly || e.calls[1].QueryOnly {
		t.Fatalf("known unsubmitted retry changed identity: %+v", e.calls)
	}
	d, err := s.Detail(t.Context(), c.WorkspaceID, c.ID)
	if err != nil || len(d.Turns) != 1 || len(d.Messages) != 2 {
		t.Fatalf("retry started another execution: %+v %v", d, err)
	}
}

// 已发出调用后，无响应和错身份回执都不能成为重新提交的许可。
func TestMainInputUncertainTransportAndWrongReceiptNeverResubmit(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"transport", "wrong-identity"} {
		t.Run(mode, func(t *testing.T) {
			s := openTest(t)
			c, _ := mainInputFixture(t, s)
			a, _, err := s.AcceptMainInput(t.Context(), mainInputCandidate(c, "uncertain"), "uncertain")
			if err != nil {
				t.Fatal(err)
			}
			e := &mainInputDeliveryProbe{result: func(native.InputRequest, int) (native.InputReceipt, error) {
				if mode == "transport" {
					return native.InputReceipt{}, errors.New("response lost after submission")
				}
				return native.InputReceipt{InputID: "another-input", State: api.MainInputAccepted}, nil
			}}
			server := &Server{store: s, generation: 7}
			server.tryMainInput(t.Context(), c, a.MainInput.ID, native.RunRequest{}, e)
			server.tryMainInput(t.Context(), c, a.MainInput.ID, native.RunRequest{}, e)
			assertPersistedMainInputState(t, s, c, a.MainInput.ID, api.MainInputUnknown)
			if len(e.calls) != 2 || e.calls[0].QueryOnly || !e.calls[1].QueryOnly || e.calls[0].InputID != e.calls[1].InputID {
				t.Fatalf("uncertain input was replayed: %+v", e.calls)
			}
		})
	}
}

func TestMainInputMissingSteeringSupportKeepsMainExecution(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	c, _ := mainInputFixture(t, s)
	a, _, err := s.AcceptMainInput(t.Context(), mainInputCandidate(c, "unsupported"), "unsupported")
	if err != nil {
		t.Fatal(err)
	}
	// nil embedded methods would panic if input fallback incorrectly started another Run.
	server := &Server{store: s, executor: struct{ Executor }{}}
	server.deliverMainInput(t.Context(), c, a.MainInput.ID, native.RunRequest{})
	assertPersistedMainInputState(t, s, c, a.MainInput.ID, api.MainInputFailed)
	_, _, target, err := s.mainInput(t.Context(), c.WorkspaceID, c.ID, a.MainInput.ID)
	if err != nil || target.Status != "running" {
		t.Fatalf("unsupported live input stopped original execution: %+v %v", target, err)
	}
}

func TestMainInputDeliveryGuardsFreezeExecutionConfiguration(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"configuration", "unsupported"} {
		t.Run(mode, func(t *testing.T) {
			s := openTest(t)
			c, root := mainInputFixture(t, s)
			a, _, err := s.AcceptMainInput(t.Context(), mainInputCandidate(c, "guarded"), "guarded")
			if err != nil {
				t.Fatal(err)
			}
			e := &mainInputDeliveryProbe{result: func(native.InputRequest, int) (native.InputReceipt, error) {
				return native.InputReceipt{}, native.ErrInputUnsupported
			}}
			server := &Server{store: s, generation: 7}
			if mode == "configuration" {
				server.activeRequests = map[string]native.RunRequest{root.ID: {ActionMode: "automatic"}}
			}
			server.tryMainInput(t.Context(), c, a.MainInput.ID, native.RunRequest{ActionMode: "confirm_each"}, e)
			assertPersistedMainInputState(t, s, c, a.MainInput.ID, api.MainInputFailed)
			if mode == "configuration" && len(e.calls) != 0 {
				t.Fatal("changed configuration reached native execution")
			}
		})
	}
}
