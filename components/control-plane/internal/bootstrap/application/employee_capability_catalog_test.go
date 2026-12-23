package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

const (
	employeeCapabilityTestWorkspace = "workspace-a"
	employeeCapabilityTestUser      = "user-a"
	employeeCapabilityTestAssetID   = "00000000-0000-4000-8000-000000000010"
	employeeCapabilityTestSkillID   = "00000000-0000-4000-8000-000000000011"
	employeeCapabilityTestMCPID     = "00000000-0000-4000-8000-000000000012"
	employeeCapabilityTestAgentID   = "00000000-0000-4000-8000-000000000013"
)

func employeeCapabilityTestPrincipal() identity.Principal {
	return identity.Principal{SubjectID: employeeCapabilityTestUser, WorkspaceIDs: []string{employeeCapabilityTestWorkspace}}
}

func employeeCapabilityTestHex(fill byte) string { return strings.Repeat(string([]byte{fill}), 64) }

func employeeCapabilityTestDeprecatedAt() *time.Time {
	value := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	return &value
}

type employeeCapabilityRegistryFake struct {
	capabilities []capabilityregistry.Capability
	locks        map[string]capabilityregistry.CapabilityLock
	warnings     []string
}

func employeeCapabilityRegistryKey(kind capabilityregistry.Kind, name, version string) string {
	return string(kind) + "\x00" + name + "\x00" + version
}

func (fake *employeeCapabilityRegistryFake) List(_ context.Context, _ identity.Principal, request capabilityregistry.ListRequest) ([]capabilityregistry.Capability, error) {
	values := make([]capabilityregistry.Capability, 0, len(fake.capabilities))
	for _, value := range fake.capabilities {
		if request.Kind == "" || value.Kind == request.Kind {
			values = append(values, value)
		}
	}
	return values, nil
}

func (fake *employeeCapabilityRegistryFake) Resolve(_ context.Context, _ identity.Principal, request capabilityregistry.ResolveRequest) (capabilityregistry.ResolveResult, error) {
	locks := make([]capabilityregistry.CapabilityLock, 0, len(request.References))
	for _, ref := range request.References {
		lock, ok := fake.locks[employeeCapabilityRegistryKey(ref.Kind, ref.Name, ref.Version)]
		if !ok || lock.SHA256 != "" && ref.Version != lock.Version {
			return capabilityregistry.ResolveResult{}, capabilityregistry.ErrInvalid
		}
		locks = append(locks, lock)
	}
	return capabilityregistry.ResolveResult{Locks: locks, Warnings: append([]string(nil), fake.warnings...)}, nil
}

type employeeCapabilityAssetsFake struct {
	search    map[assetlibrary.Kind]assetlibrary.SearchResult
	assets    map[string]assetlibrary.Asset
	resolved  map[string]assetlibrary.ResolvedCapability
	searchErr error
	getErr    error
}

func (fake *employeeCapabilityAssetsFake) Search(_ context.Context, _ identity.Principal, request assetlibrary.SearchRequest) (assetlibrary.SearchResult, error) {
	if fake.searchErr != nil {
		return assetlibrary.SearchResult{}, fake.searchErr
	}
	return fake.search[request.Kind], nil
}

func (fake *employeeCapabilityAssetsFake) Get(_ context.Context, _ identity.Principal, assetID string) (assetlibrary.Asset, error) {
	if fake.getErr != nil {
		return assetlibrary.Asset{}, fake.getErr
	}
	value, ok := fake.assets[assetID]
	if !ok {
		return assetlibrary.Asset{}, assetlibrary.ErrNotFound
	}
	return value, nil
}

func (fake *employeeCapabilityAssetsFake) ResolveCapability(_ context.Context, _ identity.Principal, _ string, ref automation.CapabilityRef) (assetlibrary.ResolvedCapability, error) {
	value, ok := fake.resolved[ref.AssetID+"\x00"+ref.Version]
	if !ok {
		return assetlibrary.ResolvedCapability{}, assetlibrary.ErrNotFound
	}
	return value, nil
}

