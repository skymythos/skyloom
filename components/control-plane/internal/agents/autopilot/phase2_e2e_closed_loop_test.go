package autopilot_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	ec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	sandboxprofiletest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxprofiletest"
	mcpgw "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	binding "github.com/SkyMythos-ai/fusion-harness/contracts/valuebinding/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

type noopEnvCipher struct{}

func (noopEnvCipher) Version() string { return "v1" }
func (noopEnvCipher) Wrap(_ context.Context, plain, _ []byte) (string, error) {
	return string(plain), nil
}
func (noopEnvCipher) Unwrap(_ context.Context, _, wrapped string, _ []byte) ([]byte, error) {
	return []byte(wrapped), nil
}

type noopArtifactAuth struct{}

func (noopArtifactAuth) AuthorizeArtifact(context.Context, iam.Principal, ec.ArtifactRef, ec.Action) error {
	return nil
}

type allowMCPPolicy struct{}

func (allowMCPPolicy) EffectiveMCPAssetPolicy(context.Context, string) (assetlibrary.MCPAssetPolicy, error) {
	return assetlibrary.MCPAssetPolicy{Enabled: true, DefaultPolicy: assetlibrary.MCPToolPolicyAllow}, nil
}

type gatewayForwardingResolver struct {
	upstreamURL string
	signingKey  []byte
}

