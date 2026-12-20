package browserpreview

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/sessiontools"
)

type queuedAgentContext struct {
	context.Context
	queued chan struct{}
	once   sync.Once
}

func (ctx *queuedAgentContext) Done() <-chan struct{} {
	ctx.once.Do(func() { close(ctx.queued) })
	return ctx.Context.Done()
}

func TestAgentReauthorizesAfterWaitingForOperationGate(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	driver := &agentTestDriver{use: func(_ context.Context, input sessiontools.BrowserInput) (sessiontools.BrowserResult, error) {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
		}
		return sessiontools.BrowserResult{Action: input.Action}, nil
	}}
	service := agentTestService(t, driver)
	agentEnable(t, service, "w", "c")
	first := make(chan error, 1)
	go func() {
		_, err := service.UseBrowser(t.Context(), "w", "c", sessiontools.BrowserInput{Action: "observe"})
		first <- err
	}()
	waitAgentSignal(t, entered)
	var granted atomic.Bool
	granted.Store(true)
	checked := make(chan struct{})
	ctx := &queuedAgentContext{Context: t.Context(), queued: make(chan struct{})}
	second := make(chan error, 1)
	go func() {
		_, err := service.UseBrowserAuthorized(ctx, "w", "c", sessiontools.BrowserInput{Action: "observe"}, func(context.Context) error {
			close(checked)
			if !granted.Load() {
				return ErrAgentControl
			}
			return nil
		})
		second <- err
	}()
	waitAgentSignal(t, ctx.queued)
	select {
	case <-checked:
		t.Error("authorization happened before the operation gate became available")
	default:
	}
	granted.Store(false)
	close(release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if err := <-second; !errors.Is(err, ErrAgentControl) || calls.Load() != 1 {
		t.Fatalf("revoked queued operation reached browser: %v, calls %d", err, calls.Load())
	}
}
