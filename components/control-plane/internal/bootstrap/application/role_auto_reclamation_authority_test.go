package application

import (
	"context"
	"testing"
	"time"

	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
)

func requireReclamationDenied(t *testing.T, port *conversationworkspace.ExecutionReclaimer, ref conversationworkspace.RegisteredTurn, resolves *int) {
	t.Helper()
	for _, call := range []func(context.Context) error{
		func(ctx context.Context) error { _, err := port.InspectRegisteredTurn(ctx, ref); return err },
		func(ctx context.Context) error { return port.CancelRegisteredTurn(ctx, ref, 1) },
		func(ctx context.Context) error { _, err := port.WaitRegisteredTurnStopped(ctx, ref); return err },
	} {
		before := *resolves
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		err := call(ctx)
		cancel()
		if err == nil || *resolves != before {
			t.Fatalf("invalid registration reached runtime: ref=%+v calls=%d→%d err=%v", ref, before, *resolves, err)
		}
	}
}

func TestThreadWorkReclamationReauthorizesEveryMethodAndRejectsForgedScope(t *testing.T) {
	w := newThreadWorkRunnerFixture(t)
	child := w.submit(w.seed.First.ID, "scope-child", "[thread-work:hold] child", w.source.Turn.ID)
	w.marker(child.Turn.ID, "started")
	value := w.execution()
	ref, err := registeredThreadTurn(value, conversationworkspace.ReclaimThread)
	if err != nil {
		t.Fatal(err)
	}
	resolves := 0
	port, err := conversationworkspace.NewExecutionReclaimer(w.auto.authorizeExecutionReclamation, func(_ context.Context, _ conversationworkspace.RegisteredTurn) (conversationworkspace.RuntimeAccess, error) {
		resolves++
		return conversationworkspace.RuntimeAccess{RuntimeEndpoint: conversationworkspace.RuntimeEndpoint{BaseURL: "http://" + w.runner.address.Load().(string), Generation: 7}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	requireReclamationDenied(t, port, ref, &resolves)
	root, err := w.auto.repo.GetRoot(t.Context(), w.root.ID)
	if err != nil {
		t.Fatal(err)
	}
	paused, err := w.auto.repo.SetPaused(t.Context(), root.ID, root.OwnerUserID, root.Revision, true)
	if err != nil {
		t.Fatal(err)
	}
	requireReclamationDenied(t, port, ref, &resolves)
	if _, err = w.auto.repo.SetPaused(t.Context(), root.ID, root.OwnerUserID, paused.Revision, false); err != nil {
		t.Fatal(err)
	}
	if _, err = w.pool.Exec(t.Context(), `UPDATE collaboration_roots SET admission_blocked=true WHERE id=$1`, root.ID); err != nil {
		t.Fatal(err)
	}
	requireReclamationDenied(t, port, ref, &resolves)
	w.stop()
	if _, err = port.InspectRegisteredTurn(t.Context(), ref); err != nil || resolves != 1 {
		t.Fatal("registered cancelling turn unavailable", err, resolves)
	}
	source, err := registeredThreadTurn(value, conversationworkspace.ReclaimThreadSource)
	if err != nil {
		t.Fatal(err)
	}
	parent, err := w.auto.repo.Coordinator(t.Context(), root.ID)
	if err != nil {
		t.Fatal(err)
	}
	mother, err := registeredCoordinatorTurn(root, parent)
	if err != nil {
		t.Fatal(err)
	}
	for _, valid := range []conversationworkspace.RegisteredTurn{ref, source, mother} {
		for _, mutate := range []func(*conversationworkspace.RegisteredTurn){
			func(r *conversationworkspace.RegisteredTurn) { r.RootID = "foreign-root" },
			func(r *conversationworkspace.RegisteredTurn) { r.RegistrationID = "forged-registration" },
			func(r *conversationworkspace.RegisteredTurn) { r.Kind = "new-execution" },
			func(r *conversationworkspace.RegisteredTurn) { r.OwnerUserID = "foreign-owner" },
			func(r *conversationworkspace.RegisteredTurn) { r.WorkspaceID = "foreign-workspace" },
			func(r *conversationworkspace.RegisteredTurn) { r.ConversationID = "foreign-conversation" },
			func(r *conversationworkspace.RegisteredTurn) { r.TurnID = "new-turn" },
			func(r *conversationworkspace.RegisteredTurn) { r.SourceTurnID = "foreign-source" },
			func(r *conversationworkspace.RegisteredTurn) { r.ParentConversationID = "foreign-parent" },
			func(r *conversationworkspace.RegisteredTurn) { r.TargetKind = "foreign-kind" },
			func(r *conversationworkspace.RegisteredTurn) { r.TargetID = "default-environment" },
			func(r *conversationworkspace.RegisteredTurn) { r.Generation++ },
		} {
			invalid := valid
			mutate(&invalid)
			requireReclamationDenied(t, port, invalid, &resolves)
		}
	}
	w.auto.reclamation = port
	root, err = w.auto.repo.GetRoot(t.Context(), root.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = w.auto.advanceNativeMain(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	if err = w.auto.reconcileThreadExecutions(t.Context()); err != nil {
		t.Fatal(err)
	}
	w.marker(child.Turn.ID, "cancel")
	w.release(child.Turn.ID)
	w.drain()
	requireReclamationDenied(t, port, ref, &resolves)
	w.marker(w.source.Turn.ID, "cancel")
	w.release(w.source.Turn.ID)
	if err = w.auto.advanceNativeMain(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	requireReclamationDenied(t, port, mother, &resolves)
}
