package application

import (
	"context"
	"errors"
	"strings"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/managedruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	capabilityprovisioner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/capabilityprovisioner"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

const managedAssetID = "0b6f2c1e-7a4d-4c1b-9f3e-2d5a6b7c8d9e"

type stubCatalog struct {
	resolved assetlibrary.ResolvedCapability
	err      error
	last     string
}

func (s *stubCatalog) ResolveCapability(_ context.Context, _ identity.Principal, workspaceID string, ref automation.CapabilityRef) (assetlibrary.ResolvedCapability, error) {
	s.last = workspaceID + " " + ref.String()
	return s.resolved, s.err
}

func managedAssetFixture() (*stubCatalog, assetlibrary.ManagedCapabilityReference, identity.Principal) {
	ref := assetlibrary.ManagedCapabilityReference{Kind: "mcp", AssetID: managedAssetID, Name: "issues", Version: "1.0.0", Digest: "sha256:" + strings.Repeat("a", 64)}
	catalog := &stubCatalog{resolved: assetlibrary.ResolvedCapability{Ref: automation.CapabilityRef{Kind: "mcp", AssetID: managedAssetID, Version: ref.Version}, Name: ref.Name, Digest: strings.Repeat("a", 64), MCP: &assetlibrary.RemoteMCP{Name: "issues", URL: "https://mcp.example.com/mcp"}}}
	return catalog, ref, identity.Principal{SubjectID: "reader", WorkspaceIDs: []string{"ws"}}
}

func TestManagedAssetsValidateExactIdentityAndCurrentAccess(t *testing.T) {
	t.Parallel()
	catalog, ref, principal := managedAssetFixture()
	validator := managedRoleCapabilities{assets: catalog}
	if err := validator.ValidateManagedRoleCapabilities(t.Context(), principal, "ws", []assetlibrary.ManagedCapabilityReference{ref}); err != nil {
		t.Fatal(err)
	}
	if need, err := validator.RequiresConnector(t.Context(), principal, "ws", []assetlibrary.ManagedCapabilityReference{ref}); err != nil || need {
		t.Fatalf("asset incorrectly requires legacy connector: %v %v", need, err)
	}
	catalog.resolved.Digest = strings.Repeat("b", 64)
	if err := validator.ValidateManagedRoleCapabilities(t.Context(), principal, "ws", []assetlibrary.ManagedCapabilityReference{ref}); !errors.Is(err, assetlibrary.ErrInvalid) {
		t.Fatalf("digest mismatch accepted: %v", err)
	}
	catalog.err = assetlibrary.ErrForbidden
	if err := validator.ValidateManagedRoleCapabilities(t.Context(), principal, "ws", []assetlibrary.ManagedCapabilityReference{ref}); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatalf("revoked asset accepted: %v", err)
	}
}

type managedAssetRuntime struct {
	principal string
	selection *artifactruntime.Selection
	err       error
}

func (r *managedAssetRuntime) ResolveRuntime(_ context.Context, p identity.Principal, _ string, _ string, s *artifactruntime.Selection) (artifactruntime.Payload, error) {
	r.principal = p.SubjectID
	r.selection = s
	if r.err != nil {
		return artifactruntime.Payload{}, r.err
	}
	return artifactruntime.Payload{EnvironmentID: s.EnvironmentID, Configurations: []artifactruntime.Configuration{{Binding: s.Artifacts[0], Content: []byte(`{"mcpServers":{"issues":{"url":"https://mcp.example.com/mcp","headers":{"Authorization":"Bearer personal"}}}}`)}}}, nil
}

type resolvedRecordingProvisioner struct {
	recordingProvisioner
	assets []capabilityprovisioner.ResolvedAsset
}

func (p *resolvedRecordingProvisioner) PrepareResolved(_ string, _ string, result capabilityprovisioner.Result, assets []capabilityprovisioner.ResolvedAsset) (capabilityprovisioner.Result, error) {
	p.assets = assets
	return result, nil
}

