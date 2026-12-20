package assetlibrary_test

import (
	"context"
	"errors"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
)

// 场景：角色 R 归属 workspace-a；消费方 workspace-b 的管理员与 MaintainerUserIDs
// 成员都不能借投影获得“归属”，而作者移出 Workspace 后读取权同步消失。
func TestResolveAgentAuthorityProjectsOwnershipWithoutBodiesOrMaintainers(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	_ = service.SetAgentCapabilityValidator(managedCapabilityValidatorFunc(func(context.Context, identity.Principal, string, []assetlibrary.ManagedCapabilityReference) error {
		return nil
	}))
	author := principal("author", "workspace-a", identity.WorkspaceMember)
	created, err := service.Create(t.Context(), author, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindAgent, Name: "managed-owner", DisplayName: "Managed Owner", Content: managedRoleContent()})
	if err != nil {
		t.Fatal(err)
	}
	promoted, err := service.Publish(t.Context(), author, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "initial", ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}
	owned, err := service.ResolveAgentAuthority(t.Context(), created.ID)
	if err != nil || owned.OwningWorkspaceID != "workspace-a" || owned.Scope != assetlibrary.ScopeWorkspace || owned.Revision != promoted.Revision || !owned.ManagedRole() {
		t.Fatalf("owned authority = %#v, err=%v", owned, err)
	}
	if !owned.ReadableBy(principal("member", "workspace-a", identity.WorkspaceMember)) {
		t.Fatal("workspace member must read a workspace-scope role")
	}
	if owned.ReadableBy(principal("consumer-admin", "workspace-b", identity.WorkspaceAdmin)) {
		t.Fatal("non-member workspace admin must not read a workspace-scope role")
	}
	if owned.ReadableBy(identity.Principal{}) {
		t.Fatal("anonymous principal must not read")
	}
	// 作者离开 Workspace：创建者身份不再等于可读。
	if owned.ReadableBy(identity.Principal{SubjectID: "author", WorkspaceIDs: []string{"workspace-z"}}) {
		t.Fatal("author removed from the owning workspace must lose read access")
	}
	for _, release := range owned.ReaderForTest().Releases {
		if release.Content != nil {
			t.Fatal("projection must not retain release bodies")
		}
	}
	if owned.ReaderForTest().Draft != nil {
		t.Fatal("projection must not retain the draft")
	}
}

func TestResolveAgentAuthorityRejectsExternalAgentsAndKeepsDeletedVisible(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	author := principal("author", "workspace-a", identity.WorkspaceAdmin)
	external, err := service.Create(t.Context(), author, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindAgent, Name: "external-agent", DisplayName: "External", Content: validAgentCard(t)})
	if err != nil {
		t.Fatal(err)
	}
	authority, err := service.ResolveAgentAuthority(t.Context(), external.ID)
	if err != nil || authority.ManagedRole() || authority.ExecutionKind != assetlibrary.AgentExecutionA2A {
		t.Fatalf("external agent authority = %#v, err=%v", authority, err)
	}
	mcp, err := service.Create(t.Context(), author, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindMCP, Name: "some-mcp", DisplayName: "MCP", Content: []byte(`{"mcpServers":{"github":{"url":"https://mcp.example.test/api"}}}`)})
	if err != nil {
		t.Fatal(err)
	}
	if got, resolveErr := service.ResolveAgentAuthority(t.Context(), mcp.ID); resolveErr != nil || got.ManagedRole() || got.Kind != assetlibrary.KindMCP {
		t.Fatalf("non-agent authority = %#v, err=%v", got, resolveErr)
	}
	if err = service.DeleteDraft(t.Context(), author, assetlibrary.LifecycleRequest{AssetID: external.ID, Scope: assetlibrary.ScopeWorkspace, ExpectedRevision: external.Revision}); err != nil {
		t.Fatal(err)
	}
	deleted, err := service.ResolveAgentAuthority(t.Context(), external.ID)
	if err != nil || deleted.Status != assetlibrary.StatusDeleted || deleted.ReadableBy(author) {
		t.Fatalf("deleted authority = %#v, err=%v", deleted, err)
	}
	if _, err = service.ResolveAgentAuthority(t.Context(), "00000000-0000-4000-8000-0000000000ff"); !errors.Is(err, assetlibrary.ErrNotFound) {
		t.Fatalf("missing asset error = %v", err)
	}
}
