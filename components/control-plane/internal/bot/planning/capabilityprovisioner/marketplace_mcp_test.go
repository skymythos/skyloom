package capabilityprovisioner

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

const marketplaceMCPID = "0c117b34-2560-4cb3-a6ef-636a74829775"

type marketplaceMCPFixture struct {
	asset  assetlibrary.ResolvedCapability
	err    error
	owners []string
}

func (f *marketplaceMCPFixture) ResolveCapability(_ context.Context, p identity.Principal, workspace string, ref automation.CapabilityRef) (assetlibrary.ResolvedCapability, error) {
	f.owners = append(f.owners, p.SubjectID+"/"+workspace)
	if f.err != nil {
		return assetlibrary.ResolvedCapability{}, f.err
	}
	asset := f.asset
	asset.Ref = ref
	return asset, nil
}

func marketplaceFixture(t *testing.T) (*Provisioner, *marketplaceMCPFixture, Request) {
	t.Helper()
	p, _ := newProvisioner(t, definitionsWith(stageregistry.Spec{}))
	f := &marketplaceMCPFixture{asset: assetlibrary.ResolvedCapability{
		Digest: strings.Repeat("a", 64), MCP: &assetlibrary.RemoteMCP{Name: "tickets"},
	}}
	p.UseMarketplace(f, "https://gateway.example")
	spec := stageregistry.Spec{Skills: []string{"tdd@1.0.0"}, MCP: []string{marketplaceMCPID + "@1.0.0"}}
	r := flowRequest(t, "task-marketplace", spec, stageregistry.Spec{}, spec)
	r.ArtifactConfiguration = &artifactruntime.Selection{EnvironmentID: "personal", Artifacts: []artifactruntime.Binding{{Kind: "mcp", ID: marketplaceMCPID, Version: "1.0.0", TemplateVersion: "1.0.0"}}}
	return p, f, r
}

func TestMarketplaceMCPPreservesStageProfilesUntilGatewayPreparation(t *testing.T) {
	p, source, request := marketplaceFixture(t)
	result, err := p.Prepare(t.Context(), platformAdmin(), request)
	if err != nil {
		t.Fatal(err)
	}
	if err = sandbox.ValidateCapabilityLock(result.Lock); err == nil {
		t.Fatal("unprepared Gateway lock is executable")
	}
	server := result.Lock.RemoteMCP[0]
	if !server.MCPGateway || server.URL != "" || server.ID != marketplaceMCPID || server.ServerName != "tickets" || server.Version != "1.0.0" || server.EgressProxyURL != "" || len(server.CredentialHeaders) != 0 {
		t.Fatalf("unexpected market lock: %#v", server)
	}
	if got := result.Lock.StageProfiles; len(got) != 3 || !reflect.DeepEqual(got[0].MCP, []string{marketplaceMCPID}) || len(got[1].MCP) != 0 || !reflect.DeepEqual(got[2].MCP, got[0].MCP) || len(got[0].Skills) != 1 {
		t.Fatalf("stage profiles changed: %#v", got)
	}
	if len(source.owners) != 1 || source.owners[0] != "admin/engineering" || len(result.MCPSecrets[marketplaceMCPID]) != 0 {
		t.Fatalf("owner or secret boundary changed: %#v %#v", source.owners, result.MCPSecrets)
	}
	request.ArtifactConfiguration.EnvironmentID = "other"
	next, nextErr := p.Prepare(t.Context(), platformAdmin(), request)
	if nextErr != nil || next.Lock.RemoteMCP[0].URL != "" {
		t.Fatal("planner derived an environment binding before Gateway preparation", nextErr)
	}
}