func TestEmployeeCapabilityCatalogSearchUsesVisibleSelectableEntries(t *testing.T) {
	t.Parallel()
	registry := &employeeCapabilityRegistryFake{
		capabilities: []capabilityregistry.Capability{
			{Kind: capabilityregistry.KindSkill, Name: "review", DisplayName: "代码审查", Scope: capabilityregistry.ScopeWorkspace,
				Tags: map[string]string{"latest": "1.1.0"},
				Releases: []capabilityregistry.Release{
					{Version: "1.0.0", SHA256: employeeCapabilityTestHex('a'), DeprecatedAt: employeeCapabilityTestDeprecatedAt()},
					{Version: "1.1.0", SHA256: employeeCapabilityTestHex('b')},
				}},
			{Kind: capabilityregistry.KindSkill, Name: "old", DisplayName: "旧技能",
				Releases: []capabilityregistry.Release{{Version: "1.0.0", SHA256: employeeCapabilityTestHex('c'), DeprecatedAt: employeeCapabilityTestDeprecatedAt()}}},
			{Kind: capabilityregistry.KindMCP, Name: "issues", DisplayName: "Issue Search", Scope: capabilityregistry.ScopeWorkspace, WorkspaceID: employeeCapabilityTestWorkspace,
				Tags:     map[string]string{"latest": "2.0.0"},
				Releases: []capabilityregistry.Release{{Version: "2.0.0", SHA256: employeeCapabilityTestHex('d'), ManifestSHA: "manifest", Manifest: capabilityregistry.Manifest{Raw: "spec:\n  type: remote\n"}}}},
		},
		locks: map[string]capabilityregistry.CapabilityLock{
			employeeCapabilityRegistryKey(capabilityregistry.KindSkill, "review", "1.1.0"): {Kind: capabilityregistry.KindSkill, Name: "review", Version: "1.1.0", SHA256: employeeCapabilityTestHex('b')},
			employeeCapabilityRegistryKey(capabilityregistry.KindMCP, "issues", "2.0.0"):   {Kind: capabilityregistry.KindMCP, Name: "issues", Version: "2.0.0", Scope: capabilityregistry.ScopeWorkspace, WorkspaceID: employeeCapabilityTestWorkspace, SHA256: employeeCapabilityTestHex('d'), ManifestSHA256: "manifest"},
			employeeCapabilityRegistryKey(capabilityregistry.KindSkill, "old", "1.0.0"):    {Kind: capabilityregistry.KindSkill, Name: "old", Version: "1.0.0", SHA256: employeeCapabilityTestHex('c')},
		},
	}
	agentRole := assetlibrary.ManagedRoleSpec{
		AgentKind: assetlibrary.AgentExecutionManagedRole, SchemaVersion: "v1", Name: "reviewer", DisplayName: "Reviewer",
		Description: "Reviews changes.", Version: "1.0.0", Instructions: "Review the change.",
		CapabilityRefs: []assetlibrary.ManagedCapabilityReference{
			{Kind: "skill", Name: "review", Version: "1.0.0", Digest: "sha256:" + employeeCapabilityTestHex('e'), AssetID: employeeCapabilityTestSkillID},
			{Kind: "skill", Name: "old", Version: "1.0.0", Digest: "sha256:" + employeeCapabilityTestHex('c')},
		},
	}
	agentContent, err := json.Marshal(agentRole)
	if err != nil {
		t.Fatal(err)
	}
	assetReader := &employeeCapabilityAssetsFake{
		search: map[assetlibrary.Kind]assetlibrary.SearchResult{
			assetlibrary.KindSkill: {Assets: []assetlibrary.AssetSearchMatch{{ID: employeeCapabilityTestSkillID}}},
			assetlibrary.KindMCP:   {Assets: []assetlibrary.AssetSearchMatch{{ID: employeeCapabilityTestMCPID}}},
			assetlibrary.KindAgent: {Assets: []assetlibrary.AssetSearchMatch{{ID: employeeCapabilityTestAgentID}}},
		},
		assets: map[string]assetlibrary.Asset{
			employeeCapabilityTestSkillID: {ID: employeeCapabilityTestSkillID, Kind: assetlibrary.KindSkill, Name: "review", DisplayName: "代码审查", Scope: assetlibrary.ScopeWorkspace, Status: assetlibrary.StatusActive, LatestVersion: "1.0.0",
				Releases: []assetlibrary.Release{{Version: "1.0.0", Digest: employeeCapabilityTestHex('e'), Content: json.RawMessage(`{"digest":"` + employeeCapabilityTestHex('e') + `","name":"review","description":"Reviews code."}`)}}},
			employeeCapabilityTestMCPID: {ID: employeeCapabilityTestMCPID, Kind: assetlibrary.KindMCP, Name: "issues", DisplayName: "Draft issues", Scope: assetlibrary.ScopeWorkspace, Status: assetlibrary.StatusUnpublished, LatestVersion: "1.0.0",
				Releases: []assetlibrary.Release{{Version: "1.0.0", Digest: employeeCapabilityTestHex('f')}}},
			employeeCapabilityTestAgentID: {ID: employeeCapabilityTestAgentID, Kind: assetlibrary.KindAgent, Name: "reviewer", DisplayName: "Reviewer", Scope: assetlibrary.ScopeWorkspace, Status: assetlibrary.StatusActive, LatestVersion: "1.0.0",
				Releases: []assetlibrary.Release{{Version: "1.0.0", Digest: employeeCapabilityTestHex('1'), Content: agentContent}}},
		},
		resolved: map[string]assetlibrary.ResolvedCapability{
			employeeCapabilityTestSkillID + "\x00" + "1.0.0": {Ref: automation.CapabilityRef{Kind: "skill", AssetID: employeeCapabilityTestSkillID, Version: "1.0.0"}, Name: "review", Digest: employeeCapabilityTestHex('e')},
		},
	}
	catalog := newEmployeeCapabilityCatalog(registry, assetReader)
	principal := employeeCapabilityTestPrincipal()
	values, err := catalog.SearchEmployeeCapabilities(t.Context(), principal, workspaceagent.EmployeeCapabilitySearchRequest{WorkspaceID: employeeCapabilityTestWorkspace, Query: "e", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(values) != 3 {
		t.Fatalf("candidates = %#v", values)
	}
	byKind := map[string]workspaceagent.EmployeeCapabilityCandidate{}
	for _, value := range values {
		byKind[value.Kind] = value
	}
	if skill := byKind["skill"]; skill.Name != "review" || skill.AssetID != employeeCapabilityTestSkillID || skill.Digest != "sha256:"+employeeCapabilityTestHex('e') || skill.Description != "Reviews code." {
		t.Fatalf("skill candidate = %#v", skill)
	}
	if mcp := byKind["mcp"]; mcp.Name != "issues" || mcp.AssetID != "" || mcp.Digest != "sha256:"+employeeCapabilityTestHex('d') {
		t.Fatalf("mcp candidate = %#v", mcp)
	}
	if agent := byKind["agent"]; agent.AssetID != employeeCapabilityTestAgentID || len(agent.CapabilityRefs) != 0 || agent.Version != "1.0.0" {
		t.Fatalf("agent candidate = %#v", agent)
	}
	for _, value := range values {
		if value.Name == "old" || value.AssetID == employeeCapabilityTestMCPID || value.AssetID == employeeCapabilityTestAssetID {
			t.Fatalf("non-selectable candidate leaked: %#v", value)
		}
	}
}

func TestEmployeeCapabilityCatalogGetFiltersAgentRefsAndRejectsMismatch(t *testing.T) {
	t.Parallel()
	registry := &employeeCapabilityRegistryFake{
		capabilities: []capabilityregistry.Capability{
			{Kind: capabilityregistry.KindSkill, Name: "old", DisplayName: "旧技能",
				Releases: []capabilityregistry.Release{{Version: "1.0.0", SHA256: employeeCapabilityTestHex('c'), DeprecatedAt: employeeCapabilityTestDeprecatedAt()}}},
		},
		locks: map[string]capabilityregistry.CapabilityLock{
			employeeCapabilityRegistryKey(capabilityregistry.KindSkill, "old", "1.0.0"): {Kind: capabilityregistry.KindSkill, Name: "old", Version: "1.0.0", SHA256: employeeCapabilityTestHex('c')},
		},
	}
	role := assetlibrary.ManagedRoleSpec{
		AgentKind: assetlibrary.AgentExecutionManagedRole, SchemaVersion: "v1", Name: "reviewer", DisplayName: "Reviewer",
		Description: "Reviews changes.", Version: "1.0.0", Instructions: "Review the change.",
		CapabilityRefs: []assetlibrary.ManagedCapabilityReference{
			{Kind: "skill", Name: "review", Version: "1.0.0", Digest: "sha256:" + employeeCapabilityTestHex('e'), AssetID: employeeCapabilityTestSkillID},
			{Kind: "skill", Name: "old", Version: "1.0.0", Digest: "sha256:" + employeeCapabilityTestHex('c')},
		},
	}
	content, err := json.Marshal(role)
	if err != nil {
		t.Fatal(err)
	}
	assetReader := &employeeCapabilityAssetsFake{
		assets: map[string]assetlibrary.Asset{
			employeeCapabilityTestSkillID: {ID: employeeCapabilityTestSkillID, Kind: assetlibrary.KindSkill, Name: "review", DisplayName: "代码审查", Status: assetlibrary.StatusActive, LatestVersion: "1.0.0",
				Releases: []assetlibrary.Release{{Version: "1.0.0", Digest: employeeCapabilityTestHex('e'), Content: json.RawMessage(`{"digest":"` + employeeCapabilityTestHex('e') + `","name":"review","description":"Reviews code."}`)}}},
			employeeCapabilityTestAgentID: {ID: employeeCapabilityTestAgentID, Kind: assetlibrary.KindAgent, Name: "reviewer", DisplayName: "Reviewer", Status: assetlibrary.StatusActive, LatestVersion: "1.0.0",
				Releases: []assetlibrary.Release{{Version: "1.0.0", Digest: employeeCapabilityTestHex('1'), Content: content}}},
		},
		resolved: map[string]assetlibrary.ResolvedCapability{
			employeeCapabilityTestSkillID + "\x00" + "1.0.0": {Ref: automation.CapabilityRef{Kind: "skill", AssetID: employeeCapabilityTestSkillID, Version: "1.0.0"}, Name: "review", Digest: employeeCapabilityTestHex('e')},
		},
	}
	catalog := newEmployeeCapabilityCatalog(registry, assetReader)
	principal := employeeCapabilityTestPrincipal()
	agent, err := catalog.GetEmployeeCapability(t.Context(), principal, workspaceagent.EmployeeCapabilityGetRequest{WorkspaceID: employeeCapabilityTestWorkspace, Kind: "agent", AssetID: employeeCapabilityTestAgentID})
	if err != nil {
		t.Fatal(err)
	}
	if agent.AssetID != employeeCapabilityTestAgentID || len(agent.CapabilityRefs) != 1 || agent.CapabilityRefs[0].Name != "review" || agent.CapabilityRefs[0].AssetID != employeeCapabilityTestSkillID || agent.CapabilityRefs[0].Digest != "sha256:"+employeeCapabilityTestHex('e') {
		t.Fatalf("agent = %#v", agent)
	}
	if _, err = catalog.GetEmployeeCapability(t.Context(), principal, workspaceagent.EmployeeCapabilityGetRequest{WorkspaceID: employeeCapabilityTestWorkspace, Kind: "skill", Name: "review", Version: "1.0.0", Digest: "sha256:" + employeeCapabilityTestHex('f'), AssetID: employeeCapabilityTestSkillID}); !errors.Is(err, workspaceagent.ErrQueryToolUnavailable) {
		t.Fatalf("digest mismatch error = %v", err)
	}
	if _, err = catalog.GetEmployeeCapability(t.Context(), identity.Principal{SubjectID: employeeCapabilityTestUser, WorkspaceIDs: []string{"workspace-b"}}, workspaceagent.EmployeeCapabilityGetRequest{WorkspaceID: employeeCapabilityTestWorkspace, Kind: "agent", AssetID: employeeCapabilityTestAgentID}); !errors.Is(err, workspaceagent.ErrQueryToolAuthorization) {
		t.Fatalf("foreign workspace error = %v", err)
	}
}

func TestEmployeeCapabilitySelectionRejectsDeprecatedLegacyReferences(t *testing.T) {
	t.Parallel()
	digest := "sha256:" + employeeCapabilityTestHex('b')
	registry := &employeeCapabilityRegistryFake{
		capabilities: []capabilityregistry.Capability{{
			Kind: capabilityregistry.KindSkill, Name: "review",
			Releases: []capabilityregistry.Release{{Version: "1.1.0", SHA256: employeeCapabilityTestHex('b')}},
		}},
		locks: map[string]capabilityregistry.CapabilityLock{
			employeeCapabilityRegistryKey(capabilityregistry.KindSkill, "review", "1.1.0"): {Kind: capabilityregistry.KindSkill, Name: "review", Version: "1.1.0", SHA256: employeeCapabilityTestHex('b')},
		},
	}
	selection := employeeCapabilitySelection{capabilities: managedRoleCapabilities{registry: registry}}
	ref := assetlibrary.ManagedCapabilityReference{Kind: "skill", Name: "review", Version: "1.1.0", Digest: digest}
	if err := selection.ValidateEmployeeCapabilities(t.Context(), employeeCapabilityTestPrincipal(), employeeCapabilityTestWorkspace, []assetlibrary.ManagedCapabilityReference{ref}); err != nil {
		t.Fatalf("valid legacy reference rejected: %v", err)
	}
	registry.warnings = []string{"capability review@1.1.0 is deprecated"}
	if err := selection.ValidateEmployeeCapabilities(t.Context(), employeeCapabilityTestPrincipal(), employeeCapabilityTestWorkspace, []assetlibrary.ManagedCapabilityReference{ref}); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("deprecated reference error = %v, want ErrInvalid", err)
	}
	registry.warnings = nil
	ref.Digest = "sha256:" + employeeCapabilityTestHex('f')
	if err := selection.ValidateEmployeeCapabilities(t.Context(), employeeCapabilityTestPrincipal(), employeeCapabilityTestWorkspace, []assetlibrary.ManagedCapabilityReference{ref}); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("forged digest error = %v, want ErrInvalid", err)
	}
}

