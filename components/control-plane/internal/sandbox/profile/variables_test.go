package environmentconfig_test

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	ec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	sandboxprofiletest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxprofiletest"
	binding "github.com/SkyMythos-ai/fusion-harness/contracts/valuebinding/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentcli"
)

func literal(value string) binding.Value { return binding.Value{Kind: "literal", Value: &value} }
func variableService(t *testing.T) (*ec.Service, *sandboxprofiletest.MemoryRepository) {
	t.Helper()
	r := sandboxprofiletest.NewMemoryRepository()
	s, e := ec.New(r, testCipher{}, &allowAuthorizer{})
	if e != nil {
		t.Fatal(e)
	}
	return s, r
}
func saveVariable(t *testing.T, s *ec.Service, p iam.Principal, e, key string, v binding.Value, secret bool, revision uint64) ec.Variable {
	t.Helper()
	out, err := s.SaveVariable(t.Context(), p, ec.SaveVariableRequest{EnvironmentID: e, Key: key, Binding: v, Secret: secret, ExpectedRevision: revision})
	if err != nil {
		t.Fatal(err)
	}
	return out
}
func TestPersonalEnvironmentOwnershipAndMetadata(t *testing.T) {
	s, _ := variableService(t)
	alice := iam.Principal{SubjectID: "alice"}
	bob := iam.Principal{SubjectID: "bob"}
	a, err := s.PersonalEnvironment(t.Context(), alice)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.PersonalEnvironment(t.Context(), bob)
	if err != nil {
		t.Fatal(err)
	}
	if a.ID == b.ID || a.ID == "default" || a.Scope != ec.ScopePersonal || a.OwnerUserID != "alice" {
		t.Fatalf("scope: %+v %+v", a, b)
	}
	if _, err = s.GetEnvironment(t.Context(), bob, a.ID); !errors.Is(err, ec.ErrForbidden) {
		t.Fatalf("cross-user read %v", err)
	}
	if _, err = s.GetEnvironment(t.Context(), admin(), a.ID); !errors.Is(err, ec.ErrForbidden) {
		t.Fatalf("platform admin read personal %v", err)
	}
	for _, p := range []iam.Principal{alice, bob, admin()} {
		envs, err := s.ListEnvironments(t.Context(), p, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, env := range envs {
			if env.OwnerUserID != "" {
				t.Fatal("personal environment leaked into directory")
			}
		}
	}
	a.Name = "我的配置"
	a.OwnerUserID = "bob"
	a.WorkspaceID = "foreign"
	saved, err := s.SaveEnvironment(t.Context(), alice, ec.SaveEnvironmentRequest{Environment: a, ExpectedRevision: a.Revision})
	if err != nil || saved.OwnerUserID != "alice" || saved.WorkspaceID != "" {
		t.Fatalf("metadata ownership %+v %v", saved, err)
	}
	again, err := s.PersonalEnvironment(t.Context(), alice)
	if err != nil || again.ID != saved.ID || again.Revision != saved.Revision {
		t.Fatalf("personal identity changed %+v %v", again, err)
	}
	if err = s.DeleteEnvironment(t.Context(), alice, ec.DeleteEnvironmentRequest{EnvironmentID: a.ID, ExpectedRevision: saved.Revision}); !errors.Is(err, ec.ErrForbidden) {
		t.Fatalf("personal default deleted %v", err)
	}
}
func TestLegacyVariableChainsMaskingCASAndDeletion(t *testing.T) {
	s, _ := variableService(t)
	p := admin()
	env, err := s.PersonalEnvironment(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	seedLegacyVariableReference(t, s, p, env.ID, "SERVICE_ALIAS", "ROOT_KEY", false)
	vars, err := s.ListVariables(t.Context(), p, env.ID)
	if err != nil || vars[0].Resolution.Status != "missing" || vars[0].Resolution.MissingKeys[0] != "ROOT_KEY" {
		t.Fatalf("missing %+v %v", vars, err)
	}
	seedLegacyVariableReference(t, s, p, env.ID, "ROOT_KEY", "SECRET", false)
	secret := saveVariable(t, s, p, env.ID, "SECRET", literal("private-value"), true, 0)
	if secret.Binding.Value != nil || !secret.Resolution.Secret {
		t.Fatal("secret returned")
	}
	vars, err = s.ListVariables(t.Context(), p, env.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range vars {
		if v.Resolution.Status != "resolved" || !v.Resolution.Secret {
			t.Fatalf("sensitivity not propagated %+v", v)
		}
	}
	values, missing, err := s.ResolveEnvironmentValues(t.Context(), p, env.ID, []string{"SERVICE_ALIAS"})
	if err != nil || len(missing) != 0 || values["SERVICE_ALIAS"] != "private-value" {
		t.Fatalf("resolved %v %v %v", values, missing, err)
	}
	if _, err = s.SaveVariable(t.Context(), p, ec.SaveVariableRequest{EnvironmentID: env.ID, Key: "ROOT_KEY", Binding: binding.Value{Kind: "envRef", Key: "SERVICE_ALIAS"}, ExpectedRevision: 1}); !errors.Is(err, ec.ErrInvalid) {
		t.Fatalf("cycle accepted %v", err)
	}
	if _, err = s.SaveVariable(t.Context(), p, ec.SaveVariableRequest{EnvironmentID: env.ID, Key: "SECRET", Binding: literal("stale"), ExpectedRevision: 0}); !errors.Is(err, ec.ErrRevisionConflict) {
		t.Fatalf("stale save %v", err)
	}
	saveVariable(t, s, p, env.ID, "SECRET", binding.Value{Kind: "literal"}, true, secret.Revision)
	if err = s.DeleteVariable(t.Context(), p, ec.DeleteVariableRequest{EnvironmentID: env.ID, Key: "SECRET", ExpectedRevision: 2}); err != nil {
		t.Fatal(err)
	}
	_, missing, err = s.ResolveEnvironmentValues(t.Context(), p, env.ID, []string{"SERVICE_ALIAS"})
	if err != nil || len(missing) != 1 {
		t.Fatalf("delete did not invalidate chain %v %v", missing, err)
	}
}
func TestTypedVariableLegacyMigrationAndNoFallback(t *testing.T) {
	s, _ := variableService(t)
	p := admin()
	env, _ := s.SaveEnvironment(t.Context(), p, ec.SaveEnvironmentRequest{Environment: ec.Environment{Name: "Workspace"}})
	old, err := s.SavePlatformValue(t.Context(), p, ec.SaveValueRequest{EnvironmentID: env.ID, Key: "KEY", Value: "legacy"})
	if err != nil {
		t.Fatal(err)
	}
	vars, err := s.ListVariables(t.Context(), p, env.ID)
	if err != nil || !vars[0].Legacy || vars[0].Binding.Value != nil {
		t.Fatalf("legacy projection %+v %v", vars, err)
	}
	saveVariable(t, s, p, env.ID, "KEY", literal("typed"), false, old.Revision)
	values, _, err := s.ResolveEnvironmentValues(t.Context(), p, env.ID, []string{"KEY"})
	if err != nil || values["KEY"] != "typed" {
		t.Fatalf("typed precedence %v %v", values, err)
	}
	personal, _ := s.PersonalEnvironment(t.Context(), p)
	_, missing, err := s.ResolveEnvironmentValues(t.Context(), p, personal.ID, []string{"KEY"})
	if err != nil || len(missing) != 1 {
		t.Fatalf("cross-environment fallback %v %v", missing, err)
	}
	if err = s.DeleteVariable(t.Context(), p, ec.DeleteVariableRequest{EnvironmentID: env.ID, Key: "KEY", ExpectedRevision: 2}); err != nil {
		t.Fatal(err)
	}
	_, missing, err = s.ResolveEnvironmentValues(t.Context(), p, env.ID, []string{"KEY"})
	if err != nil || len(missing) != 1 {
		t.Fatalf("legacy resurrected %v %v", missing, err)
	}
	empty := saveVariable(t, s, p, env.ID, "EMPTY", literal(""), false, 0)
	if empty.Resolution.Status != "missing" {
		t.Fatal("empty literal ready")
	}
}
func TestVariableConcurrentValueReplacementsUseCAS(t *testing.T) {
	s, _ := variableService(t)
	p := admin()
	env, _ := s.PersonalEnvironment(t.Context(), p)
	saveVariable(t, s, p, env.ID, "KEY", literal("original"), true, 0)
	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for _, value := range []string{"left", "right"} {
		wg.Go(func() {
			<-start
			_, err := s.SaveVariable(t.Context(), p, ec.SaveVariableRequest{EnvironmentID: env.ID, Key: "KEY", Binding: literal(value), Secret: true, ExpectedRevision: 1})
			results <- err
		})
	}
	close(start)
	wg.Wait()
	close(results)
	accepted, rejected := 0, 0
	for err := range results {
		if err == nil {
			accepted++
		} else if errors.Is(err, ec.ErrRevisionConflict) {
			rejected++
		} else {
			t.Fatal(err)
		}
	}
	if accepted != 1 || rejected != 1 {
		t.Fatalf("concurrent CAS accepted=%d rejected=%d", accepted, rejected)
	}
}
func TestTypedRuntimeFreezesSelectedChainAndLiteral(t *testing.T) {
	s, _ := variableService(t)
	p := admin()
	env, _ := s.PersonalEnvironment(t.Context(), p)
	seedLegacyVariableReference(t, s, p, env.ID, "TOOLS_KEY", "ROOT", true)
	root := saveVariable(t, s, p, env.ID, "ROOT", literal("original"), true, 0)
	seedLegacyVariableReference(t, s, p, env.ID, "UNSELECTED", "MISSING", false)
	raw := json.RawMessage(`{"mcpServers":{"tools":{"url":"https://example.test","auth":{"type":"header"},"parameterBindings":{"headers":{"Authorization":{"kind":"envRef","key":"TOOLS_KEY"},"X-Fixed":{"kind":"literal","value":"{{env.UNDEFINED}}"}}}}}}`)
	template, err := s.SaveTemplate(t.Context(), p, ec.SaveTemplateRequest{ArtifactKind: ec.ArtifactMCP, ArtifactID: "tools", ArtifactVersion: "1", Content: raw})
	if err != nil {
		t.Fatal(err)
	}
	if len(template.PlatformKeys) != 1 || template.PlatformKeys[0] != "TOOLS_KEY" {
		t.Fatalf("dependencies %+v", template)
	}
	request := ec.ResolveRequest{ArtifactKind: ec.ArtifactMCP, ArtifactID: "tools", ArtifactVersion: "1", TemplateVersion: "current", EnvironmentID: env.ID, UseID: "run"}
	snapshot, err := s.ResolveForUse(t.Context(), p, request)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(snapshot.RenderedContent), "original") || !strings.Contains(string(snapshot.RenderedContent), "{{env.UNDEFINED}}") || strings.Contains(string(snapshot.RenderedContent), "parameterBindings") {
		t.Fatalf("runtime %s", snapshot.RenderedContent)
	}
	saveVariable(t, s, p, env.ID, "ROOT", literal("rotated"), true, root.Revision)
	replay, err := s.ResolveForUse(t.Context(), p, request)
	if err != nil || string(replay.RenderedContent) != string(snapshot.RenderedContent) {
		t.Fatalf("replay changed %s %v", replay.RenderedContent, err)
	}
	request.UseID = "new-run"
	fresh, err := s.ResolveForUse(t.Context(), p, request)
	if err != nil || !strings.Contains(string(fresh.RenderedContent), "rotated") {
		t.Fatalf("fresh %s %v", fresh.RenderedContent, err)
	}
	request.WorkspaceID = "workspace"
	request.UseID = "personal-asset-scope"
	if _, err = s.ResolveForUse(t.Context(), p, request); err != nil {
		t.Fatalf("personal environment with asset Workspace context %v", err)
	}
}

func TestSkillTypedConfigurationReachesRuntimeWithoutUnusedDependencies(t *testing.T) {
	s, _ := variableService(t)
	p := admin()
	env, err := s.PersonalEnvironment(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	saveVariable(t, s, p, env.ID, "SKILL_CONTENT", literal("runtime skill configuration"), true, 0)
	_, err = s.SaveTemplate(t.Context(), p, ec.SaveTemplateRequest{ArtifactKind: ec.ArtifactSkill, ArtifactID: "skill", ArtifactVersion: "1.0.0", Content: json.RawMessage(`{"files":[{"path":"SKILL.md","content":{"kind":"envRef","key":"SKILL_CONTENT"}},{"path":"fixed.txt","content":{"kind":"literal","value":"{{env.NOT_REFERENCED}}"}}]}`)})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := s.ResolveRuntime(t.Context(), p, "workspace", "skill-use", &artifactruntime.Selection{EnvironmentID: env.ID, Artifacts: []artifactruntime.Binding{{Kind: "skill", ID: "skill", Version: "1.0.0", TemplateVersion: "current"}}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(payload.Configurations[0].Content), "runtime skill configuration") || !strings.Contains(string(payload.Configurations[0].Content), "{{env.NOT_REFERENCED}}") {
		t.Fatalf("skill configuration %s", payload.Configurations[0].Content)
	}
	if err = agentcli.ValidateArtifactConfiguration(payload); err != nil {
		t.Fatalf("typed Skill cannot be materialized: %v", err)
	}
}
