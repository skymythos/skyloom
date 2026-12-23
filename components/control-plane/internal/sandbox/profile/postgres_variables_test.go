package environmentconfig_test

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	ec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	binding "github.com/SkyMythos-ai/fusion-harness/contracts/valuebinding/v1"
)

func TestPostgresPersonalVariablesMigrationAndConcurrentCAS(t *testing.T) {
	repo, service, _ := listFixture(t)
	p := iam.Principal{SubjectID: "alice"}
	personal, err := service.PersonalEnvironment(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	again, err := service.PersonalEnvironment(t.Context(), p)
	if err != nil || again.ID != personal.ID {
		t.Fatalf("personal not stable %+v %v", again, err)
	}
	value := "encrypted-private"
	saved, err := service.SaveVariable(t.Context(), p, ec.SaveVariableRequest{EnvironmentID: personal.ID, Key: "KEY", Binding: binding.Value{Kind: "literal", Value: &value}, Secret: true})
	if err != nil || saved.Binding.Value != nil {
		t.Fatalf("save %+v %v", saved, err)
	}
	batch, err := repo.ListEnvironmentVariablesIn(t.Context(), []string{personal.ID})
	if err != nil || len(batch) != 1 || batch[0].ArtifactKind != "environment-variable" || strings.Contains(batch[0].Ciphertext, value) {
		t.Fatalf("batch variable persistence rows=%d err=%v", len(batch), err)
	}
	values, missing, err := service.ResolveEnvironmentValues(t.Context(), p, personal.ID, []string{"KEY"})
	if err != nil || len(missing) > 0 || values["KEY"] != value {
		t.Fatalf("resolved %v %v %v", values, missing, err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for _, replacement := range []string{"left", "right"} {
		wg.Go(func() {
			<-start
			_, err := service.SaveVariable(t.Context(), p, ec.SaveVariableRequest{EnvironmentID: personal.ID, Key: "KEY", Binding: binding.Value{Kind: "literal", Value: &replacement}, Secret: true, ExpectedRevision: saved.Revision})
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
		t.Fatalf("transaction CAS accepted %d rejected %d", accepted, rejected)
	}

	value = "env.MISSING"
	saved, err = service.SaveVariable(t.Context(), p, ec.SaveVariableRequest{EnvironmentID: personal.ID, Key: "KEY", Binding: binding.Value{Kind: "literal", Value: &value}, Secret: true, ExpectedRevision: saved.Revision + 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.SaveVariable(t.Context(), p, ec.SaveVariableRequest{EnvironmentID: personal.ID, Key: "ALIAS", Binding: binding.Value{Kind: "envRef", Key: "KEY"}}); !errors.Is(err, ec.ErrInvalid) {
		t.Fatalf("environment alias accepted: %v", err)
	}
	values, missing, err = service.ResolveEnvironmentValues(t.Context(), p, personal.ID, []string{"KEY"})
	if err != nil || len(missing) != 0 || values["KEY"] != value {
		t.Fatalf("literal text was reinterpreted: %v %v %v", values, missing, err)
	}

	_, err = service.SaveTemplate(t.Context(), p, ec.SaveTemplateRequest{ArtifactKind: ec.ArtifactSkill, ArtifactID: "test-skill", ArtifactVersion: "1.0.0", Content: json.RawMessage(`{"files":[{"path":"SKILL.md","content":{"kind":"envRef","key":"KEY"}}]}`)})
	if err != nil {
		t.Fatal(err)
	}
	request := ec.ResolveRequest{ArtifactKind: ec.ArtifactSkill, ArtifactID: "test-skill", ArtifactVersion: "1.0.0", TemplateVersion: "current", EnvironmentID: personal.ID, UseID: "frozen-typed-postgres"}
	frozen, err := service.ResolveForUse(t.Context(), p, request)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(frozen.RenderedContent), value) || strings.Contains(string(frozen.MaskedRenderedContent), value) {
		t.Fatal("typed snapshot render/mask failed")
	}
	if err = service.DeleteVariable(t.Context(), p, ec.DeleteVariableRequest{EnvironmentID: personal.ID, Key: "KEY", ExpectedRevision: saved.Revision}); err != nil {
		t.Fatal(err)
	}
	replay, err := service.ResolveForUse(t.Context(), p, request)
	if err != nil || string(replay.RenderedContent) != string(frozen.RenderedContent) {
		t.Fatalf("frozen typed snapshot after deletion: %v", err)
	}
	if _, missing, err = service.ResolveEnvironmentValues(t.Context(), p, personal.ID, []string{"KEY"}); err != nil || len(missing) != 1 {
		t.Fatalf("deleted value %v %v", missing, err)
	}
}