func TestManagedAssetsPrepareUsesExecutingUsersParameters(t *testing.T) {
	t.Parallel()
	catalog, ref, principal := managedAssetFixture()
	runtime := &managedAssetRuntime{}
	provisioner := &resolvedRecordingProvisioner{}
	preparer := managedRoleCapabilityPreparer{provisioner: provisioner, assets: managedRoleAssetDependencies{catalog: catalog, configurations: runtime}}
	request := managedRolePreparationRequest{TaskID: "task-assets", WorkspaceID: "ws", ReleaseID: "role", ReleaseDigest: "sha256:role", Role: &assetlibrary.ManagedRoleSpec{AgentKind: assetlibrary.AgentExecutionManagedRole, SchemaVersion: "v1", Instructions: "Act", CapabilityRefs: []assetlibrary.ManagedCapabilityReference{ref}}}
	if _, err := preparer.Prepare(t.Context(), principal, request); err != nil {
		t.Fatal(err)
	}
	if runtime.principal != "reader" || runtime.selection.Artifacts[0].ID != managedAssetID || runtime.selection.Artifacts[0].TemplateVersion != ref.Version {
		t.Fatal("personal parameters not bound to executing user and exact asset version")
	}
	if len(provisioner.assets) != 1 || provisioner.assets[0].Headers["Authorization"] != "Bearer personal" || len(provisioner.skills[0]) != 0 {
		t.Fatal("asset was downgraded to legacy name reference or parameters were lost")
	}
	runtime.err = errors.New("personal parameter missing")
	if _, err := preparer.Prepare(t.Context(), principal, request); err == nil {
		t.Fatal("missing parameters accepted")
	}
}

func TestManagedMCPHeadersUseLegacyConnectorOnlyWhenMissing(t *testing.T) {
	t.Parallel()
	remote := sandbox.RemoteMCPLock{CredentialHeaders: map[string]string{"Authorization": "PERSONAL_TOKEN"}}
	if managedMCPNeedsConnector(remote, sandbox.SecretMaterial{"PERSONAL_TOKEN": []byte("personal")}) {
		t.Fatal("rendered personal header requests legacy connector")
	}
	if !managedMCPNeedsConnector(remote, nil) {
		t.Fatal("missing header skipped connector")
	}
	remote.ConnectorSlots = []string{"issues"}
	if !managedMCPNeedsConnector(remote, sandbox.SecretMaterial{"PERSONAL_TOKEN": []byte("personal")}) {
		t.Fatal("connector slot bypassed")
	}
}

func TestManagedAssetsRejectInvalidAndDuplicateReferences(t *testing.T) {
	t.Parallel()
	catalog, ref, principal := managedAssetFixture()
	v := managedRoleCapabilities{assets: catalog}
	if err := v.ValidateManagedRoleCapabilities(t.Context(), principal, "ws", []assetlibrary.ManagedCapabilityReference{ref, ref}); err == nil {
		t.Fatal("duplicate asset accepted")
	}
	skill := ref
	skill.Kind = "skill"
	catalog.resolved.Ref.Kind = "skill"
	catalog.resolved.MCP = nil
	legacy := skill
	legacy.AssetID = ""
	if err := v.ValidateManagedRoleCapabilities(t.Context(), principal, "ws", []assetlibrary.ManagedCapabilityReference{legacy, skill}); err == nil {
		t.Fatal("same-name legacy and asset Skill accepted")
	}
	catalog, ref, principal = managedAssetFixture()
	cases := []struct {
		name      string
		validator managedRoleCapabilities
		ref       assetlibrary.ManagedCapabilityReference
	}{
		{name: "missing catalog", ref: ref},
		{name: "invalid uuid", validator: managedRoleCapabilities{assets: catalog}, ref: func() assetlibrary.ManagedCapabilityReference { x := ref; x.AssetID = "invalid"; return x }()},
		{name: "cli unsupported", validator: managedRoleCapabilities{assets: catalog}, ref: func() assetlibrary.ManagedCapabilityReference { x := ref; x.Kind = "cli"; return x }()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.validator.resolveAssetReference(t.Context(), principal, "ws", tc.ref); err == nil {
				t.Fatal("invalid reference accepted")
			}
		})
	}
	catalog.resolved.MCP = nil
	if _, err := (managedRoleCapabilities{assets: catalog}).resolveAssetReference(t.Context(), principal, "ws", ref); err == nil {
		t.Fatal("MCP without remote definition accepted")
	}
}

