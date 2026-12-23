package llmgateway

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func activationModel() Model {
	return Model{ProviderID: "example", ModelID: "model-v1", Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}, ContextWindowTokens: 10000, MaxOutputTokens: 1000}
}
func TestSaveActivatedModelsValidationAndLegacy(t *testing.T) {
	r, err := New(Config{Path: filepath.Join(t.TempDir(), "gateways.json"), EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	ctx := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", PlatformRole: identity.PlatformRoleAdmin})
	g := Gateway{ID: "example", Name: "Example", BaseURL: "https://example.com/v1", Models: map[string]Model{"model": activationModel()}}
	m := g.Models["model"]
	m.ContextWindowTokens = 0
	m.MaxOutputTokens = 0
	g.Models["model"] = m
	legacy, err := r.Save(ctx, SaveRequest{Gateway: g})
	if err != nil {
		t.Fatal(err)
	}
	legacy.Name = "Renamed"
	saved, err := r.SaveActivatedModels(ctx, SaveRequest{Gateway: legacy, ExpectedRevision: legacy.Revision})
	if err != nil {
		t.Fatalf("unchanged legacy rejected: %v", err)
	}
	saved.BaseURL = "https://other.example/v1"
	_, err = r.SaveActivatedModels(ctx, SaveRequest{Gateway: saved, ExpectedRevision: saved.Revision})
	var activationErr *ModelActivationError
	if !errors.As(err, &activationErr) || len(activationErr.Issues) != 2 {
		t.Fatalf("expected capacity issues: %#v %v", activationErr, err)
	}
	m = saved.Models["model"]
	m.ContextWindowTokens = 10000
	m.MaxOutputTokens = 1000
	saved.Models["model"] = m
	saved, err = r.SaveActivatedModels(ctx, SaveRequest{Gateway: saved, ExpectedRevision: saved.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.SaveActivatedModels(ctx, SaveRequest{Gateway: saved, ExpectedRevision: saved.Revision - 1}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("expected revision conflict: %v", err)
	}
	if _, err = r.SaveActivatedModels(context.Background(), SaveRequest{Gateway: saved, ExpectedRevision: saved.Revision}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected forbidden: %v", err)
	}
}
func TestActivationIssues(t *testing.T) {
	model := activationModel()
	model.ContextWindowTokens = 100
	model.MaxOutputTokens = 101
	model.ProviderID = "!"
	model.SupportedProtocols = []runnerv1.ModelProtocol{"invalid"}
	model.Pricing.Input = -1
	next := Gateway{Models: map[string]Model{"a": model, "b": model}}
	issues := validateModelActivation(Gateway{}, next)
	fields := map[string]bool{}
	for _, issue := range issues {
		fields[issue.Field+":"+issue.Code] = true
	}
	for _, want := range []string{"modelId:duplicate", "providerId:invalid", "maxOutputTokens:exceeds_context", "supportedProtocols:invalid", "pricing.inputUsdPerMillion:invalid"} {
		if !fields[want] {
			t.Errorf("missing %s: %#v", want, issues)
		}
	}
	model = activationModel()
	model.ContextWindowTokens = 1 << 53
	model.PreferredRuntimeID = "does-not-exist"
	issues = validateActivatedModel("model", model, 1)
	fields = map[string]bool{}
	for _, issue := range issues {
		fields[issue.Field] = true
	}
	if !fields["contextWindowTokens"] || !fields["preferredRuntimeId"] {
		t.Fatalf("missing issues: %#v", issues)
	}
}

func TestSaveActivatedModelsLegacyDerivedProtocolAndDisplayEdit(t *testing.T) {
	r, err := New(Config{Path: filepath.Join(t.TempDir(), "gateways.json"), EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	ctx := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", PlatformRole: identity.PlatformRoleAdmin})
	legacyModel := activationModel()
	legacyModel.ContextWindowTokens, legacyModel.MaxOutputTokens = 0, 0
	legacy, err := r.Save(ctx, SaveRequest{Gateway: Gateway{ID: "example", Name: "Example", BaseURL: "https://example.com/v1", Models: map[string]Model{"model": legacyModel}}})
	if err != nil {
		t.Fatal(err)
	}
	// 前端只提交 supportedProtocols；存量 Protocol 是同一协议的派生字段。
	model := legacy.Models["model"]
	model.Protocol = ""
	model.Pricing.Input = 2
	legacy.Models["model"] = model
	legacy.Name = "Renamed"
	saved, err := r.SaveActivatedModels(ctx, SaveRequest{Gateway: legacy, ExpectedRevision: legacy.Revision})
	if err != nil {
		t.Fatalf("equivalent protocol and display edit should preserve legacy capacity: %v", err)
	}
	if saved.Name != "Renamed" || saved.Models["model"].Pricing.Input != 2 {
		t.Fatalf("edits not saved: %#v", saved)
	}
	updated := saved.Models["model"]
	updated.InputModalities = []string{"audio"}
	if !activationChanged(saved.Models["model"], updated) {
		t.Fatal("expected inputModalities change to trigger activation validation")
	}
	if issues := validateActivatedModel("model", updated, 1); len(issues) != 3 {
		t.Fatalf("expected capacity + inputModalities issues, got %#v", issues)
	}
}