func TestEmployeeCapabilitySelectionAcceptsExactPublishedAssetReference(t *testing.T) {
	t.Parallel()
	reader := &employeeCapabilityAssetsFake{resolved: map[string]assetlibrary.ResolvedCapability{
		employeeCapabilityTestSkillID + "\x00" + "1.0.0": {Ref: automation.CapabilityRef{Kind: "skill", AssetID: employeeCapabilityTestSkillID, Version: "1.0.0"}, Name: "review", Digest: employeeCapabilityTestHex('e')},
	}}
	selection := employeeCapabilitySelection{capabilities: managedRoleCapabilities{assets: reader}}
	ref := assetlibrary.ManagedCapabilityReference{Kind: "skill", Name: "review", Version: "1.0.0", Digest: "sha256:" + employeeCapabilityTestHex('e'), AssetID: employeeCapabilityTestSkillID}
	if err := selection.ValidateEmployeeCapabilities(t.Context(), employeeCapabilityTestPrincipal(), employeeCapabilityTestWorkspace, []assetlibrary.ManagedCapabilityReference{ref}); err != nil {
		t.Fatal(err)
	}
	key := employeeCapabilityTestSkillID + "\x00" + "1.0.0"
	resolved := reader.resolved[key]
	resolved.Deprecated = true
	reader.resolved[key] = resolved
	if err := selection.ValidateEmployeeCapabilities(t.Context(), employeeCapabilityTestPrincipal(), employeeCapabilityTestWorkspace, []assetlibrary.ManagedCapabilityReference{ref}); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("deprecated asset error = %v, want ErrInvalid", err)
	}
	resolved.Deprecated = false
	reader.resolved[key] = resolved
	ref.Digest = "sha256:" + employeeCapabilityTestHex('f')
	if err := selection.ValidateEmployeeCapabilities(t.Context(), employeeCapabilityTestPrincipal(), employeeCapabilityTestWorkspace, []assetlibrary.ManagedCapabilityReference{ref}); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("mismatched asset digest error = %v, want ErrInvalid", err)
	}
}

