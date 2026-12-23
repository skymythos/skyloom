package application

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
)

func TestThreadWorkRunnerExpiryAndRevocationDrainRegisteredChildren(t *testing.T) {
	for _, kind := range []collaborationrun.StopKind{collaborationrun.StopExpire, collaborationrun.StopRevoke} {
		for _, mode := range []string{"running", "queued"} {
			t.Run(string(kind)+"/"+mode, func(t *testing.T) {
				w := newThreadWorkRunnerFixture(t)
				if mode == "queued" {
					ordinary := w.submit(w.seed.First.ID, "ordinary", "[thread-work:hold] user", "")
					w.marker(ordinary.Turn.ID, "started")
					defer w.release(ordinary.Turn.ID)
				}
				child := w.submit(w.seed.First.ID, "child", "[thread-work:hold] child", w.source.Turn.ID)
				if mode == "running" {
					w.marker(child.Turn.ID, "started")
				}
				w.finishMother()
				want := collaborationrun.RootCancelled
				if kind == collaborationrun.StopExpire {
					w.expireRegisteredRoot()
					want = collaborationrun.RootExpired
				} else if _, _, err := w.auto.repo.RequestStop(t.Context(), w.root.ID, kind, "authority revoked"); err != nil {
					t.Fatal(err)
				}
				if err := w.auto.reconcileThreadExecutions(t.Context()); err != nil {
					t.Fatal(err)
				}
				w.slots(1)
				if mode == "running" {
					w.marker(child.Turn.ID, "cancel")
					w.release(child.Turn.ID)
				}
				w.drain()
				root, err := w.auto.repo.GetRoot(t.Context(), w.root.ID)
				if err != nil || root.State != want || w.execution().TerminalStatus != "canceled" {
					t.Fatal(root, err)
				}
			})
		}
	}
}

func TestThreadWorkRunnerMotherCancelAcknowledgementDoesNotDrainCoordinator(t *testing.T) {
	w := newThreadWorkRunnerFixture(t)
	ordinary := w.submit(w.seed.First.ID, "ordinary", "[thread-work:hold] user", "")
	w.marker(ordinary.Turn.ID, "started")
	defer w.release(ordinary.Turn.ID)
	w.submit(w.seed.First.ID, "queued-work", "[thread-work:hold] queued", w.source.Turn.ID)
	w.stop()
	root, err := w.auto.repo.GetRoot(t.Context(), w.root.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = w.auto.advanceNativeMain(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	w.marker(w.source.Turn.ID, "cancel")
	if err = w.auto.reconcileThreadExecutions(t.Context()); err != nil {
		t.Fatal(err)
	}
	w.drain()
	root, err = w.auto.repo.GetRoot(t.Context(), w.root.ID)
	if err != nil || root.State != collaborationrun.RootCancelling || root.ActiveCount != 0 {
		t.Fatal("child exit drained a still-running mother", root, err)
	}
	check, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	err = w.auto.advanceNativeMain(check, root)
	cancel()
	if err == nil {
		t.Fatal("mother cancel ACK was accepted as executor exit")
	}
	coordinator, err := w.auto.repo.Coordinator(t.Context(), root.ID)
	if err != nil || coordinator.State == "terminal" {
		t.Fatal("failed exit dependency released coordinator", coordinator, err)
	}
	w.release(w.source.Turn.ID)
	if err = w.auto.advanceNativeMain(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	root, err = w.auto.repo.GetRoot(t.Context(), root.ID)
	if err != nil || root.State != collaborationrun.RootCancelled {
		t.Fatal(root, err)
	}
}

func TestThreadWorkRunnerPauseAndBlockedAdmissionDoNotCancelExistingExecution(t *testing.T) {
	for _, state := range []string{"paused", "blocked"} {
		t.Run(state, func(t *testing.T) {
			w := newThreadWorkRunnerFixture(t)
			child := w.submit(w.seed.First.ID, "existing", "[thread-work:hold] child", w.source.Turn.ID)
			w.marker(child.Turn.ID, "started")
			root, err := w.auto.repo.GetRoot(t.Context(), w.root.ID)
			if err != nil {
				t.Fatal(err)
			}
			want := collaborationrun.ErrRootNotActive
			if state == "paused" {
				_, err = w.auto.repo.SetPaused(t.Context(), root.ID, root.OwnerUserID, root.Revision, true)
			} else {
				_, err = w.pool.Exec(t.Context(), `UPDATE collaboration_roots SET admission_blocked=true WHERE id=$1`, root.ID)
				want = collaborationrun.ErrAdmissionBlocked
			}
			if err != nil {
				t.Fatal(err)
			}
			_, err = w.runner.app.SubmitTurn(t.Context(), w.runner.owner, w.request(w.seed.First.ID, "refused", "must not start", w.source.Turn.ID))
			if !errors.Is(err, want) {
				t.Fatalf("admission=%v want=%v", err, want)
			}
			if err = w.auto.reconcileThreadExecutions(t.Context()); err != nil {
				t.Fatal(err)
			}
			w.slots(1)
			if _, err = os.Stat(filepath.Join(w.runner.data, "barriers", child.Turn.ID+".cancel")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("admission-only block canceled an existing execution", err)
			}
			w.finishMother()
			w.stop()
			if err = w.auto.reconcileThreadExecutions(t.Context()); err != nil {
				t.Fatal(err)
			}
			w.marker(child.Turn.ID, "cancel")
			w.release(child.Turn.ID)
			w.drain()
		})
	}
}
