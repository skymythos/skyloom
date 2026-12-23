package agentsservice

import (
	"context"
	"slices"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

type executionScopeEnvironments struct {
	*environmentSet
	valueReads []string
}

func (e *executionScopeEnvironments) ResolveEnvironmentValues(ctx context.Context, p iam.Principal, id string, keys []string) (map[string]string, []string, error) {
	e.valueReads = append(e.valueReads, id)
	return e.environmentSet.ResolveEnvironmentValues(ctx, p, id, keys)
}

func executionScopeFixture(t *testing.T, prohibited environmentconfig.Environment, nodeOverride bool) (*Service, automation.Revision, automation.Run, *executionScopeEnvironments, iam.Principal) {
	t.Helper()
	actor := principal(iam.WorkspaceAdmin)
	actor.PlatformRole = iam.PlatformRoleAdmin
	def := twoNodeDefinition("env-a", "env-b")
	if nodeOverride {
		def.Graph.WorkNodes[1].EnvironmentID = prohibited.ID
	} else {
		def.EnvironmentID = prohibited.ID
	}
	service, store := environmentService(t, def, nil, &fakeWorker{})
	environments := &executionScopeEnvironments{environmentSet: twoEnvironments()}
	environments.environments[prohibited.ID] = prohibited
	environments.values[prohibited.ID] = map[string]string{"MARK": "must-not-read"}
	service.Environments = environments
	service.Principals = func(context.Context, string) (iam.Principal, error) { return actor, nil }
	snapshots := map[string]automation.RunEnvironment{}
	for _, id := range automation.EnvironmentIDs(store.revision.Definition) {
		snapshots[id] = automation.RunEnvironment{EnvironmentID: id, Revision: 1}
	}
	run := automation.Run{ID: "scope-check", WorkspaceID: "w", RunAs: actor.SubjectID, Environments: snapshots}
	return service, store.revision, run, environments, actor
}

func TestAutomationExecutionScopeRejectsPersonalAndPlatformEvenForTheirAdministrator(t *testing.T) {
	for _, prohibited := range []environmentconfig.Environment{
		{ID: "default", Scope: environmentconfig.ScopePlatform},
		{ID: "personal:member", OwnerUserID: "member", Scope: environmentconfig.ScopePersonal},
		{ID: "foreign", WorkspaceID: "another-workspace"},
	} {
		for _, override := range []bool{false, true} {
			service, revision, run, environments, actor := executionScopeFixture(t, prohibited, override)
			_, checkErr := service.Check(t.Context(), actor, revision.Definition)
			_, _, admissionErr := service.admitEnvironments(t.Context(), actor, revision.Definition)
			_, materializeErr := service.Materialize(t.Context(), run, revision)
			for _, err := range []error{checkErr, admissionErr, materializeErr} {
				if refusalCode(err) != CodeEnvironmentScope {
					t.Fatalf("environment %s nodeOverride=%v escaped workspace scope: %v", prohibited.ID, override, err)
				}
			}
			if slices.Contains(environments.valueReads, prohibited.ID) || len(environments.uses) != 0 {
				t.Fatalf("environment %s values or MCP configuration were read before scope refusal", prohibited.ID)
			}
		}
	}
}

func TestAutomationMaterializationRejectsRedirectedEnvironmentSnapshot(t *testing.T) {
	service, revision, run, environments, _ := executionScopeFixture(t, environmentconfig.Environment{ID: "unused"}, true)
	run.Environments["env-a"] = automation.RunEnvironment{EnvironmentID: "env-b", Revision: 1}
	if _, err := service.Materialize(t.Context(), run, revision); refusalCode(err) != CodeEnvironmentScope {
		t.Fatalf("snapshot redirected a node to another environment: %v", err)
	}
	if len(environments.valueReads) != 0 || len(environments.uses) != 0 {
		t.Fatal("redirected snapshot caused configuration reads")
	}
}
