package workspaceagent

import (
	"context"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/conversationpg"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

type stubDispatchPGStore struct{ conversationpg.Store }

type countingDispatchRegistry struct {
	ProjectDispatchRepository
	runnerDispatchRegistry
	calls int
}

func (c *countingDispatchRegistry) RunnerDispatchAuthorities(context.Context) ([]native.ProjectDispatchAuthority, error) {
	c.calls++
	return []native.ProjectDispatchAuthority{{ProjectID: "proj-1"}}, nil
}

func TestRunnerDispatchAuthoritiesSkippedWhenPGAuthorityActive(t *testing.T) {
	reg := &countingDispatchRegistry{}
	repo := &LocalConversationRepository{
		pgAuthority: stubDispatchPGStore{},
		pgAuthorityLookup: func(key string) (string, bool) {
			return "true", key == EnvConversationPGAuthority
		},
	}
	app := &Application{
		turns:      &Service{repository: repo},
		dispatches: reg,
	}

	got, err := app.RunnerDispatchAuthorities(t.Context())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != nil {
		t.Fatalf("expected nil authorities under PG authority, got %+v", got)
	}
	if reg.calls != 0 {
		t.Fatalf("expected registry not to be queried under PG authority, got %d calls", reg.calls)
	}

	repo.pgAuthorityLookup = func(string) (string, bool) { return "false", true }
	got, err = app.RunnerDispatchAuthorities(t.Context())
	if err != nil {
		t.Fatalf("unexpected error without PG authority: %v", err)
	}
	if len(got) != 1 || reg.calls != 1 {
		t.Fatalf("expected registry query without PG authority, got=%+v calls=%d", got, reg.calls)
	}
}
