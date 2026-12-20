package executionenvironment

import (
	"context"
	"errors"
	"sync"
	"testing"
)

type memoryStore struct {
	mu       sync.Mutex
	bindings map[string]Binding
}

func newMemoryStore() *memoryStore             { return &memoryStore{bindings: map[string]Binding{}} }
func bindingKey(owner, kind, id string) string { return owner + "\x00" + kind + "\x00" + id }
func (s *memoryStore) Get(_ context.Context, owner, kind, id string) (Binding, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	binding, ok := s.bindings[bindingKey(owner, kind, id)]
	return binding, ok, nil
}
func (s *memoryStore) Bind(_ context.Context, owner, kind, id string, binding Binding) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := bindingKey(owner, kind, id)
	if current, ok := s.bindings[key]; ok && current != binding {
		return ErrConflict
	}
	s.bindings[key] = binding
	return nil
}

func TestRouterResolveExplicitMachineCloudAndPersistentBinding(t *testing.T) {
	store := newMemoryStore()
	router := Router{Store: store}
	ctx := WithMachine(t.Context(), "machine-a")
	binding, err := router.Resolve(ctx, "owner-a", "workspace-a", "conversation-a", "", true)
	if err != nil || binding != (Binding{WorkspaceID: "workspace-a", MachineID: "machine-a"}) {
		t.Fatalf("machine binding=%+v err=%v", binding, err)
	}

	background, err := router.Resolve(t.Context(), "owner-a", "workspace-a", "conversation-a", "", false)
	if err != nil || background != binding {
		t.Fatalf("background binding=%+v err=%v", background, err)
	}
	if _, err = router.Resolve(t.Context(), "owner-a", "workspace-a", "conversation-cloud", "", true); err != nil {
		t.Fatal(err)
	}
	cloud, ok, err := store.Get(t.Context(), "owner-a", "conversation", "conversation-cloud")
	if err != nil || !ok || cloud != (Binding{WorkspaceID: "workspace-a"}) {
		t.Fatalf("cloud binding=%+v ok=%t err=%v", cloud, ok, err)
	}
}

func TestRouterRejectsEnvironmentWorkspaceAndProjectConflicts(t *testing.T) {
	store := newMemoryStore()
	router := Router{Store: store}
	if err := store.Bind(t.Context(), "owner-a", "conversation", "conversation-a", Binding{WorkspaceID: "workspace-a", MachineID: "machine-a"}); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, owner, workspace, conversation, project, machine string
	}{
		{name: "machine cannot change", owner: "owner-a", workspace: "workspace-a", conversation: "conversation-a", machine: "machine-b"},
		{name: "workspace cannot change", owner: "owner-a", workspace: "workspace-b", conversation: "conversation-a"},
		{name: "project conflicts with conversation", owner: "owner-a", workspace: "workspace-a", conversation: "conversation-a", project: "project-a"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.project != "" {
				if err := store.Bind(t.Context(), test.owner, "project", test.project, Binding{WorkspaceID: "workspace-a", MachineID: "machine-b"}); err != nil {
					t.Fatal(err)
				}
			}
			ctx := t.Context()
			if test.machine != "" {
				ctx = WithMachine(ctx, test.machine)
			}
			if _, err := router.Resolve(ctx, test.owner, test.workspace, test.conversation, test.project, false); !errors.Is(err, ErrConflict) {
				t.Fatalf("err=%v", err)
			}
		})
	}
	otherOwner, err := router.Resolve(t.Context(), "owner-b", "workspace-a", "conversation-a", "", true)
	if err != nil || otherOwner != (Binding{WorkspaceID: "workspace-a"}) {
		t.Fatalf("owner isolation binding=%+v err=%v", otherOwner, err)
	}
}

func TestRouterConcurrentBindIsAtomic(t *testing.T) {
	store := newMemoryStore()
	router := Router{Store: store}
	start := make(chan struct{})
	errs := make(chan error, 2)
	for _, machine := range []string{"machine-a", "machine-b"} {
		go func(machine string) {
			<-start
			_, err := router.Resolve(WithMachine(context.Background(), machine), "owner-a", "workspace-a", "conversation-a", "", true)
			errs <- err
		}(machine)
	}
	close(start)
	first, second := <-errs, <-errs
	if !((first == nil && errors.Is(second, ErrConflict)) || (second == nil && errors.Is(first, ErrConflict))) {
		t.Fatalf("concurrent errors first=%v second=%v", first, second)
	}
}

func TestRouterBindsProjectBeforeConversationAndReusesIt(t *testing.T) {
	store := newMemoryStore()
	router := Router{Store: store}
	first, err := router.Resolve(WithMachine(t.Context(), "machine-a"), "owner-a", "workspace-a", "conversation-a", "legacy-project", true)
	if err != nil {
		t.Fatal(err)
	}
	project, ok, err := store.Get(t.Context(), "owner-a", "project", "legacy-project")
	if err != nil || !ok || project != first {
		t.Fatalf("project binding=%+v ok=%t err=%v", project, ok, err)
	}
	second, err := router.Resolve(t.Context(), "owner-a", "workspace-a", "conversation-b", "legacy-project", true)
	if err != nil || second != first {
		t.Fatalf("second conversation binding=%+v err=%v", second, err)
	}
}

func TestRouterConcurrentFirstConversationsCannotSplitProject(t *testing.T) {
	store := newMemoryStore()
	router := Router{Store: store}
	start := make(chan struct{})
	type result struct {
		machine, conversation string
		err                   error
	}
	results := make(chan result, 2)
	for index, machine := range []string{"machine-a", "machine-b"} {
		conversation := []string{"conversation-a", "conversation-b"}[index]
		go func() {
			<-start
			_, err := router.Resolve(WithMachine(context.Background(), machine), "owner-a", "workspace-a", conversation, "project-a", true)
			results <- result{machine: machine, conversation: conversation, err: err}
		}()
	}
	close(start)
	first, second := <-results, <-results
	if (first.err == nil) == (second.err == nil) || first.err != nil && !errors.Is(first.err, ErrConflict) || second.err != nil && !errors.Is(second.err, ErrConflict) {
		t.Fatalf("results=%+v %+v", first, second)
	}
	winner := first
	loser := second
	if winner.err != nil {
		winner, loser = second, first
	}
	project, ok, err := store.Get(t.Context(), "owner-a", "project", "project-a")
	if err != nil || !ok || project.MachineID != winner.machine {
		t.Fatalf("project binding=%+v ok=%t err=%v winner=%+v", project, ok, err, winner)
	}
	if _, ok, err = store.Get(t.Context(), "owner-a", "conversation", loser.conversation); err != nil || ok {
		t.Fatalf("losing conversation was bound ok=%t err=%v", ok, err)
	}
}