func TestManagedProfileReferencesRestoreExactIDsAndRejectAmbiguity(t *testing.T) {
	t.Parallel()
	_, ref, _ := managedAssetFixture()
	profile := []collaborationrun.CapabilityRef{{Kind: ref.Kind, Name: ref.Name, Version: ref.Version, Digest: ref.Digest}}
	lock := collaboration.AgentLock{ManagedRole: &assetlibrary.ManagedRoleSpec{CapabilityRefs: []assetlibrary.ManagedCapabilityReference{ref}}}
	restored, err := managedProfileReferences(lock, profile)
	if err != nil || len(restored) != 1 || restored[0].AssetID != ref.AssetID {
		t.Fatalf("restored %#v: %v", restored, err)
	}
	other := ref
	other.AssetID = "1b6f2c1e-7a4d-4c1b-9f3e-2d5a6b7c8d9e"
	lock.ManagedRole.CapabilityRefs = append(lock.ManagedRole.CapabilityRefs, other)
	if _, err = managedProfileReferences(lock, profile); !errors.Is(err, collaborationrun.ErrConflict) {
		t.Fatalf("ambiguous identity accepted: %v", err)
	}
	profile[0].AssetID = ref.AssetID
	if restored, err = managedProfileReferences(lock, profile); err != nil || len(restored) != 1 || restored[0].AssetID != ref.AssetID {
		t.Fatalf("exact profile identity not selected: %#v, %v", restored, err)
	}
	profile[0].AssetID = "3b6f2c1e-7a4d-4c1b-9f3e-2d5a6b7c8d9e"
	if _, err = managedProfileReferences(lock, profile); !errors.Is(err, collaborationrun.ErrForbidden) {
		t.Fatalf("foreign profile asset accepted: %v", err)
	}
	profile[0].Version = "9.0.0"
	if _, err = managedProfileReferences(lock, profile); !errors.Is(err, collaborationrun.ErrForbidden) {
		t.Fatalf("unpublished identity accepted: %v", err)
	}
}

func TestManagedCapabilityWrapperForwardsAssetDependencies(t *testing.T) {
	t.Parallel()
	catalog, ref, principal := managedAssetFixture()
	provisioner := &resolvedRecordingProvisioner{}
	runtime := &managedAssetRuntime{}
	input := managedruntime.StartRequest{InvocationID: "wrapper", Workspace: managedruntime.WorkspaceBinding{WorkspaceID: "ws"}, Definition: managedruntime.Definition{ReleaseID: "role", ReleaseDigest: "digest", IdentitySource: "employee", RolePrompt: "Act", Capabilities: []assetlibrary.ManagedCapabilityReference{ref}, MCPToolPolicies: map[string]map[string]string{"mcp/" + ref.AssetID + "@" + ref.Version: {"read": "ask", "write": "deny"}}}}
	if _, err := prepareManagedRoleCapabilities(t.Context(), principal, provisioner, input, managedRoleAssetDependencies{catalog: catalog, configurations: runtime}); err != nil {
		t.Fatal(err)
	}
	if len(provisioner.assets) != 1 || provisioner.assets[0].ID != ref.AssetID {
		t.Fatal("asset dependency lost at runtime wrapper")
	}
	if runtime.selection == nil || len(runtime.selection.Artifacts) != 1 {
		t.Fatalf("runtime selection = %#v", runtime.selection)
	}
	scope := runtime.selection.Artifacts[0]
	if !scope.EnforceMCPToolPolicies || scope.MCPToolPolicies["read"] != "ask" || scope.MCPToolPolicies["write"] != "deny" {
		t.Fatalf("runtime scope = %#v", scope)
	}

}
