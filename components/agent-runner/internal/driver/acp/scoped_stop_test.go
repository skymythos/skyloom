package acpdriver

import (
	"errors"
	"testing"
	"time"

	driver "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/driver"
)

func TestScopedStopCannotCancelAnotherSessionOrAttempt(t *testing.T) {
	d, s, a := composerConnection(t)
	memberStopped, questionsStopped := false, false
	s.memberCancel = func() { memberStopped = true }
	s.interruptQuestions = func() { questionsStopped = true }
	for _, scope := range []struct {
		id      string
		attempt int
	}{{"foreign", 1}, {"main", 2}} {
		if err := d.StopExpected(t.Context(), "task", "code", scope.id, scope.attempt); !errors.Is(err, driver.ErrSessionChanged) {
			t.Fatal(err)
		}
	}
	if memberStopped || questionsStopped {
		t.Fatal("stale stop changed original runtime")
	}
	if err := d.StopExpected(t.Context(), "task", "missing", "main", 1); !errors.Is(err, driver.ErrSessionNotRunning) {
		t.Fatal(err)
	}
	s.turns = nil
	if err := d.StopExpected(t.Context(), "task", "code", "main", 1); err != nil {
		t.Fatal(err)
	}
	if !memberStopped || !questionsStopped {
		t.Fatal("stop missed scoped child or question")
	}
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	for {
		a.mu.Lock()
		count := len(a.canceled)
		a.mu.Unlock()
		if count == 1 {
			break
		}
		select {
		case <-deadline.C:
			t.Fatal("native cancellation not sent")
		case <-ticker.C:
		}
	}
	s.turns = &turnGate{}
	if err := d.StopExpected(t.Context(), "task", "code", "main", 1); err != nil {
		t.Fatal(err)
	}
}
