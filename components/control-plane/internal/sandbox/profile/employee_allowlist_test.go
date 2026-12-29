package environmentconfig_test

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	ec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

func TestWorkspaceVariableEmployeeAllowlistZeroByteIsolation(t *testing.T) {
	svc, _ := variableService(t)
	wsAdmin := iam.Principal{
		SubjectID:    "user-admin",
		WorkspaceIDs: []string{"ws-fin"},
		Memberships:  []iam.Membership{{WorkspaceID: "ws-fin", Role: iam.WorkspaceAdmin}},
	}
	env, err := svc.SaveEnvironment(t.Context(), wsAdmin, ec.SaveEnvironmentRequest{
		Environment: ec.Environment{
			WorkspaceID: "ws-fin",
			Name:        "默认托管环境",
			Description: "共享连接运行环境",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	saved, err := svc.SaveVariable(t.Context(), wsAdmin, ec.SaveVariableRequest{
		EnvironmentID:      env.ID,
		Key:                "ERP_SIGN_SECRET",
		Binding:            literal("erp-secret-v1"),
		Secret:             true,
		AllowedEmployeeIDs: []string{"emp-audit"},
		ExpectedRevision:   0,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !saved.EmployeeAllowlistSet || !slices.Equal(saved.AllowedEmployeeIDs, []string{"emp-audit"}) {
		t.Fatalf("unexpected allowlist projection: %+v", saved)
	}

	updated, err := svc.SaveVariable(t.Context(), wsAdmin, ec.SaveVariableRequest{
		EnvironmentID:    env.ID,
		Key:              "ERP_SIGN_SECRET",
		Binding:          literal("erp-secret-v2"),
		Secret:           true,
		ExpectedRevision: saved.Revision,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !updated.EmployeeAllowlistSet || !slices.Equal(updated.AllowedEmployeeIDs, []string{"emp-audit"}) {
		t.Fatalf("expected omitted allowedEmployeeIds on value rotation to preserve allowlist: %+v", updated)
	}

	_, err = svc.SaveTemplate(t.Context(), wsAdmin, ec.SaveTemplateRequest{
		ArtifactKind:    ec.ArtifactMCP,
		ArtifactID:      "erp-mcp",
		ArtifactVersion: "1.0.0",
		WorkspaceID:     "ws-fin",
		Content:         json.RawMessage(`{"mcpServers":{"erp":{"url":"https://erp.example.test/mcp","headers":{"X-ERP-Secret":"{{platform.ERP_SIGN_SECRET}}"}}}}`),
		PlatformKeys:    []string{"ERP_SIGN_SECRET"},
		OwnKeys:         []string{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Publish(t.Context(), wsAdmin, ec.PublishRequest{
		ArtifactKind:     ec.ArtifactMCP,
		ArtifactID:       "erp-mcp",
		ArtifactVersion:  "1.0.0",
		WorkspaceID:      "ws-fin",
		Version:          "1.0.0",
		ExpectedRevision: 1,
	}); err != nil {
		t.Fatal(err)
	}

	unauthCtx := artifactruntime.WithEmployeeID(t.Context(), "emp-legal")
	previewUnauth, err := svc.Preview(unauthCtx, wsAdmin, ec.ResolveRequest{
		ArtifactKind:    ec.ArtifactMCP,
		ArtifactID:      "erp-mcp",
		ArtifactVersion: "1.0.0",
		TemplateVersion: "1.0.0",
		WorkspaceID:     "ws-fin",
		EnvironmentID:   env.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if previewUnauth.Ready || len(previewUnauth.MissingKeys) == 0 {
		t.Fatalf("expected unauthorized employee preview to report missing keys, got %+v", previewUnauth)
	}

	_, err = svc.ResolveForUse(unauthCtx, wsAdmin, ec.ResolveRequest{
		ArtifactKind:    ec.ArtifactMCP,
		ArtifactID:      "erp-mcp",
		ArtifactVersion: "1.0.0",
		TemplateVersion: "1.0.0",
		WorkspaceID:     "ws-fin",
		EnvironmentID:   env.ID,
		UseID:           "use-unauth",
	})
	var unauthErr *ec.EmployeeUnauthorizedKeysError
	if !errors.Is(err, ec.ErrMissingKeys) || !errors.As(err, &unauthErr) || unauthErr.EmployeeID != "emp-legal" {
		t.Fatalf("expected EmployeeUnauthorizedKeysError for emp-legal, got %v", err)
	}

	plainUnauth, vaultsUnauth, _, err := svc.ResolveEnvironmentValuesWithVault(unauthCtx, wsAdmin, env.ID, []string{"ERP_SIGN_SECRET"})
	if !errors.As(err, &unauthErr) || len(plainUnauth) != 0 || len(vaultsUnauth) != 0 {
		t.Fatalf("expected 0 bytes injected for unauthorized employee skill env, got plain=%v vaults=%v err=%v", plainUnauth, vaultsUnauth, err)
	}

	authCtx := artifactruntime.WithEmployeeID(t.Context(), "emp-audit")
	snapAuth, err := svc.ResolveForUse(authCtx, wsAdmin, ec.ResolveRequest{
		ArtifactKind:    ec.ArtifactMCP,
		ArtifactID:      "erp-mcp",
		ArtifactVersion: "1.0.0",
		TemplateVersion: "1.0.0",
		WorkspaceID:     "ws-fin",
		EnvironmentID:   env.ID,
		UseID:           "use-auth",
	})
	if err != nil || !json.Valid(snapAuth.RenderedContent) {
		t.Fatalf("expected authorized employee to resolve MCP configuration, got err=%v", err)
	}
	plainAuth, _, missingAuth, err := svc.ResolveEnvironmentValuesWithVault(authCtx, wsAdmin, env.ID, []string{"ERP_SIGN_SECRET"})
	if err != nil || len(missingAuth) != 0 || plainAuth["ERP_SIGN_SECRET"] != "erp-secret-v2" {
		t.Fatalf("expected authorized employee skill env to receive secret, got plain=%v missing=%v err=%v", plainAuth, missingAuth, err)
	}
}
