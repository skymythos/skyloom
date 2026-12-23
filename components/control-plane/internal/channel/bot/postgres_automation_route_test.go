package botchannel

import (
	"testing"
	"time"
)

func TestAutomationIntakeRegistersOwnThreadWithGlobalTopicsDisabled(t *testing.T) {
	ctx, store := postgresTestStore(t)
	first := testEvent("automation-first", "automation-chat", "user-a")
	first.Group = true
	first.Text = "/automation plan repair initial request"
	second := testEvent("automation-second", first.ChatID, "user-b")
	second.Group = true
	second.Text = "/automation run repair independent request"
	for _, event := range []Event{first, second} {
		if err := store.Enqueue(ctx, event); err != nil {
			t.Fatal(err)
		}
		route, err := store.LookupRoute(ctx, event.Provider, event.TenantID, event.ChatID, event.MessageID)
		if err != nil || route.Kind != "automation" || !route.Threaded || route.RootID != event.MessageID {
			t.Fatal("intake did not register thread", route, err)
		}
	}
	job, err := store.ClaimJob(ctx, first.Provider, first.TenantID, "worker", time.Now().Add(time.Second), time.Minute)
	if err != nil || job == nil || job.ReplyTo != first.MessageID || !job.Threaded {
		t.Fatal(job, err)
	}
	policy, err := store.LoadPolicy(ctx, first.Provider, first.TenantID)
	if err != nil || policy.Threaded {
		t.Fatal("changed global topic policy", policy, err)
	}
	confirm := testEvent("automation-confirm", first.ChatID, "user-b")
	confirm.Group = true
	confirm.ThreadID = first.MessageID
	confirm.Text = "/automation run plan-123"
	if err = store.Enqueue(ctx, confirm); err != nil {
		t.Fatal(err)
	}
	route, err := store.ResolveRoute(ctx, confirm, policy)
	if err != nil || route.Kind != "automation" || route.ScopeID != first.MessageID {
		t.Fatal("confirmation lost original thread", route, err)
	}
}

func TestAutomationCanAttachToAnExistingOrdinaryMessage(t *testing.T) {
	ctx, store := postgresTestStore(t)
	event := testEvent("attach-plan", "chat", "user")
	event.Group = true
	event.ThreadID = "original-demand"
	event.Text = "/automation plan repair discuss this"
	if err := store.Enqueue(ctx, event); err != nil {
		t.Fatal(err)
	}
	route, err := store.LookupRoute(ctx, event.Provider, event.TenantID, event.ChatID, event.ThreadID)
	if err != nil || route.Kind != "automation" || route.RootID != "original-demand" || !route.Threaded {
		t.Fatal(route, err)
	}
	if err = store.Enqueue(ctx, event); err != nil {
		t.Fatal("intake replay changed route", err)
	}
}
