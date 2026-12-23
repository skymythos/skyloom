package application

import (
	"context"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
)

type reclaimEndpointFixture struct {
	owner, target string
	generation    uint64
	err           error
	calls         int
}

func (f *reclaimEndpointFixture) RegisteredExecutionEndpoint(_ context.Context, owner, target string, generation uint64) (string, uint64, error) {
	f.owner, f.target, f.generation = owner, target, generation
	f.calls++
	return "http://fixed", generation, f.err
}

func TestReclamationRuntimeAssemblyUsesFixedServiceTargetWithoutPrincipal(t *testing.T) {
	t.Parallel()
	a := &roleAutoRuntime{}
	if err := attachExecutionReclamation(a, nil); err != nil || a.reclamation == nil {
		t.Fatal(err)
	}
	ref := conversationworkspace.RegisteredTurn{OwnerUserID: "persisted-owner", TargetKind: string(collaborationrun.TargetDevelopmentEnvironment), TargetID: "original-target", Generation: 7}
	if _, err := (roleReclamationRuntime{}).resolve(t.Context(), ref); !errors.Is(err, conversationworkspace.ErrUnavailable) {
		t.Fatal(err)
	}
	endpoints := &reclaimEndpointFixture{}
	resolver := roleReclamationRuntime{development: endpoints}
	for _, change := range []func(*conversationworkspace.RegisteredTurn){
		func(r *conversationworkspace.RegisteredTurn) { r.TargetKind = "personal_machine" },
		func(r *conversationworkspace.RegisteredTurn) { r.TargetID = "" },
		func(r *conversationworkspace.RegisteredTurn) { r.Generation = 0 },
	} {
		invalid := ref
		change(&invalid)
		if _, err := resolver.resolve(t.Context(), invalid); !errors.Is(err, conversationworkspace.ErrForbidden) || endpoints.calls != 0 {
			t.Fatal(err, endpoints.calls)
		}
	}
	value, err := resolver.resolve(t.Context(), ref)
	if err != nil || value.BaseURL != "http://fixed" || value.Generation != 7 || endpoints.owner != ref.OwnerUserID || endpoints.target != ref.TargetID || endpoints.generation != ref.Generation {
		t.Fatal(value, endpoints, err)
	}
	endpoints.err = errors.New("old generation unavailable")
	if _, err = resolver.resolve(t.Context(), ref); !errors.Is(err, endpoints.err) {
		t.Fatal(err)
	}
}
