package capabilityhttp

import (
	"fmt"
	"net/http"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
)

func TestMarketplaceHTTPRejectsNewSelfSkillsAndMCPs(t *testing.T) {
	marketplace, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	handler := New(Config{Marketplace: marketplace})
	owner := marketplaceCreatePrincipal(iam.PlatformRoleMember, iam.WorkspaceMember)
	cases := []struct {
		kind    string
		content string
	}{
		{"skill", `{}`},
		{"mcp", `{"mcpServers":{"scope-probe":{"url":"https://mcp.example.test"}}}`},
	}
	for _, test := range cases {
		t.Run(test.kind, func(t *testing.T) {
			body := fmt.Sprintf(`{"kind":%q,"name":"scope-probe","displayName":"Scope probe","scope":"self","workspaceId":"workspace-a","content":%s}`, test.kind, test.content)
			result := serveCapability(handler, http.MethodPost, "/api/v1/marketplace/asset-create", body, owner, "reject-new-self")
			assertCapabilityEnvelope(t, result, http.StatusBadRequest, "http.invalid_request")
			assets, err := marketplace.List(t.Context(), owner, assetlibrary.ListRequest{Scope: assetlibrary.ScopeWorkspace, WorkspaceID: "workspace-a", Kind: assetlibrary.Kind(test.kind)})
			if err != nil || len(assets) != 0 {
				t.Fatalf("invalid create wrote an asset: %d assets, %v", len(assets), err)
			}
		})
	}
}

func TestMarketplaceRejectsRetiredScopeAndCreateRoute(t *testing.T) {
	marketplace, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	handler := New(Config{Marketplace: marketplace})
	owner := marketplaceCreatePrincipal(iam.PlatformRoleMember, iam.WorkspaceMember)
	asset, err := marketplace.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "workspace-a",
		Kind: assetlibrary.KindMCP, Scope: assetlibrary.ScopeWorkspace, Name: "retired-scope-mcp", DisplayName: "Scope probe",
		Content: []byte(`{"mcpServers":{"retired-scope-mcp":{"url":"https://mcp.example.test"}}}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, request := range []struct {
		path string
		body string
	}{
		{"asset-publish", fmt.Sprintf(`{"assetId":%q,"scope":"self","targetScope":"public","version":"1.0.0","notes":"Scope probe","expectedRevision":1}`, asset.ID)},
		{"asset-publish", fmt.Sprintf(`{"assetId":%q,"scope":"workspace","targetScope":"self","version":"1.0.0","notes":"Scope probe","expectedRevision":1}`, asset.ID)},
		{"asset-promote", fmt.Sprintf(`{"assetId":%q,"fromScope":"self","targetScope":"workspace","version":"1.0.0","notes":"Scope probe","expectedRevision":1}`, asset.ID)},
		{"asset-delete-draft", fmt.Sprintf(`{"assetId":%q,"scope":"self","expectedRevision":1}`, asset.ID)},
	} {
		result := serveCapability(handler, http.MethodPost, "/api/v1/marketplace/"+request.path, request.body, owner, "reject-retired-scope")
		assertCapabilityEnvelope(t, result, http.StatusBadRequest, "http.invalid_request")
	}
	oldCreate := serveCapability(handler, http.MethodPost, "/api/v1/marketplace/asset-create-self", `{}`, owner, "retired-route")
	assertCapabilityEnvelope(t, oldCreate, http.StatusNotFound, "request.not_found")
	oldList := serveCapability(handler, http.MethodGet, "/api/v1/marketplace/asset-list?scope=self", "", owner, "")
	assertCapabilityEnvelope(t, oldList, http.StatusBadRequest, "http.invalid_request")
	value, err := marketplace.Get(t.Context(), owner, asset.ID)
	if err != nil || value.Scope != assetlibrary.ScopeWorkspace || value.Revision != asset.Revision || len(value.Releases) != 0 {
		t.Fatalf("workspace asset changed: scope=%s revision=%d releases=%d, %v", value.Scope, value.Revision, len(value.Releases), err)
	}
}

func TestMarketplaceHTTPSavesVisibilityAndDeletesWithoutPublish(t *testing.T) {
	marketplace, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	handler := New(Config{Marketplace: marketplace})
	owner := marketplaceCreatePrincipal(iam.PlatformRoleMember, iam.WorkspaceAdmin)
	body := `{"kind":"mcp","name":"saved-tools","displayName":"Tools","scope":"workspace","workspaceId":"workspace-a","content":{"mcpServers":{"tools":{"url":"https://mcp.example.test"}}}}`
	created := assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, "/api/v1/marketplace/asset-create", body, owner, "create-saved"), http.StatusCreated, "ok")
	asset := created.Data.(map[string]any)
	assetID := asset["id"].(string)
	if asset["latestVersion"] == nil || asset["latestVersion"] == "" {
		t.Fatalf("save returned no executable snapshot: %#v", asset)
	}
	body = fmt.Sprintf(`{"assetId":%q,"scope":"workspace","targetScope":"self","expectedRevision":1,"content":{"mcpServers":{"tools":{"url":"https://updated.example.test"}}}}`, assetID)
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, "/api/v1/marketplace/asset-save-draft", body, owner, "reject-save-self"), http.StatusBadRequest, "http.invalid_request")
	body = fmt.Sprintf(`{"assetId":%q,"scope":"workspace","targetScope":"public","expectedRevision":1,"content":{"mcpServers":{"tools":{"url":"https://updated.example.test"}}}}`, assetID)
	saved := assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, "/api/v1/marketplace/asset-save-draft", body, owner, "save-public"), http.StatusOK, "ok")
	if saved.Data.(map[string]any)["scope"] != "public" {
		t.Fatalf("save did not change visibility: %#v", saved.Data)
	}
	reader := iam.Principal{SubjectID: "reader", WorkspaceIDs: []string{"workspace-b"}}
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, "/api/v1/marketplace/asset-get?assetId="+assetID, "", reader, ""), http.StatusOK, "ok")
	body = fmt.Sprintf(`{"assetId":%q,"scope":"public","expectedRevision":2}`, assetID)
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, "/api/v1/marketplace/asset-delete-draft", body, owner, "delete-saved"), http.StatusOK, "ok")
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, "/api/v1/marketplace/asset-get?assetId="+assetID, "", owner, ""), http.StatusNotFound, "marketplace.asset.not_found")
}