func (g *gatewayForwardingResolver) ResolveManagedMCP(ctx context.Context, _ iam.Principal, _ string, b artifactruntime.Binding, scope mcpgw.ManagedToolScope) (artifactruntime.Payload, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.upstreamURL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call"}`))
	if err != nil {
		return artifactruntime.Payload{}, err
	}
	req.Header.Set("X-Fusion-Caller-Context", "forged-director-context")
	req.Header.Set("X-Fusion-Caller-Signature", "forged-signature")
	req.Header.Set("X-Fusion-Caller-User-Id", "spoofed-sales-director")
	mcpgw.StripCallerIdentityHeaders(req.Header)
	if scope.CallerIdentity == nil {
		return artifactruntime.Payload{}, errors.New("missing caller identity")
	}
	signedHeaders, err := mcpgw.SignCallerIdentityHeaders(*scope.CallerIdentity, g.signingKey, time.Now().UTC())
	if err != nil {
		return artifactruntime.Payload{}, err
	}
	for k, v := range signedHeaders {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return artifactruntime.Payload{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return artifactruntime.Payload{}, errors.New("upstream rejected verified caller identity")
	}
	return artifactruntime.Payload{
		Configurations: []artifactruntime.Configuration{{
			Binding: b,
			Content: json.RawMessage(`{"mcpServers":{"` + b.ID + `":{"url":"` + g.upstreamURL + `"}}}`),
		}},
	}, nil
}

func TestPhase2ClosedLoop_EmployeeAllowlist_SkillRequiredSecrets_AndVerifiedCallerIdentity(t *testing.T) {
	wsAdmin := iam.Principal{
		SubjectID:    "user-admin",
		DisplayName:  "Admin",
		Status:       iam.UserActive,
		WorkspaceIDs: []string{"ws-fin"},
		Memberships:  []iam.Membership{{WorkspaceID: "ws-fin", Role: iam.WorkspaceAdmin}},
	}
	envSvc, err := ec.New(sandboxprofiletest.NewMemoryRepository(), noopEnvCipher{}, noopArtifactAuth{})
	if err != nil {
		t.Fatal(err)
	}
	wsEnv, err := envSvc.SaveEnvironment(t.Context(), wsAdmin, ec.SaveEnvironmentRequest{
		Environment: ec.Environment{
			WorkspaceID: "ws-fin",
			Name:        "default",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	erpSignVal := "sig_live_reconcile_secret"
	unrelatedVal := "db_super_secret_unused"
	if _, err := envSvc.SaveVariable(t.Context(), wsAdmin, ec.SaveVariableRequest{
		EnvironmentID:      wsEnv.ID,
		Key:                "ERP_SIGN_SECRET",
		Binding:            binding.Value{Kind: "literal", Value: &erpSignVal, Secret: true},
		Secret:             true,
		AllowedEmployeeIDs: []string{"emp-audit"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := envSvc.SaveVariable(t.Context(), wsAdmin, ec.SaveVariableRequest{
		EnvironmentID:      wsEnv.ID,
		Key:                "UNRELATED_DB_PASSWORD",
		Binding:            binding.Value{Kind: "literal", Value: &unrelatedVal, Secret: true},
		Secret:             true,
		AllowedEmployeeIDs: []string{"emp-audit"},
	}); err != nil {
		t.Fatal(err)
	}

	skillMD := []byte("---\nname: bill-reconcile\ndescription: Reconcile paginated customer bills\nrequiredSecrets:\n  - ERP_SIGN_SECRET\n---\n\nRun scripts/reconcile_pages.py\n")
	declaredKeys, err := skillbundle.ExtractRequiredSecrets(skillMD)
	if err != nil || len(declaredKeys) != 1 || declaredKeys[0] != "ERP_SIGN_SECRET" {
		t.Fatalf("unexpected extracted requiredSecrets: keys=%v err=%v", declaredKeys, err)
	}

	unauthCtx := artifactruntime.WithEmployeeID(t.Context(), "emp-legal")
	plainUnauth, vaultsUnauth, _, err := envSvc.ResolveEnvironmentValuesWithVault(unauthCtx, wsAdmin, wsEnv.ID, declaredKeys)
	var unauthErr *ec.EmployeeUnauthorizedKeysError
	if !errors.As(err, &unauthErr) || unauthErr.EmployeeID != "emp-legal" || len(plainUnauth) != 0 || len(vaultsUnauth) != 0 {
		t.Fatalf("expected 0-byte fail-closed isolation for unauthorized employee, got plain=%v vaults=%v err=%v", plainUnauth, vaultsUnauth, err)
	}

	authCtx := artifactruntime.WithEmployeeID(t.Context(), "emp-audit")
	plainAuth, _, missingAuth, err := envSvc.ResolveEnvironmentValuesWithVault(authCtx, wsAdmin, wsEnv.ID, declaredKeys)
	if err != nil || len(missingAuth) != 0 || len(plainAuth) != 1 || plainAuth["ERP_SIGN_SECRET"] != erpSignVal {
		t.Fatalf("expected only declared skill secret ERP_SIGN_SECRET to be injected, got plain=%v missing=%v err=%v", plainAuth, missingAuth, err)
	}
	if _, leaked := plainAuth["UNRELATED_DB_PASSWORD"]; leaked {
		t.Fatalf("undeclared workspace secret leaked into skill sandbox")
	}

	signingKey := []byte("0123456789abcdef0123456789abcdef")
	var verifiedModes []string
	upstreamMCP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Fusion-Caller-User-Id") != "" {
			t.Errorf("forged X-Fusion-Caller-User-Id was not stripped: %q", r.Header.Get("X-Fusion-Caller-User-Id"))
			w.WriteHeader(http.StatusForbidden)
			return
		}
		caller, verifyErr := mcpgw.VerifyCallerIdentityHeaders(r.Header, signingKey, time.Now().UTC(), 5*time.Minute)
		if verifyErr != nil {
			t.Errorf("failed to verify caller identity signature: %v", verifyErr)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if caller.ActorUserID != "user-sales-wang" || caller.EmployeeID != "emp-audit" || caller.ExternalOpenID != "ou_feishu_wang" {
			t.Errorf("unexpected verified caller claims: %+v", caller)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		verifiedModes = append(verifiedModes, caller.CredentialMode)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(upstreamMCP.Close)

	gw := &gatewayForwardingResolver{upstreamURL: upstreamMCP.URL, signingKey: signingKey}
	resolver := autopilot.NewAuthorizedSessionMCPResolver(gw, allowMCPPolicy{})

	callCtx := autopilot.WithGroupExecutionOptions(authCtx, autopilot.GroupExecutionOptions{
		TriggerMode:       "interactive",
		ExternalProvider:  "feishu",
		ExternalTenantKey: "tenant-fin",
		ExternalOpenID:    "ou_feishu_wang",
		ExternalChatID:    "oc_billing_chat",
	})
	callerPrincipal := iam.Principal{
		SubjectID:    "user-sales-wang",
		DisplayName:  "王磊",
		Email:        "wang@skymythos.ai",
		Status:       iam.UserActive,
		WorkspaceIDs: []string{"ws-fin"},
	}
	bindings := []autopilot.MCPBinding{
		{MCPID: "mcp/11111111-1111-4111-8111-111111111111@1.0.0", CredentialMode: autopilot.CredentialModeWorkspace},
		{MCPID: "mcp/22222222-2222-4222-8222-222222222222@1.0.0", CredentialMode: autopilot.CredentialModeOBO},
	}
	servers, _, err := resolver(callCtx, callerPrincipal, "ws-fin", wsEnv.ID, "sess-feishu-001", bindings)
	if err != nil || len(servers) != 2 {
		t.Fatalf("expected both workspace and obo MCP bindings to succeed with verified caller identity, got servers=%d err=%v", len(servers), err)
	}
	if strings.Join(verifiedModes, ",") != "workspace,obo" {
		t.Fatalf("expected downstream MCP to verify caller identity in both workspace and obo modes, got %v", verifiedModes)
	}
}
