package project

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
)

type forceFileRequest struct {
	started, canceled, cleanup, exited chan struct{}
	cancel                             context.CancelFunc
}

func startForceFileRequest(t *testing.T, gate *ProjectPurgeGate, project string) forceFileRequest {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	f := forceFileRequest{make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{}), cancel}
	handler := gate.Handler(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(f.started)
		<-r.Context().Done()
		close(f.canceled)
		<-f.cleanup
	}), nil)
	go func() {
		defer close(f.exited)
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/fixture?workspaceId=workspace&projectId="+project, nil).WithContext(ctx))
	}()
	<-f.started
	return f
}

func TestForceProjectPurgeCancelsTargetRequestsAndWaitsForCleanup(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		gate := &ProjectPurgeGate{}
		target := startForceFileRequest(t, gate, "project")
		other := startForceFileRequest(t, gate, "other")
		reserved := make(chan func(), 1)
		go func() {
			release, err := gate.forceReserve(t.Context(), "workspace", "project")
			if err != nil {
				t.Error(err)
				return
			}
			reserved <- release
		}()
		synctest.Wait()
		<-target.canceled
		assertPurgeNotAdmitted(t, other.canceled)
		if gate.reserved("workspace", "project") {
			t.Fatal("purge admitted before file request completed process cleanup")
		}
		assertForceProjectRequestRejected(t, gate)
		close(target.cleanup)
		release := <-reserved
		<-target.exited
		if !gate.reserved("workspace", "project") {
			t.Fatal("force purge did not acquire exclusive admission")
		}
		assertForceProjectRequestRejected(t, gate)
		release()
		release()
		assertForceProjectRequestReopened(t, gate)
		other.cancel()
		close(other.cleanup)
		<-other.exited
	})
}

func assertForceProjectRequestRejected(t *testing.T, gate *ProjectPurgeGate) {
	t.Helper()
	handler := gate.Handler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("request admitted during forced purge") }), nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest("GET", "/fixture?workspaceId=workspace&projectId=project", nil))
	if response.Code != http.StatusConflict {
		t.Fatalf("forced purge accepted request: %d %s", response.Code, response.Body.String())
	}
}

func assertForceProjectRequestReopened(t *testing.T, gate *ProjectPurgeGate) {
	t.Helper()
	handler := gate.Handler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusAccepted) }), nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest("GET", "/fixture?workspaceId=workspace&projectId=project", nil))
	if response.Code != http.StatusAccepted {
		t.Fatalf("released forced purge kept request closed: %d", response.Code)
	}
}

func TestForceProjectPurgeCancellationReopensAdmission(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		gate := &ProjectPurgeGate{}
		target := startForceFileRequest(t, gate, "project")
		ctx, cancel := context.WithCancel(t.Context())
		result := make(chan error, 1)
		go func() { _, err := gate.forceReserve(ctx, "workspace", "project"); result <- err }()
		<-target.canceled
		cancel()
		if err := <-result; !errors.Is(err, context.Canceled) {
			t.Fatalf("force cancellation: %v", err)
		}
		assertForceProjectRequestReopened(t, gate)
		close(target.cleanup)
		<-target.exited
		release, err := gate.forceReserve(t.Context(), "workspace", "project")
		if err != nil {
			t.Fatal(err)
		}
		release()
	})
}

func TestForceProjectPurgeCanceledContenderKeepsOriginalReservation(t *testing.T) {
	t.Parallel()
	gate := &ProjectPurgeGate{}
	release, err := gate.forceReserve(t.Context(), "workspace", "project")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = gate.forceReserve(ctx, "workspace", "project"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if !gate.reserved("workspace", "project") {
		t.Fatal("canceled contender released the original reservation")
	}
	assertForceProjectRequestRejected(t, gate)
}

func TestForceProjectPurgerWithoutGateHonorsCancellation(t *testing.T) {
	t.Parallel()
	purger := &ProjectPurger{}
	release, err := purger.ForceReservePurge(t.Context(), "workspace", "project")
	if err != nil {
		t.Fatal(err)
	}
	release()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = purger.ForceReservePurge(ctx, "workspace", "project"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestOrdinaryProjectPurgeReservationDoesNotCancelRequests(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		gate := &ProjectPurgeGate{}
		target := startForceFileRequest(t, gate, "project")
		reserved := make(chan func(), 1)
		go func() {
			release, err := gate.reserve(t.Context(), "workspace", "project")
			if err != nil {
				t.Error(err)
				return
			}
			reserved <- release
		}()
		synctest.Wait()
		assertPurgeNotAdmitted(t, target.canceled)
		target.cancel()
		close(target.cleanup)
		release := <-reserved
		release()
		<-target.exited
	})
}

func TestForceProjectPurgeRejectsReaderQueuedBeforeCancellation(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		gate := &ProjectPurgeGate{}
		release, err := gate.reserve(t.Context(), "workspace", "project")
		if err != nil {
			t.Fatal(err)
		}
		reader := make(chan error, 1)
		go func() {
			readRelease, readErr := gate.read(t.Context(), projectPurgeScope{workspace: "workspace", project: "project"})
			if readRelease != nil {
				readRelease()
			}
			reader <- readErr
		}()
		synctest.Wait()
		reserved := make(chan func(), 1)
		go func() {
			forceRelease, forceErr := gate.forceReserve(t.Context(), "workspace", "project")
			if forceErr != nil {
				t.Error(forceErr)
				return
			}
			reserved <- forceRelease
		}()
		synctest.Wait()
		release()
		if err = <-reader; !errors.Is(err, conversations.ErrConflict) {
			t.Fatalf("queued reader bypassed forced purge: %v", err)
		}
		forceRelease := <-reserved
		forceRelease()
	})
}
