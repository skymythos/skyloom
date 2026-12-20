package executionenvironment

import (
	"context"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresBindingsSurviveRestartAndConcurrentSelection(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store := &PostgresStore{Pool: pool}
	if err = store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, machine := range []string{"machine-a", "machine-b"} {
		go func(machine string) {
			<-start
			results <- store.Bind(context.Background(), "owner", "conversation", "c", Binding{WorkspaceID: "ws", MachineID: machine})
		}(machine)
	}
	close(start)
	first, second := <-results, <-results
	if !((first == nil && errors.Is(second, ErrConflict)) || (second == nil && errors.Is(first, ErrConflict))) {
		t.Fatalf("concurrent bind: %v %v", first, second)
	}
	freshPool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer freshPool.Close()
	fresh := &PostgresStore{Pool: freshPool}
	saved, ok, err := fresh.Get(t.Context(), "owner", "conversation", "c")
	if err != nil || !ok || saved.WorkspaceID != "ws" {
		t.Fatalf("persisted=%+v found=%v err=%v", saved, ok, err)
	}
	if _, ok, err = fresh.Get(t.Context(), "other", "conversation", "c"); err != nil || ok {
		t.Fatalf("owner isolation=%v %v", ok, err)
	}
	if err = fresh.Bind(t.Context(), "owner", "conversation", "c", Binding{WorkspaceID: "other", MachineID: saved.MachineID}); !errors.Is(err, ErrConflict) {
		t.Fatalf("workspace change=%v", err)
	}

	router := &Router{Store: fresh}
	start = make(chan struct{})
	type routed struct {
		machine, conversation string
		err                   error
	}
	routedResults := make(chan routed, 2)
	for index, machine := range []string{"machine-project-a", "machine-project-b"} {
		conversation := []string{"project-conversation-a", "project-conversation-b"}[index]
		go func() {
			<-start
			_, routeErr := router.Resolve(WithMachine(context.Background(), machine), "project-owner", "project-workspace", conversation, "shared-project", true)
			routedResults <- routed{machine: machine, conversation: conversation, err: routeErr}
		}()
	}
	close(start)
	routedFirst, routedSecond := <-routedResults, <-routedResults
	if (routedFirst.err == nil) == (routedSecond.err == nil) || routedFirst.err != nil && !errors.Is(routedFirst.err, ErrConflict) || routedSecond.err != nil && !errors.Is(routedSecond.err, ErrConflict) {
		t.Fatalf("concurrent project route: %+v %+v", routedFirst, routedSecond)
	}
	winner, loser := routedFirst, routedSecond
	if winner.err != nil {
		winner, loser = routedSecond, routedFirst
	}
	projectBinding, ok, err := fresh.Get(t.Context(), "project-owner", "project", "shared-project")
	if err != nil || !ok || projectBinding.MachineID != winner.machine {
		t.Fatalf("project route binding=%+v ok=%t err=%v winner=%+v", projectBinding, ok, err, winner)
	}
	if _, ok, err = fresh.Get(t.Context(), "project-owner", "conversation", loser.conversation); err != nil || ok {
		t.Fatalf("losing project conversation was bound ok=%t err=%v", ok, err)
	}
}
