package agentsession

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func awaitProjectQueue(t *testing.T, directory string, count int) {
	t.Helper()
	directory, err := filepath.EvalSymlinks(directory)
	if err != nil {
		t.Fatal(err)
	}
	testSessionPollUntil(t, 3*time.Second, time.Millisecond, func() bool {
		roleProjectQueues.Lock()
		got := len(roleProjectQueues.byDirectory[directory])
		roleProjectQueues.Unlock()
		return got == count
	}, func() {
		t.Fatal("project queue did not converge")
	})
}

func TestRoleProjectQueueFIFOAndCancelledWaiterNeverRuns(t *testing.T) {
	directory := t.TempDir()
	release, err := acquireRoleProject(t.Context(), directory)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	cancelCtx, cancel := context.WithCancel(t.Context())
	cancelled := make(chan error, 1)
	go func() {
		release, err := acquireRoleProject(cancelCtx, directory)
		if release != nil {
			release()
		}
		cancelled <- err
	}()
	awaitProjectQueue(t, directory, 2)
	entered := make(chan int, 2)
	finishSecond := make(chan struct{})
	go func() {
		release, err := acquireRoleProject(t.Context(), directory)
		if err != nil {
			return
		}
		defer release()
		entered <- 2
		<-finishSecond
	}()
	awaitProjectQueue(t, directory, 3)
	go func() {
		release, err := acquireRoleProject(t.Context(), directory)
		if err != nil {
			return
		}
		defer release()
		entered <- 3
	}()
	awaitProjectQueue(t, directory, 4)
	cancel()
	if err := <-cancelled; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	select {
	case <-entered:
		t.Fatal("project executed while another role owns it")
	default:
	}
	release()
	select {
	case first := <-entered:
		if first != 2 {
			t.Fatalf("FIFO: %d", first)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("next role blocked")
	}
	select {
	case <-entered:
		t.Fatal("overlapping project writers")
	default:
	}
	close(finishSecond)
	select {
	case last := <-entered:
		if last != 3 {
			t.Fatalf("FIFO: %d", last)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("last role blocked")
	}
	awaitProjectQueue(t, directory, 0)
}

func TestRoleProjectQueueAllowsDifferentDirectoriesAndHonorsDeadline(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	release, err := acquireRoleProject(t.Context(), first)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	independent, err := acquireRoleProject(t.Context(), second)
	if err != nil {
		t.Fatal(err)
	}
	independent()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if release, err := acquireRoleProject(ctx, first); !errors.Is(err, context.DeadlineExceeded) || release != nil {
		t.Fatalf("expired queue acquired: %v", err)
	}
	awaitProjectQueue(t, first, 1)
}
