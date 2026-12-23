package environmentconfig_test

import (
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	ec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	binding "github.com/SkyMythos-ai/fusion-harness/contracts/valuebinding/v1"
)

// seedLegacyVariableReference 模拟升级前的密文存量，不能通过当前保存入口创建引用。
func seedLegacyVariableReference(t *testing.T, s *ec.Service, p iam.Principal, environmentID, key, target string, secret bool) {
	t.Helper()
	if err := ec.SeedLegacyVariableReference(t.Context(), s, p, environmentID, key, target, secret); err != nil {
		t.Fatal(err)
	}
}

func TestEnvironmentVariablesRejectReferenceWritesInEveryScope(t *testing.T) {
	s, _ := variableService(t)
	p := admin()
	personal, err := s.PersonalEnvironment(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := s.SaveEnvironment(t.Context(), p, ec.SaveEnvironmentRequest{Environment: ec.Environment{Name: "Workspace", WorkspaceID: "team"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"default", personal.ID, workspace.ID} {
		t.Run(id, func(t *testing.T) {
			saveVariable(t, s, p, id, "KEY", literal("env.MISSING"), true, 0)
			for _, request := range []ec.SaveVariableRequest{
				{EnvironmentID: id, Key: "ALIAS", Binding: binding.Value{Kind: "envRef", Key: "KEY"}},
				{EnvironmentID: id, Key: "KEY", Binding: binding.Value{Kind: "envRef", Key: "MISSING"}, ExpectedRevision: 1},
			} {
				if _, err := s.SaveVariable(t.Context(), p, request); !errors.Is(err, ec.ErrInvalid) {
					t.Fatalf("reference write accepted: %v", err)
				}
			}
			values, missing, err := s.ResolveEnvironmentValues(t.Context(), p, id, []string{"KEY"})
			if err != nil || len(missing) != 0 || values["KEY"] != "env.MISSING" {
				t.Fatalf("rejected writes changed literal: %v %v %v", values, missing, err)
			}
			variables, err := s.ListVariables(t.Context(), p, id)
			if err != nil || len(variables) != 1 || variables[0].Revision != 1 || variables[0].Binding.Value != nil {
				t.Fatalf("rejected reference changed safe projection: %+v %v", variables, err)
			}
		})
	}
}

func TestLegacyReferenceOnlyChangesAfterExplicitValueReplacement(t *testing.T) {
	s, _ := variableService(t)
	p := admin()
	env, err := s.PersonalEnvironment(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	saveVariable(t, s, p, env.ID, "KEY", literal("private-value"), true, 0)
	seedLegacyVariableReference(t, s, p, env.ID, "ALIAS", "KEY", false)
	for _, value := range []binding.Value{{Kind: "envRef", Key: "KEY"}, {Kind: "literal"}} {
		_, err := s.SaveVariable(t.Context(), p, ec.SaveVariableRequest{EnvironmentID: env.ID, Key: "ALIAS", Binding: value, Secret: true, ExpectedRevision: 1})
		if !errors.Is(err, ec.ErrInvalid) {
			t.Fatalf("implicit reference rewrite accepted: %v", err)
		}
	}
	values, missing, err := s.ResolveEnvironmentValues(t.Context(), p, env.ID, []string{"ALIAS"})
	if err != nil || len(missing) != 0 || values["ALIAS"] != "private-value" {
		t.Fatalf("legacy reference lost before replacement: %v %v %v", values, missing, err)
	}
	saved := saveVariable(t, s, p, env.ID, "ALIAS", literal("env.KEY"), true, 1)
	if saved.Binding.Kind != "literal" || saved.Binding.Value != nil || saved.Revision != 2 {
		t.Fatalf("replacement projection: %+v", saved)
	}
	if err = s.DeleteVariable(t.Context(), p, ec.DeleteVariableRequest{EnvironmentID: env.ID, Key: "KEY", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	values, missing, err = s.ResolveEnvironmentValues(t.Context(), p, env.ID, []string{"ALIAS"})
	if err != nil || len(missing) != 0 || values["ALIAS"] != "env.KEY" {
		t.Fatalf("replacement still depended on deleted target: %v %v %v", values, missing, err)
	}
}