func TestMarketplaceMCPRequiresSelectedExactAuthorizedRelease(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*Provisioner, *marketplaceMCPFixture, *Request)
		want   error
	}{
		{"selection", func(_ *Provisioner, _ *marketplaceMCPFixture, r *Request) { r.ArtifactConfiguration = nil }, ErrCapabilityGap},
		{"version", func(_ *Provisioner, _ *marketplaceMCPFixture, r *Request) {
			r.ArtifactConfiguration.Artifacts[0].Version = "2.0.0"
		}, ErrCapabilityGap},
		{"source", func(p *Provisioner, _ *marketplaceMCPFixture, _ *Request) { p.marketplace = nil }, ErrInvalidConfig},
		{"gateway", func(p *Provisioner, _ *marketplaceMCPFixture, _ *Request) { p.gatewayURL = "" }, ErrInvalidConfig},
		{"revoked", func(_ *Provisioner, f *marketplaceMCPFixture, _ *Request) { f.err = assetlibrary.ErrForbidden }, assetlibrary.ErrForbidden},
		{"metadata", func(_ *Provisioner, f *marketplaceMCPFixture, _ *Request) { f.asset.MCP = nil }, ErrInvalidMCP},
	} {
		t.Run(test.name, func(t *testing.T) {
			p, f, r := marketplaceFixture(t)
			test.change(p, f, &r)
			if _, err := p.Prepare(t.Context(), platformAdmin(), r); !errors.Is(err, test.want) {
				t.Fatalf("error = %v, want %v", err, test.want)
			}
		})
	}
}

func TestFrozenMarketplaceMCPReauthorizesWithoutResolvingLegacyManifest(t *testing.T) {
	p, source, request := marketplaceFixture(t)
	result, err := p.Prepare(t.Context(), platformAdmin(), request)
	if err != nil {
		t.Fatal(err)
	}
	// 模拟环境服务返回的地址，与规划主体或资产 ID 的哈希无关。
	result.Lock.RemoteMCP[0].URL = "https://gateway.example/mcp/" + strings.Repeat("c", 64)
	result.Lock.RemoteMCP[0].CredentialHeaders = map[string]string{"Authorization": "FUSION_ARTIFACT_MCP_0123456789ABCDEF"}
	refreshed, err := p.PrepareFrozen(t.Context(), platformAdmin(), request.WorkspaceID, request.TaskID, result.Lock)
	if err != nil || !reflect.DeepEqual(refreshed.Lock, result.Lock) {
		t.Fatal(refreshed, err)
	}
	source.err = assetlibrary.ErrForbidden
	if _, err = p.PrepareFrozen(t.Context(), platformAdmin(), request.WorkspaceID, request.TaskID, result.Lock); !errors.Is(err, assetlibrary.ErrForbidden) {
		t.Fatal("revoked release accepted", err)
	}
	source.err = nil
	result.Lock.RemoteMCP[0].URL = "https://other.example/mcp/" + strings.Repeat("a", 64)
	if _, err = p.PrepareFrozen(t.Context(), platformAdmin(), request.WorkspaceID, request.TaskID, result.Lock); !errors.Is(err, ErrCapabilityDigest) {
		t.Fatal("changed origin accepted", err)
	}
	result.Lock.RemoteMCP[0].URL = "https://gateway.example/mcp/" + strings.Repeat("a", 64)
	result.Lock.RemoteMCP[0].ServerName = "other"
	if _, err = p.PrepareFrozen(t.Context(), platformAdmin(), request.WorkspaceID, request.TaskID, result.Lock); !errors.Is(err, ErrCapabilityDigest) {
		t.Fatal("changed server accepted", err)
	}
}

func TestMarketplacePlanningDigestMustMatchExactUUIDVersion(t *testing.T) {
	asset := assetlibrary.ResolvedCapability{Ref: automation.CapabilityRef{AssetID: marketplaceMCPID, Version: "1.0.0"}, Digest: strings.Repeat("a", 64)}
	snapshot := flowplanner.Snapshot{AuthorizedAssets: []flowplanner.PlanningAssetReference{{Kind: flowplanner.PlanningAssetMCP, Name: marketplaceMCPID, Version: "1.0.0", Digest: asset.Digest}}}
	if err := verifyMarketplaceAsset(snapshot, asset); err != nil {
		t.Fatal(err)
	}
	asset.Digest = strings.Repeat("b", 64)
	if err := verifyMarketplaceAsset(snapshot, asset); !errors.Is(err, ErrCapabilityDigest) {
		t.Fatal(err)
	}
	asset.Ref.Version = "2.0.0"
	if err := verifyMarketplaceAsset(snapshot, asset); !errors.Is(err, ErrCapabilityGap) {
		t.Fatal(err)
	}
}

