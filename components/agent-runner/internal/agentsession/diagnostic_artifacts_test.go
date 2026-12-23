package agentsession

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic/codemode"
)

func diagnosticArtifactRequest() sandboxdiagnostic.Request {
	request := diagnosticRequest("inspect")
	request.Model, request.Question = nil, ""
	request.Origin = &sandboxdiagnostic.Origin{ConversationID: "conversation-1", TurnID: "turn-1", ProjectID: "project-1", AudienceKind: "user", AudienceID: "user-1"}
	return request
}

func TestDiagnosticArtifactIdentityBindsEveryTrustedScopeField(t *testing.T) {
	request := diagnosticArtifactRequest()
	record := codemode.Record{Identity: diagnosticCodeMethodIdentity(request, "native-session", nil, nil)}
	if !diagnosticArtifactMatches(record, request) {
		t.Fatal("trusted scope rejected")
	}
	changes := map[string]func(*sandboxdiagnostic.Request){
		"user":                 func(r *sandboxdiagnostic.Request) { r.UserID += "-other" },
		"delegation":           func(r *sandboxdiagnostic.Request) { r.DelegationID += "-other" },
		"context":              func(r *sandboxdiagnostic.Request) { r.ContextID += "-other" },
		"kind":                 func(r *sandboxdiagnostic.Request) { r.Target.Kind = "task" },
		"target":               func(r *sandboxdiagnostic.Request) { r.Target.ID += "-other" },
		"workspace":            func(r *sandboxdiagnostic.Request) { r.Target.WorkspaceID += "-other" },
		"owner":                func(r *sandboxdiagnostic.Request) { r.Target.OwnerID += "-other" },
		"runtime-generation":   func(r *sandboxdiagnostic.Request) { r.Target.Generation++ },
		"execution-generation": func(r *sandboxdiagnostic.Request) { r.Target.ExecutionGeneration++ },
		"work-node":            func(r *sandboxdiagnostic.Request) { r.Target.WorkNodeID += "-other" },
		"attempt":              func(r *sandboxdiagnostic.Request) { r.Target.Attempt++ },
		"node":                 func(r *sandboxdiagnostic.Request) { r.Target.NodeID += "-other" },
		"attempt-id":           func(r *sandboxdiagnostic.Request) { r.Target.AttemptID += "-other" },
		"conversation":         func(r *sandboxdiagnostic.Request) { r.Origin.ConversationID += "-other" },
		"turn":                 func(r *sandboxdiagnostic.Request) { r.Origin.TurnID += "-other" },
		"project":              func(r *sandboxdiagnostic.Request) { r.Origin.ProjectID += "-other" },
		"audience-kind":        func(r *sandboxdiagnostic.Request) { r.Origin.AudienceKind += "-other" },
		"audience":             func(r *sandboxdiagnostic.Request) { r.Origin.AudienceID += "-other" },
		"missing-origin":       func(r *sandboxdiagnostic.Request) { r.Origin = nil },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			modified := diagnosticArtifactRequest()
			change(&modified)
			if diagnosticArtifactMatches(record, modified) {
				t.Fatal("different scope accepted")
			}
		})
	}
	for _, identity := range []string{"{", `{}`, diagnosticCodeMethodIdentity(request, "", nil, nil)} {
		if diagnosticArtifactMatches(codemode.Record{Identity: identity}, request) {
			t.Fatal("unbound identity accepted")
		}
	}
	var stored diagnosticArtifactIdentity
	if err := json.Unmarshal([]byte(record.Identity), &stored); err != nil || stored.Origin == nil || *stored.Origin != *request.Origin {
		t.Fatalf("origin not persisted: %+v err=%v", stored, err)
	}
}

func TestDiagnosticArtifactProviderRejectsMissingScopeAndCancellation(t *testing.T) {
	manager, _, _ := diagnosticTestManager(t, "codex")
	provider := &diagnosticArtifactProvider{manager: manager}
	request := diagnosticArtifactRequest()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if journal, err := provider.open(ctx, request); err == nil || journal != nil {
		t.Fatal("canceled operation opened journal")
	}
	for _, change := range []func(*sandboxdiagnostic.Request){
		func(r *sandboxdiagnostic.Request) { r.UserID = "" },
		func(r *sandboxdiagnostic.Request) { r.DelegationID = "" },
		func(r *sandboxdiagnostic.Request) { r.ContextID = "" },
		func(r *sandboxdiagnostic.Request) { r.Origin = nil },
		func(r *sandboxdiagnostic.Request) { r.Target.Generation++ },
		func(r *sandboxdiagnostic.Request) { r.Target.OwnerID = "other" },
	} {
		modified := request
		change(&modified)
		if journal, err := provider.open(t.Context(), modified); err == nil || journal != nil {
			t.Fatal("unbound operation opened journal")
		}
	}
}
