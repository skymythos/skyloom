package developmentenvironment

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

type reclamationEnvironmentFailure struct {
	*memoryPersonalEnvironmentRepository
}

func (reclamationEnvironmentFailure) GetPersonalEnvironment(context.Context, string) (PersonalEnvironment, error) {
	return PersonalEnvironment{}, errors.New("environment registry unavailable")
}

func TestRegisteredExecutionEndpointUsesOnlyExistingFixedOwnerTarget(t *testing.T) {
	for _, scenario := range []string{"ready", "owner", "target", "generation", "empty-owner", "empty-target", "zero-generation", "stopped", "deleted", "not-ready", "missing-ip", "describe-error", "registry-error"} {
		t.Run(scenario, func(t *testing.T) {
			now := time.Now().UTC()
			repo := newMemoryPersonalEnvironmentRepository()
			provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true, PodIP: "10.0.0.8", ObservedGeneration: 4}}
			service := newPersonalService(t, repo, provider, &now)
			if _, err := service.Create(t.Context(), identity.Principal{SubjectID: "owner"}, CreateRequest{Name: "existing"}); err != nil {
				t.Fatal(err)
			}
			record, err := repo.GetPersonalEnvironment(t.Context(), "owner")
			if err != nil {
				t.Fatal(err)
			}
			owner, target, generation := "owner", record.ID, uint64(4)
			switch scenario {
			case "owner":
				owner = "foreign"
			case "target":
				target = "current-default"
			case "generation":
				generation++
			case "empty-owner":
				owner = ""
			case "empty-target":
				target = ""
			case "zero-generation":
				generation = 0
			case "stopped":
				record.DesiredState = DesiredStopped
				repo.values[owner] = record
			case "deleted":
				record.DeletedAt = &now
				repo.values[owner] = record
			case "not-ready":
				provider.status.Ready = false
			case "missing-ip":
				provider.status.PodIP = ""
			case "describe-error":
				provider.getErr = errors.New("runtime offline")
			case "registry-error":
				service.repository = reclamationEnvironmentFailure{repo}
			}
			before := repo.values["owner"]
			address, actual, err := service.RegisteredExecutionEndpoint(t.Context(), owner, target, generation)
			if scenario == "ready" {
				if err != nil || address != "http://10.0.0.8:8081" || actual != generation {
					t.Fatal(address, actual, err)
				}
			} else if err == nil {
				t.Fatal("invalid frozen target resolved", scenario, address, actual)
			}
			after := repo.values["owner"]
			if after.Revision != before.Revision || !after.LastActivityAt.Equal(before.LastActivityAt) || provider.createCount != 1 || provider.startCount != 0 {
				t.Fatal("reclamation lookup changed lifecycle or started a replacement")
			}
		})
	}
}
