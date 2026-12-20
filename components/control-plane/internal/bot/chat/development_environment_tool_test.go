package workspaceagent_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
)

type developmentEnvironmentQueryServiceFunc func(context.Context, identity.Principal) ([]developmentenvironment.Environment, error)

func (fn developmentEnvironmentQueryServiceFunc) List(ctx context.Context, principal identity.Principal) ([]developmentenvironment.Environment, error) {
	return fn(ctx, principal)
}

func TestDevelopmentEnvironmentsListQueryToolReturnsSafePersonalSummary(t *testing.T) {
	now := time.Date(2026, 8, 28, 10, 0, 0, 0, time.UTC)
	idleTimeout := 60
	registration, err := workspaceagent.NewDevelopmentEnvironmentsListQueryTool(developmentEnvironmentQueryServiceFunc(func(_ context.Context, principal identity.Principal) ([]developmentenvironment.Environment, error) {
		if principal.SubjectID != "user-a" {
			t.Fatalf("principal = %#v", principal)
		}
		return []developmentenvironment.Environment{{ID: "dev-1", Name: "frontend", Size: "standard", Status: "running", Ready: true, DesiredState: "running", PodIP: "10.0.0.8", CreatedAt: now, IdleTimeoutMinutes: &idleTimeout}}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	registry, err := workspaceagent.NewQueryToolRegistry(registration)
	if err != nil {
		t.Fatal(err)
	}
	tools, err := registry.ResolveForTurn(identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}), &fixedQueryAuthorizer{refs: []workspaceagent.QueryToolRef{{Name: workspaceagent.DevelopmentEnvironmentsListToolName, Version: workspaceagent.DevelopmentEnvironmentsListToolVersion}}}, workspaceagent.QueryToolAuthorizationRequest{TurnID: "turn-1", WorkspaceID: "workspace-a"})
	if err != nil {
		t.Fatal(err)
	}
	output, err := tools[0].ExecuteQuery(identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}), workspaceagent.QueryToolCall{TurnID: "turn-1", WorkspaceID: "workspace-a", Name: workspaceagent.DevelopmentEnvironmentsListToolName, Version: workspaceagent.DevelopmentEnvironmentsListToolVersion, Arguments: json.RawMessage(`{"workspaceId":"workspace-a"}`)})
	if err != nil {
		t.Fatal(err)
	}
	encoded := string(output)
	if strings.Contains(encoded, `"workspaceId"`) || strings.Contains(encoded, `"expiresAt"`) || !strings.Contains(encoded, `"name":"frontend"`) || !strings.Contains(encoded, `"idleTimeoutMinutes":60`) || strings.Contains(encoded, "10.0.0.8") {
		t.Fatalf("safe output = %s", output)
	}
}

func TestDevelopmentEnvironmentReceiptVerifierRejectsForgedResourceAndCanonicalizesReceipt(t *testing.T) {
	proposal := workspaceagent.ActionProposal{ID: "agent-proposal-0123456789abcdef01234567", WorkspaceID: "workspace-a", UserID: "user-a", Kind: workspaceagent.ActionDevelopmentEnvironmentCreate}
	digest := sha256.Sum256([]byte(proposal.ID))
	expectedID := fmt.Sprintf("%x", digest[:8])
	verifier, err := workspaceagent.NewDevelopmentEnvironmentReceiptVerifier(developmentEnvironmentQueryServiceFunc(func(_ context.Context, principal identity.Principal) ([]developmentenvironment.Environment, error) {
		return []developmentenvironment.Environment{{ID: expectedID, OwnerID: principal.SubjectID}}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	if _, err = verifier.VerifyActionReceipt(t.Context(), principal, proposal, workspaceagent.ActionResult{ResourceKind: "development_environment", ResourceID: "forged"}); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("forged receipt error = %v, want ErrInvalid", err)
	}
	result, err := verifier.VerifyActionReceipt(t.Context(), principal, proposal, workspaceagent.ActionResult{ResourceKind: "development_environment", ResourceID: expectedID, Link: "https://attacker.example"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Link != "/w/workspace-a/development-environments" {
		t.Fatalf("canonical receipt = %#v", result)
	}
}