func TestEmployeeCapabilityCatalogPropagatesDependencyFailures(t *testing.T) {
	t.Parallel()
	catalog := newEmployeeCapabilityCatalog(nil, &employeeCapabilityAssetsFake{searchErr: errors.New("catalog database unavailable")})
	if _, err := catalog.SearchEmployeeCapabilities(t.Context(), employeeCapabilityTestPrincipal(), workspaceagent.EmployeeCapabilitySearchRequest{WorkspaceID: employeeCapabilityTestWorkspace, Query: "review", Kind: "skill"}); err == nil {
		t.Fatal("search dependency failure was reported as no match")
	}
	reader := &employeeCapabilityAssetsFake{
		getErr: errors.New("catalog database unavailable"),
		resolved: map[string]assetlibrary.ResolvedCapability{
			employeeCapabilityTestSkillID + "\x00" + "1.0.0": {Ref: automation.CapabilityRef{Kind: "skill", AssetID: employeeCapabilityTestSkillID, Version: "1.0.0"}, Name: "review", Digest: employeeCapabilityTestHex('e')},
		},
	}
	catalog = newEmployeeCapabilityCatalog(nil, reader)
	if _, err := catalog.GetEmployeeCapability(t.Context(), employeeCapabilityTestPrincipal(), workspaceagent.EmployeeCapabilityGetRequest{WorkspaceID: employeeCapabilityTestWorkspace, Kind: "skill", Name: "review", Version: "1.0.0", Digest: "sha256:" + employeeCapabilityTestHex('e'), AssetID: employeeCapabilityTestSkillID}); err == nil {
		t.Fatal("get dependency failure was reported as not found")
	}
}
