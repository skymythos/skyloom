package environmentconfig_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	ec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	binding "github.com/SkyMythos-ai/fusion-harness/contracts/valuebinding/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/security/secretstorage"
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

type strictHostVault struct {
	entries map[string]strictVaultEntry
	seq     int
}

type strictVaultEntry struct {
	value []byte
	hosts []string
}

func (v *strictHostVault) NormalizeHosts(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, ec.ErrInvalid
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(item), "."))
		if host == "" || host == "*" || strings.Contains(host, "/") {
			return nil, ec.ErrInvalid
		}
		out = append(out, host)
	}
	slices.Sort(out)
	return out, nil
}

func (v *strictHostVault) UpsertManagedVariable(_ context.Context, entryID string, _ secretstorage.Scope, _ string, value []byte, allowedHosts []string) (string, []string, error) {
	hosts, err := v.NormalizeHosts(allowedHosts)
	if err != nil {
		return "", nil, err
	}
	if v.entries == nil {
		v.entries = map[string]strictVaultEntry{}
	}
	id := strings.TrimSpace(entryID)
	if id == "" {
		v.seq++
		id = "vault-entry-" + string(rune('a'+v.seq))
	}
	current := v.entries[id]
	if len(value) > 0 {
		current.value = slices.Clone(value)
	}
	if len(current.value) == 0 {
		return "", nil, ec.ErrInvalid
	}
	current.hosts = hosts
	v.entries[id] = current
	return id, slices.Clone(hosts), nil
}

func (v *strictHostVault) DeleteEntry(_ context.Context, _ secretstorage.Scope, entryID string) error {
	delete(v.entries, entryID)
	return nil
}

func (v *strictHostVault) ResolveSecretValue(_ context.Context, _ secretstorage.Scope, entryID string) (string, error) {
	entry, ok := v.entries[entryID]
	if !ok {
		return "", ec.ErrNotFound
	}
	return string(entry.value), nil
}

func TestSecretVariableWithoutAllowedHostsUsesStandardInjectionWhenVaultConfigured(t *testing.T) {
	s, _ := variableService(t)
	vault := &strictHostVault{}
	s.SetSecretVault(vault)
	p := admin()
	env, err := s.SaveEnvironment(t.Context(), p, ec.SaveEnvironmentRequest{
		Environment: ec.Environment{Name: "Workspace", WorkspaceID: "team"},
	})
	if err != nil {
		t.Fatal(err)
	}
	saved, err := s.SaveVariable(t.Context(), p, ec.SaveVariableRequest{
		EnvironmentID: env.ID,
		Key:           "MAAS_ADMIN_OPENAPI_AUTHORIZATION",
		Binding:       literal("Bearer sk-workspace-123"),
		Secret:        true,
	})
	if err != nil {
		t.Fatalf("save standard secret variable: %v", err)
	}
	if saved.Binding.Value != nil || len(saved.AllowedHosts) != 0 || len(vault.entries) != 0 {
		t.Fatalf("unexpected standard secret state: saved=%+v vault=%d", saved, len(vault.entries))
	}
	plain, bindings, missing, err := s.ResolveEnvironmentValuesWithVault(t.Context(), p, env.ID, []string{"MAAS_ADMIN_OPENAPI_AUTHORIZATION"})
	if err != nil || len(missing) != 0 || len(bindings) != 0 || plain["MAAS_ADMIN_OPENAPI_AUTHORIZATION"] != "Bearer sk-workspace-123" {
		t.Fatalf("standard secret resolution: plain=%v bindings=%+v missing=%v err=%v", plain, bindings, missing, err)
	}
	upgraded, err := s.SaveVariable(t.Context(), p, ec.SaveVariableRequest{
		EnvironmentID:    env.ID,
		Key:              "MAAS_ADMIN_OPENAPI_AUTHORIZATION",
		Binding:          binding.Value{Kind: "literal"},
		Secret:           true,
		AllowedHosts:     []string{"api.partner.local"},
		ExpectedRevision: saved.Revision,
	})
	if err != nil || len(vault.entries) != 1 || len(upgraded.AllowedHosts) != 1 {
		t.Fatalf("upgrade to vault variable: saved=%+v vault=%d err=%v", upgraded, len(vault.entries), err)
	}
	plain, bindings, missing, err = s.ResolveEnvironmentValuesWithVault(t.Context(), p, env.ID, []string{"MAAS_ADMIN_OPENAPI_AUTHORIZATION"})
	if err != nil || len(missing) != 0 || len(plain) != 0 || len(bindings) != 1 {
		t.Fatalf("vault secret resolution: plain=%v bindings=%+v missing=%v err=%v", plain, bindings, missing, err)
	}
	downgraded, err := s.SaveVariable(t.Context(), p, ec.SaveVariableRequest{
		EnvironmentID:    env.ID,
		Key:              "MAAS_ADMIN_OPENAPI_AUTHORIZATION",
		Binding:          binding.Value{Kind: "literal"},
		Secret:           true,
		ExpectedRevision: upgraded.Revision,
	})
	if err != nil || len(vault.entries) != 0 || len(downgraded.AllowedHosts) != 0 {
		t.Fatalf("downgrade to standard secret variable: saved=%+v vault=%d err=%v", downgraded, len(vault.entries), err)
	}
	plain, bindings, missing, err = s.ResolveEnvironmentValuesWithVault(t.Context(), p, env.ID, []string{"MAAS_ADMIN_OPENAPI_AUTHORIZATION"})
	if err != nil || len(missing) != 0 || len(bindings) != 0 || plain["MAAS_ADMIN_OPENAPI_AUTHORIZATION"] != "Bearer sk-workspace-123" {
		t.Fatalf("downgraded standard resolution: plain=%v bindings=%+v missing=%v err=%v", plain, bindings, missing, err)
	}
}