func TestLegacyRemoteMCPGatewayUpgradeCanRefreshExactRelease(t *testing.T) {
	spec := stageregistry.Spec{MCP: []string{"issues@1.0.0"}}
	p, _ := newProvisionerWithMCP(t, definitionsWith(spec), map[string]string{"issues": "spec:\n  type: remote\n  url: https://issues.example/legacy\n  transport: sse\n"})
	p.UseMarketplace(nil, "https://gateway.example")
	request := flowRequest(t, "task-legacy-upgrade", spec)
	result, err := p.Prepare(t.Context(), platformAdmin(), request)
	if err != nil {
		t.Fatal(err)
	}
	server := &result.Lock.RemoteMCP[0]
	server.MCPGateway = true
	server.URL = "https://gateway.example/mcp/" + strings.Repeat("a", 64)
	server.Transport, server.EndpointPath, server.HealthPath = "streamable-http", "/mcp", "/healthz"
	server.EgressProxyURL, server.EgressProxyTaskID, server.EgressProxyTokenEnv = "", "", ""
	server.CredentialHeaders = map[string]string{"Authorization": "FUSION_ARTIFACT_MCP_0123456789ABCDEF"}
	if _, err = p.PrepareFrozen(t.Context(), platformAdmin(), request.WorkspaceID, request.TaskID, result.Lock); err != nil {
		t.Fatal(err)
	}
	server.URL = "https://untrusted.example/mcp/" + strings.Repeat("a", 64)
	if _, err = p.PrepareFrozen(t.Context(), platformAdmin(), request.WorkspaceID, request.TaskID, result.Lock); !errors.Is(err, ErrCapabilityDigest) {
		t.Fatal("untrusted legacy upgrade accepted", err)
	}
}

func TestOnlyMarketplaceMCPNeedsNoLegacyRegistryRelease(t *testing.T) {
	p, _, _ := marketplaceFixture(t)
	request := flowRequest(t, "task-marketplace-only", stageregistry.Spec{MCP: []string{marketplaceMCPID + "@1.0.0"}})
	request.ArtifactConfiguration = &artifactruntime.Selection{EnvironmentID: "default", Artifacts: []artifactruntime.Binding{{Kind: "mcp", ID: marketplaceMCPID, Version: "1.0.0", TemplateVersion: "1.0.0"}}}
	result, err := p.Prepare(t.Context(), platformAdmin(), request)
	if err != nil || len(result.Lock.RemoteMCP) != 1 || len(result.Lock.Skills) != 0 || result.DownloadToken != "" {
		t.Fatal(result, err)
	}
	if _, err = p.PrepareFrozen(t.Context(), platformAdmin(), request.WorkspaceID, request.TaskID, result.Lock); !errors.Is(err, ErrInvalidConfig) {
		t.Fatal("unprepared lock accepted as frozen", err)
	}
	result.Lock.RemoteMCP[0].URL = "https://gateway.example/mcp/" + strings.Repeat("d", 64)
	if _, err = p.PrepareFrozen(t.Context(), platformAdmin(), request.WorkspaceID, request.TaskID, result.Lock); err != nil {
		t.Fatal(err)
	}
}

func TestMarketplaceMCPReferencesRejectConflictingVersions(t *testing.T) {
	for _, values := range [][]string{{"@"}, {marketplaceMCPID + "@1.0.0", marketplaceMCPID + "@2.0.0"}} {
		if _, err := marketplaceReferences([]plannedStage{{MCP: values}}); err == nil {
			t.Fatal("ambiguous references accepted", values)
		}
	}
	p, _, _ := marketplaceFixture(t)
	if _, err := p.marketplaceMCP(t.Context(), platformAdmin(), "engineering", marketplaceMCPID, "latest"); !errors.Is(err, ErrInvalidConfig) {
		t.Fatal(err)
	}
}
