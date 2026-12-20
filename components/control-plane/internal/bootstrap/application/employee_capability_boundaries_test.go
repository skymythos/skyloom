package application

import (
	"encoding/json"
	"errors"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestEmployeeCapabilityCatalogRejectsInvalidSearchAndGet(t *testing.T) {
	t.Parallel()
	catalog := newEmployeeCapabilityCatalog(nil, nil)
	principal := employeeCapabilityTestPrincipal()
	for _, request := range []workspaceagent.EmployeeCapabilitySearchRequest{
		{WorkspaceID: employeeCapabilityTestWorkspace, Query: ""},
		{WorkspaceID: employeeCapabilityTestWorkspace, Query: "docs", Limit: 21},
		{WorkspaceID: employeeCapabilityTestWorkspace, Query: "docs", Kind: "flow"},
	} {
		if _, err := catalog.SearchEmployeeCapabilities(t.Context(), principal, request); !errors.Is(err, workspaceagent.ErrInvalidQueryTool) {
			t.Fatalf("invalid search %#v: %v", request, err)
		}
	}
	for _, request := range []workspaceagent.EmployeeCapabilityGetRequest{
		{WorkspaceID: employeeCapabilityTestWorkspace, Kind: "agent"},
		{WorkspaceID: employeeCapabilityTestWorkspace, Kind: "skill", Name: "docs"},
		{WorkspaceID: employeeCapabilityTestWorkspace, Kind: "flow"},
	} {
		if _, err := catalog.GetEmployeeCapability(t.Context(), principal, request); !errors.Is(err, workspaceagent.ErrInvalidQueryTool) {
			t.Fatalf("invalid get %#v: %v", request, err)
		}
	}
	if _, err := catalog.GetEmployeeCapability(t.Context(), identity.Principal{}, workspaceagent.EmployeeCapabilityGetRequest{WorkspaceID: employeeCapabilityTestWorkspace}); !errors.Is(err, workspaceagent.ErrQueryToolAuthorization) {
		t.Fatalf("unauthenticated get: %v", err)
	}
}

func TestEmployeeCapabilityCatalogDeterministicPriorityAndLimit(t *testing.T) {
	t.Parallel()
	values := []workspaceagent.EmployeeCapabilityCandidate{
		{Kind: "skill", Name: "writing", DisplayName: "Writing", Scope: "public"},
		{Kind: "skill", Name: "writing", DisplayName: "Writing", Scope: "workspace", AssetID: "workspace-skill"},
		{Kind: "mcp", Name: "docs", AssetID: "docs-b"},
		{Kind: "mcp", Name: "docs", AssetID: "docs-a"},
		{Kind: "mcp", Name: "alternate", DisplayName: "A"},
	}
	result := rankEmployeeCapabilityCandidates(values)
	if len(result) != 4 || result[0].Name != "alternate" || result[1].AssetID != "docs-a" || result[2].AssetID != "docs-b" || result[3].AssetID != "workspace-skill" {
		t.Fatalf("stable priority must keep distinct MCP assets and prefer the workspace Skill: %#v", result)
	}
	if limited := limitEmployeeCapabilityCandidates(result, 2); len(limited) != 2 || limited[0].Name != "alternate" {
		t.Fatalf("limit must preserve ordering: %#v", limited)
	}
	if defaults := limitEmployeeCapabilityCandidates(make([]workspaceagent.EmployeeCapabilityCandidate, 11), 0); len(defaults) != 10 {
		t.Fatalf("default result limit: %d", len(defaults))
	}
}

func TestEmployeeCapabilityCatalogAgentSearchRechecksVisibility(t *testing.T) {
	t.Parallel()
	failure := errors.New("agent catalog unavailable")
	for _, scenario := range []struct {
		name      string
		searchErr error
		getErr    error
		want      error
	}{
		{name: "asset removed"},
		{name: "access revoked", getErr: assetlibrary.ErrForbidden},
		{name: "search access revoked", searchErr: assetlibrary.ErrForbidden, want: workspaceagent.ErrQueryToolAuthorization},
		{name: "search failure", searchErr: failure, want: failure},
		{name: "read failure", getErr: failure, want: failure},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			assets := &employeeCapabilityAssetsFake{
				search: map[assetlibrary.Kind]assetlibrary.SearchResult{
					assetlibrary.KindAgent: {Assets: []assetlibrary.AssetSearchMatch{{ID: employeeCapabilityTestAgentID}}},
				},
				searchErr: scenario.searchErr, getErr: scenario.getErr,
			}
			catalog := newEmployeeCapabilityCatalog(nil, assets)
			values, err := catalog.searchPublishedAgents(t.Context(), employeeCapabilityTestPrincipal(), employeeCapabilityTestWorkspace, "review", 10)
			if !errors.Is(err, scenario.want) || len(values) != 0 {
				t.Fatalf("unavailable employee must not expose a candidate: %#v, %v", values, err)
			}
		})
	}
	catalog := newEmployeeCapabilityCatalog(nil, nil)
	if _, err := catalog.searchPublishedAgents(t.Context(), employeeCapabilityTestPrincipal(), employeeCapabilityTestWorkspace, "review", 10); !errors.Is(err, workspaceagent.ErrQueryToolUnavailable) {
		t.Fatalf("missing employee directory: %v", err)
	}
}

