package workspaceagent_test

import (
	"context"
	"errors"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"testing"
)

type threadWorkAdmissionFixture struct {
	admitted bool
	recorded bool
}

func (f *threadWorkAdmissionFixture) AdmitThreadWork(ctx context.Context, q workspaceagent.AcceptRequest, source, key string) (context.Context, workspaceagent.ThreadWorkReceipt, error) {
	f.admitted = source == "source" && key == q.Job.IdempotencyKey
	return ctx, workspaceagent.ThreadWorkReceipt{ID: "execution", Revision: 1}, nil
}

func (f *threadWorkAdmissionFixture) RecordThreadWorkAcceptance(ctx context.Context, ticket workspaceagent.ThreadWorkReceipt, _ workspaceagent.Acceptance, callErr error) error {
	_, bounded := ctx.Deadline()
	f.recorded = ctx.Err() == nil && bounded && ticket.ID == "execution" && callErr != nil
	return callErr
}

func TestThreadWorkAdmissionFailsClosedAndPersistsAfterCallerCancellation(t *testing.T) {
	r := &workspaceagent.LocalConversationRepository{}
	ctx := t.Context()
	if err := r.SetThreadWorkAdmission(nil); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatal(err)
	}
	var q workspaceagent.AcceptRequest
	q.Job.IdempotencyKey = "stable-key"
	if _, ticket, err := r.AdmitThreadWorkForTest(ctx, q, ""); err != nil || ticket.ID != "" {
		t.Fatal(ticket, err)
	}
	if _, _, err := r.AdmitThreadWorkForTest(ctx, q, "source"); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatal("trusted source bypassed unconfigured admission", err)
	}
	f := &threadWorkAdmissionFixture{}
	if err := r.SetThreadWorkAdmission(f); err != nil {
		t.Fatal(err)
	}
	_, ticket, err := r.AdmitThreadWorkForTest(ctx, q, "source")
	if err != nil || !f.admitted {
		t.Fatal(ticket, err)
	}
	if err = r.RecordThreadWorkAcceptanceForTest(ctx, workspaceagent.ThreadWorkReceipt{}, workspaceagent.Acceptance{}, nil); err != nil || f.recorded {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	lost := errors.New("accepted response lost")
	if err = r.RecordThreadWorkAcceptanceForTest(canceled, ticket, workspaceagent.Acceptance{}, lost); !errors.Is(err, lost) || !f.recorded {
		t.Fatal("caller cancellation erased an execution obligation", err)
	}
}
