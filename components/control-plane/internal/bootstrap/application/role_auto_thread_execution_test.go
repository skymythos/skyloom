package application

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestThreadWorkRunnerRunningCancelAcknowledgementIsNotExit(t *testing.T) {
	w := newThreadWorkRunnerFixture(t)
	child := w.submit(w.seed.First.ID, "work-child", "[thread-work:hold] child", w.source.Turn.ID)
	w.marker(child.Turn.ID, "started")
	w.slots(1)
	w.finishMother()
	if err := w.auto.reconcileThreadExecutions(t.Context()); err != nil {
		t.Fatal(err)
	}
	w.slots(1)
	if _, err := os.Stat(filepath.Join(w.runner.data, "barriers", child.Turn.ID+".cancel")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("normal mother completion canceled independent Thread", err)
	}
	w.stop()
	if err := w.auto.reconcileThreadExecutions(t.Context()); err != nil {
		t.Fatal(err)
	}
	w.marker(child.Turn.ID, "cancel")
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	err := w.auto.reconcileThreadExecutions(ctx)
	cancel()
	if err == nil {
		t.Fatal("cancel ACK was accepted as executor exit")
	}
	w.slots(1)
	w.release(child.Turn.ID)
	w.drain()
	root, err := w.auto.repo.GetRoot(t.Context(), w.root.ID)
	if err != nil || root.State != collaborationrun.RootCancelled {
		t.Fatal(root, err)
	}
	value := w.execution()
	if value.State != collaborationrun.ThreadTerminal || value.TerminalStatus != "canceled" {
		t.Fatal(value)
	}
	if err = w.auto.repo.CompleteThreadExecution(t.Context(), value.ID, value.Revision, value.TerminalStatus, value.RawUsage); err != nil {
		t.Fatal(err)
	}
	w.slots(0)
}

func TestThreadWorkRunnerQueuedChildStopsWithoutCancelingUserChat(t *testing.T) {
	w := newThreadWorkRunnerFixture(t)
	ordinary := w.submit(w.seed.First.ID, "ordinary-user", "[thread-work:hold] user", "")
	w.marker(ordinary.Turn.ID, "started")
	child := w.submit(w.seed.First.ID, "queued-child", "[thread-work:hold] queued", w.source.Turn.ID)
	if child.Turn.Status != workspaceagent.TurnQueued {
		t.Fatal(child.Turn)
	}
	w.slots(1)
	w.finishMother()
	w.stop()
	if err := w.auto.reconcileThreadExecutions(t.Context()); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if _, err := os.Stat(filepath.Join(w.runner.data, "barriers", child.Turn.ID+".started")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("canceled queued child started", err)
	}
	detail, err := w.runner.app.GetConversation(t.Context(), w.runner.owner, "workspace", w.seed.First.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, turn := range detail.Turns {
		if turn.ID == ordinary.Turn.ID && turn.Status != workspaceagent.TurnRunning {
			t.Fatal("Work canceled unrelated user chat", turn)
		}
	}
	w.release(ordinary.Turn.ID)
}

func TestThreadWorkRunnerUnknownResponseSurvivesControlPlaneRestart(t *testing.T) {
	w := newThreadWorkRunnerFixture(t)
	w.transport.mu.Lock()
	w.transport.lose = true
	w.transport.mu.Unlock()
	_, err := w.runner.app.SubmitTurn(t.Context(), w.runner.owner, w.request(w.seed.First.ID, "lost-child", "[thread-work:hold] unknown", w.source.Turn.ID))
	if err == nil {
		t.Fatal("lost response was exposed as success")
	}
	value := w.execution()
	if value.State != collaborationrun.ThreadUnknown {
		t.Fatal(value)
	}
	w.marker(value.TurnID, "started")
	w.slots(1)
	reopened, err := collaborationrun.NewPostgresRepository(w.pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = reopened.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	resumed := *w.auto
	resumed.repo = reopened
	w.auto = &resumed
	w.finishMother()
	w.stop()
	if err = w.auto.reconcileThreadExecutions(t.Context()); err != nil {
		t.Fatal(err)
	}
	w.marker(value.TurnID, "cancel")
	w.slots(1)
	w.release(value.TurnID)
	w.drain()
	if w.execution().TerminalStatus != "canceled" {
		t.Fatal("unknown execution was not recovered on original Runner")
	}
	w.transport.mu.Lock()
	pins := len(w.transport.pins)
	w.transport.mu.Unlock()
	if pins != 1 {
		t.Fatal("unknown dispatch was replayed", pins)
	}
}

func TestThreadWorkRunnerRegisterAcceptStopRaceKeepsUnknownSlot(t *testing.T) {
	w := newThreadWorkRunnerFixture(t)
	entered, proceed := make(chan struct{}), make(chan struct{})
	w.transport.mu.Lock()
	w.transport.before = func(ctx context.Context, _ api.Request) error {
		close(entered)
		select {
		case <-proceed:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	w.transport.mu.Unlock()
	result := make(chan error, 1)
	go func() {
		_, err := w.runner.app.SubmitTurn(t.Context(), w.runner.owner, w.request(w.seed.First.ID, "race-child", "[thread-work:hold] late", w.source.Turn.ID))
		result <- err
	}()
	select {
	case <-entered:
	case <-time.After(4 * time.Second):
		t.Fatal("accept barrier not reached")
	}
	w.slots(1)
	if err := w.auto.reconcileThreadExecutions(t.Context()); err != nil {
		t.Fatal(err)
	}
	w.slots(1)
	w.stop()
	root, err := w.auto.repo.GetRoot(t.Context(), w.root.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = w.auto.advanceNativeMain(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	w.marker(w.source.Turn.ID, "cancel")
	w.release(w.source.Turn.ID)
	close(proceed)
	select {
	case err = <-result:
		if err == nil {
			t.Fatal("late accept succeeded after source stopped")
		}
	case <-time.After(4 * time.Second):
		t.Fatal("late accept did not return")
	}
	root, err = w.auto.repo.GetRoot(t.Context(), w.root.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = w.auto.advanceNativeMain(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	w.slots(1)
	w.drain()
	value := w.execution()
	if value.TerminalStatus != "never_started" {
		t.Fatal(value)
	}
	root, err = w.auto.repo.GetRoot(t.Context(), w.root.ID)
	if err != nil || root.State != collaborationrun.RootCancelled {
		t.Fatal(root, err)
	}
}

func TestThreadWorkRunnerStoresRawUsageWithoutInventedSharedCharges(t *testing.T) {
	w := newThreadWorkRunnerFixture(t)
	child := w.submit(w.seed.First.ID, "completed-child", "return actual fixture usage", w.source.Turn.ID)
	threadWorkEventually(t, func() bool {
		detail, err := w.runner.app.GetConversation(t.Context(), w.runner.owner, "workspace", child.Conversation.ID)
		return err == nil && len(detail.Turns) > 0 && detail.Turns[0].Status == workspaceagent.TurnSucceeded
	})
	w.drain()
	w.assertRawUsage()
	value := w.execution()
	if err := w.auto.repo.CompleteThreadExecution(t.Context(), value.ID, value.Revision, value.TerminalStatus, value.RawUsage); err != nil {
		t.Fatal(err)
	}
	w.slots(0)
	w.finishMother()
}