func TestEmployeeCapabilityCatalogRejectsNonSelectableAgents(t *testing.T) {
	t.Parallel()
	content, err := json.Marshal(assetlibrary.ManagedRoleSpec{
		AgentKind: assetlibrary.AgentExecutionManagedRole, SchemaVersion: "v1", Name: "reviewer", DisplayName: "Reviewer",
		Description: "Review changes.", Version: "1.0.0", Instructions: "Review the change.",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []string{"wrong kind", "unpublished", "legacy", "no release", "missing release", "malformed role", "invalid digest"} {
		t.Run(scenario, func(t *testing.T) {
			asset := assetlibrary.Asset{Kind: assetlibrary.KindAgent, Status: assetlibrary.StatusActive, LatestVersion: "1.0.0",
				Releases: []assetlibrary.Release{{Version: "1.0.0", Digest: employeeCapabilityTestHex('a'), Content: content}}}
			switch scenario {
			case "wrong kind":
				asset.Kind = assetlibrary.KindSkill
			case "unpublished":
				asset.Status = assetlibrary.StatusUnpublished
			case "legacy":
				asset.RegistryCapabilityID = "workspace_private:ws:skill:review"
			case "no release":
				asset.LatestVersion = ""
			case "missing release":
				asset.Releases = nil
			case "malformed role":
				asset.Releases[0].Content = json.RawMessage(`{}`)
			case "invalid digest":
				asset.Releases[0].Digest = "sha256:invalid"
			}
			catalog := newEmployeeCapabilityCatalog(nil, nil)
			value, ok, err := catalog.publishedAgentCandidate(t.Context(), employeeCapabilityTestPrincipal(), employeeCapabilityTestWorkspace, asset, true)
			if err != nil || ok || value.Name != "" || len(value.CapabilityRefs) != 0 {
				t.Fatalf("non-selectable employee exposed content: %#v, %v", value, err)
			}
		})
	}
}

func TestEmployeeCapabilityCatalogErrorAndDigestBoundaries(t *testing.T) {
	t.Parallel()
	for _, value := range []string{"sha256:short", "sha256:" + employeeCapabilityTestHex('z')} {
		if _, ok := canonicalEmployeeCapabilityDigest(value); ok {
			t.Fatalf("invalid digest accepted: %q", value)
		}
	}
	for _, item := range []struct{ input, want error }{
		{assetlibrary.ErrForbidden, workspaceagent.ErrQueryToolAuthorization},
		{assetlibrary.ErrInvalid, workspaceagent.ErrInvalidQueryTool},
		{assetlibrary.ErrNotFound, workspaceagent.ErrQueryToolUnavailable},
	} {
		if got := mapEmployeeCapabilityQueryError(item.input); !errors.Is(got, item.want) {
			t.Fatalf("query error %v mapped to %v, want %v", item.input, got, item.want)
		}
	}
}
