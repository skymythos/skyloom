package agentconversation_test

import (
	"context"
	"strings"
	"sync"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type mainInputFixtureRun struct {
	emit     func(native.Event) error
	sequence uint64
	inputs   map[string]native.InputReceipt
}

// 只替代原生进程；真实 Server 必须自行持久化输入、消费事件及来源台账。
type mainInputFixtureExecutor struct {
	mu       sync.Mutex
	fallback conversations.Executor
	barrier  projectThreadFixtureExecutor
	runs     map[string]*mainInputFixtureRun
}

func (e *mainInputFixtureExecutor) Run(ctx context.Context, q native.RunRequest, emit func(native.Event) error) error {
	if !strings.HasPrefix(q.Prompt, "[main-input:hold]") {
		return e.fallback.Run(ctx, q, emit)
	}
	run := &mainInputFixtureRun{emit: emit, sequence: 1, inputs: map[string]native.InputReceipt{}}
	e.mu.Lock()
	e.runs[q.TurnID] = run
	err := emit(native.Event{Sequence: 1, Kind: "session", NativeSessionID: "controlled-main-" + q.TurnID})
	e.mu.Unlock()
	defer func() { e.mu.Lock(); delete(e.runs, q.TurnID); e.mu.Unlock() }()
	if err != nil {
		return err
	}
	if err := e.barrier.hold(ctx, q.TurnID); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	run.sequence++
	return emit(native.Event{Sequence: run.sequence, Kind: "completed", Text: "controlled main completed"})
}

func (e *mainInputFixtureExecutor) Steer(_ context.Context, q native.InputRequest) (native.InputReceipt, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	run := e.runs[q.TurnID]
	if run == nil {
		return native.InputReceipt{}, native.ErrInputNotRunning
	}
	if receipt, ok := run.inputs[q.InputID]; ok {
		return receipt, nil
	}
	if q.QueryOnly {
		return native.InputReceipt{InputID: q.InputID, State: api.MainInputUnknown}, nil
	}
	run.sequence++
	if err := run.emit(native.Event{Sequence: run.sequence, Kind: "input", InputID: q.InputID, InputState: api.MainInputDelivered}); err != nil {
		return native.InputReceipt{}, err
	}
	receipt := native.InputReceipt{InputID: q.InputID, State: api.MainInputDelivered}
	run.inputs[q.InputID] = receipt
	return receipt, nil
}

func (e *mainInputFixtureExecutor) Permission(ctx context.Context, q native.PermissionResponse) error {
	return e.fallback.Permission(ctx, q)
}
