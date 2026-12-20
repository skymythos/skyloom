package assetlibrary_test

import (
	"bytes"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func TestBuiltinUpgradeKeepsReleasedDescriptionAndDigest(t *testing.T) {
	remote := &api.Source{Type: "remote_mcp", URL: "https://mcp.example.test/mcp", Transport: "streamable-http", Auth: api.Authentication{Type: "none"}}
	definition := builtinFixture()[0]
	definition.Releases = []assetlibrary.BuiltinMCPRelease{{Version: "1.0.0", Description: "Original contract", AllowedTools: []string{"old_tool"}, Source: remote}}
	before, err := assetlibrary.BuiltinMCPAsset(definition)
	if err != nil {
		t.Fatal(err)
	}
	definition.DisplayName = "updated-package-name"
	definition.Releases = append(definition.Releases, assetlibrary.BuiltinMCPRelease{Version: "2.0.0", Description: "New contract", AllowedTools: []string{"new_tool"}, Source: remote})
	after, err := assetlibrary.BuiltinMCPAsset(definition)
	if err != nil || before.Releases[0].Digest != after.Releases[0].Digest || !bytes.Equal(before.Releases[0].Content, after.Releases[0].Content) {
		t.Fatal("upgrade rewrote immutable version", err)
	}
}

func TestBuiltinRegistrationPreservesExistingSameNameUserAsset(t *testing.T) {
	repository := assetlibrarytest.NewMemoryRepository()
	service, _ := assetlibrary.New(repository)
	owner := principal("owner", "workspace-a", iam.WorkspaceAdmin)
	content := []byte(`{"mcpServers":{"business-tools":{"url":"https://mcp.example.test/mcp"}}}`)
	created, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "workspace-a", Kind: assetlibrary.KindMCP, Name: "business-tools", DisplayName: "Existing user package", Content: content})
	if err != nil {
		t.Fatal(err)
	}
	if err = service.SetBuiltinMCPs(builtinFixture()); err != nil {
		t.Fatal(err)
	}
	enableBuiltinPolicy(t, service, builtinFixture()[0].ID)
	updated, err := service.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, ExpectedRevision: created.Revision, Content: content})
	if err != nil || updated.Builtin {
		t.Fatal("official registration took over user data", err)
	}
	// 旧数据即使已公开，也必须和不同 ID 的官方资产同时可见。
	legacy, err := repository.Get(t.Context(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	legacy.Scope = assetlibrary.ScopePublic
	legacy.Releases = []assetlibrary.Release{{Version: "1.0.0", Scope: assetlibrary.ScopePublic, Content: content}}
	legacy.Revision++
	if _, err = repository.Save(t.Context(), legacy, updated.Revision, "published"); err != nil {
		t.Fatal(err)
	}
	listed, err := service.List(t.Context(), owner, assetlibrary.ListRequest{Scope: assetlibrary.ScopePublic, Kind: assetlibrary.KindMCP})
	if err != nil || len(listed) != 2 {
		t.Fatal("official catalog hid existing user asset", listed, err)
	}
}
