package agentconversation

import (
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// 历史优先排队可能把 queued 放在 running 前；补充输入仍须进入正在执行的上下文。
func TestMainInputTargetsRunningTurnBeforeEarlierQueuedTurn(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	c, root := mainInputFixture(t, s)
	queued, _, err := s.Accept(t.Context(), mainInputCandidate(c, "legacy-queued"), "legacy-queued")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(t.Context(), `UPDATE turns SET ordinal=0 WHERE id=?`, queued.Turn.ID); err != nil {
		t.Fatal(err)
	}
	a, _, err := s.AcceptMainInput(t.Context(), mainInputCandidate(c, "live"), "live")
	if err != nil || a.MainInput == nil || a.Turn.ID != root.ID {
		t.Fatalf("input targeted queued context: %+v %v", a, err)
	}
}

// 故意先调度后来的 worker；原生队列收到的首次投递顺序必须与持久消息相同。
func TestMainInputWorkersPreserveAdmissionOrder(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	c, _ := mainInputFixture(t, s)
	inputs := make([]api.Acceptance, 0, 2)
	for _, id := range []string{"first-input", "second-input"} {
		a, _, err := s.AcceptMainInput(t.Context(), mainInputCandidate(c, id), id)
		if err != nil {
			t.Fatal(err)
		}
		inputs = append(inputs, a)
	}
	e := &inputExecutorFixture{}
	server := &Server{store: s, generation: 7}
	server.tryMainInput(t.Context(), c, inputs[1].MainInput.ID, native.RunRequest{}, e)
	if len(e.inputs) != 0 {
		t.Fatalf("later worker bypassed predecessor: %+v", e.inputs)
	}
	for _, a := range inputs {
		server.tryMainInput(t.Context(), c, a.MainInput.ID, native.RunRequest{}, e)
	}
	if len(e.inputs) != 2 || e.inputs[0].InputID != inputs[0].MainInput.ID || e.inputs[1].InputID != inputs[1].MainInput.ID {
		t.Fatalf("native submission order: %+v", e.inputs)
	}
}
