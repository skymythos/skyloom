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

func TestProjectPurgeGateProtectsActiveRequestsAndHonorsCancellation(t *testing.T) {
	t.Parallel()
	gate := &ProjectPurgeGate{}
	scope := projectPurgeScope{workspace: "workspace", project: "project"}
	handler := gate.Handler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if gate.scope(scope).admission.TryAcquire(projectPurgeCapacity) {
			t.Fatal("request did not reserve file admission")
		}
		w.WriteHeader(http.StatusAccepted)
	}), nil)
	result := httptest.NewRecorder()
	handler.ServeHTTP(result, httptest.NewRequest(http.MethodGet, "/fixture?workspaceId=workspace&projectId=project", nil))
	if result.Code != http.StatusAccepted {
		t.Fatal(result.Code)
	}
	release, err := gate.reserve(t.Context(), "workspace", "project")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = gate.read(ctx, scope); !errors.Is(err, context.Canceled) {
		t.Fatalf("read cancellation: %v", err)
	}
	release()
	release()
	if _, err = gate.reserve(ctx, "workspace", "project"); !errors.Is(err, context.Canceled) {
		t.Fatalf("purge cancellation: %v", err)
	}
}

func TestProjectPurgePendingWriterFencesLateReadersWithoutBlockingOtherProjects(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		gate := &ProjectPurgeGate{}
		scope := projectPurgeScope{workspace: "workspace", project: "project"}
		releaseReader, err := gate.read(t.Context(), scope)
		if err != nil {
			t.Fatal(err)
		}
		writerAdmitted, finishWriter, lateReader := make(chan struct{}), make(chan struct{}), make(chan struct{})
		go func() {
			release, err := gate.reserve(t.Context(), "workspace", "project")
			if err != nil {
				t.Error(err)
				return
			}
			close(writerAdmitted)
			<-finishWriter
			release()
		}()
		synctest.Wait()
		go func() {
			release, err := gate.read(t.Context(), scope)
			if err != nil {
				t.Error(err)
				return
			}
			defer release()
			close(lateReader)
		}()
		synctest.Wait()
		assertPurgeNotAdmitted(t, lateReader)
		other, err := gate.read(t.Context(), projectPurgeScope{workspace: "workspace", project: "other"})
		if err != nil {
			t.Fatal(err)
		}
		other()
		releaseReader()
		synctest.Wait()
		<-writerAdmitted
		assertPurgeNotAdmitted(t, lateReader)
		close(finishWriter)
		synctest.Wait()
		<-lateReader
	})
}

func TestProjectPurgeCanceledPendingWriterReopensReaderAdmission(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		gate := &ProjectPurgeGate{}
		scope := projectPurgeScope{workspace: "workspace", project: "project"}
		release, err := gate.read(t.Context(), scope)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		ctx, cancel := context.WithCancel(t.Context())
		writer := make(chan error, 1)
		go func() { _, err := gate.reserve(ctx, "workspace", "project"); writer <- err }()
		synctest.Wait()
		cancel()
		synctest.Wait()
		if err = <-writer; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		reader, err := gate.read(t.Context(), scope)
		if err != nil {
			t.Fatal(err)
		}
		reader()
	})
}

func TestProjectPurgerRemoveRequiresMatchingReservation(t *testing.T) {
	t.Parallel()
	p, plan := purgeDirectoryFixture(t)
	p.Gate = &ProjectPurgeGate{}
	if err := p.Remove(t.Context(), plan); !errors.Is(err, conversations.ErrConflict) {
		t.Fatalf("unreserved removal: %v", err)
	}
	release, err := p.ReservePurge(t.Context(), plan.Project.WorkspaceID, "other-project")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err = p.Remove(t.Context(), plan); !errors.Is(err, conversations.ErrConflict) {
		t.Fatalf("wrong project reservation: %v", err)
	}
}

func assertPurgeNotAdmitted(t *testing.T, admitted <-chan struct{}) {
	t.Helper()
	select {
	case <-admitted:
		t.Fatal("reader bypassed pending or active purge")
	default:
	}
}
