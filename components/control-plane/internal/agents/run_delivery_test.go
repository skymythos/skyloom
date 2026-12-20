package agentsservice

import (
	"context"
	"errors"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

type fakeRunDeliveries struct {
	delivery RunDelivery
	found    bool
	err      error
	asked    [2]string
}

func (f *fakeRunDeliveries) FlowDelivery(_ context.Context, workspaceID, runID string) (RunDelivery, bool, error) {
	f.asked = [2]string{workspaceID, runID}
	return f.delivery, f.found, f.err
}

func deliveryService(run automation.Run, deliveries RunDeliveries, chats GroupChats) *Service {
	store := &runListStore{}
	store.run = run
	return &Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Store: store, Deliveries: deliveries, GroupChats: chats}
}

func deliveredRun(status string) automation.Run {
	return automation.Run{ID: "run-1", WorkspaceID: "w", Status: status, UpdatedAt: time.Unix(100, 0).UTC(), DeliverTo: &automation.DeliverTarget{ExternalChatID: "chat"}}
}

// run-get 的投递投影：发件箱行是权威；没有行时，群绑定仍有效是 pending，已失效是
// failed 并带原因；没有 deliverTo 或还没到终态的 Run 不带 delivery。
func TestGetRunDetailProjectsDelivery(t *testing.T) {
	viewer := principal(iam.WorkspaceViewer)
	updated := time.Unix(200, 0).UTC()
	queued := RunDelivery{Status: DeliveryPending, Attempts: 2, LastError: "delivery failed: timeout", UpdatedAt: updated}
	sent := RunDelivery{Status: DeliverySent, Attempts: 1, UpdatedAt: updated}
	dead := RunDelivery{Status: DeliveryFailed, Attempts: 8, LastError: "delivery failed: forbidden", UpdatedAt: updated}
	enabled := fakeGroupChats{values: []string{"chat"}}
	cases := []struct {
		name       string
		run        automation.Run
		deliveries *fakeRunDeliveries
		chats      GroupChats
		want       *RunDelivery
	}{
		{"queued row is pending with the retry state", deliveredRun("succeeded"), &fakeRunDeliveries{delivery: queued, found: true}, enabled, &queued},
		{"delivered row is sent", deliveredRun("succeeded"), &fakeRunDeliveries{delivery: sent, found: true}, enabled, &sent},
		{"dead letter is failed with its reason", deliveredRun("failed"), &fakeRunDeliveries{delivery: dead, found: true}, enabled, &dead},
		{"no row and a valid binding is pending", deliveredRun("canceled"), &fakeRunDeliveries{}, enabled, &RunDelivery{Status: DeliveryPending, UpdatedAt: time.Unix(100, 0).UTC()}},
		{"no row and a stale binding is failed", deliveredRun("succeeded"), &fakeRunDeliveries{}, fakeGroupChats{values: []string{"other"}}, &RunDelivery{Status: DeliveryFailed, LastError: deliveryTargetUnavailable, UpdatedAt: time.Unix(100, 0).UTC()}},
		{"no IM at all is failed", deliveredRun("succeeded"), nil, nil, &RunDelivery{Status: DeliveryFailed, LastError: deliveryTargetUnavailable, UpdatedAt: time.Unix(100, 0).UTC()}},
		{"running Run has nothing to deliver yet", deliveredRun("running"), &fakeRunDeliveries{delivery: sent, found: true}, enabled, nil},
		{"no deliverTo returns no delivery", automation.Run{ID: "run-1", WorkspaceID: "w", Status: "succeeded"}, &fakeRunDeliveries{delivery: sent, found: true}, enabled, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var deliveries RunDeliveries
			if c.deliveries != nil {
				deliveries = c.deliveries
			}
			detail, err := deliveryService(c.run, deliveries, c.chats).GetRunDetail(t.Context(), viewer, "w", "run-1")
			if err != nil {
				t.Fatal(err)
			}
			if (detail.Delivery == nil) != (c.want == nil) || c.want != nil && *detail.Delivery != *c.want {
				t.Fatalf("delivery = %#v, want %#v", detail.Delivery, c.want)
			}
			if detail.ID != "run-1" {
				t.Fatalf("run not returned: %#v", detail.Run)
			}
		})
	}
	fake := &fakeRunDeliveries{}
	if _, err := deliveryService(deliveredRun("succeeded"), fake, enabled).GetRunDetail(t.Context(), viewer, "w", "run-1"); err != nil || fake.asked != [2]string{"w", "run-1"} {
		t.Fatalf("the outbox is read by workspace and Run: %v %v", fake.asked, err)
	}
}

func TestGetRunDetailReportsUnavailableDeliverySources(t *testing.T) {
	viewer := principal(iam.WorkspaceViewer)
	boom := errors.New("boom")
	if _, err := deliveryService(deliveredRun("succeeded"), &fakeRunDeliveries{err: boom}, nil).GetRunDetail(t.Context(), viewer, "w", "run-1"); !errors.Is(err, ErrUnavailable) || !errors.Is(err, boom) {
		t.Fatal("outbox failure not reported", err)
	}
	if _, err := deliveryService(deliveredRun("succeeded"), &fakeRunDeliveries{}, fakeGroupChats{err: boom}).GetRunDetail(t.Context(), viewer, "w", "run-1"); !errors.Is(err, ErrUnavailable) || !errors.Is(err, boom) {
		t.Fatal("binding lookup failure not reported", err)
	}
	if _, err := deliveryService(deliveredRun("succeeded"), nil, nil).GetRunDetail(t.Context(), viewer, "other", "run-1"); !errors.Is(err, ErrForbidden) {
		t.Fatal("foreign workspace accepted", err)
	}
}
