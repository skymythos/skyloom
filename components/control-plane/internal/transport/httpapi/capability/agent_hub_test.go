package capabilityhttp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
)

func TestAgentHubHTTPOnlyExposesManagedRolesWithoutDeletingHistory(t *testing.T) {
	role := json.RawMessage(`{"agentKind":"fusion_managed_role","schemaVersion":"v1","name":"reviewer","description":"Review","version":"1.0.0","instructions":"Review changes"}`)
	card := json.RawMessage(`{"name":"External","description":"External review","version":"1.0.0","supportedInterfaces":[{"url":"https://agent.example.com/a2a","protocolBinding":"JSONRPC","protocolVersion":"1.0"}],"capabilities":{},"defaultInputModes":["text/plain"],"defaultOutputModes":["text/plain"],"skills":[{"id":"review","name":"Review","description":"Review changes","tags":["review"]}]}`)
	principal := iam.Principal{SubjectID: "owner", Roles: []iam.Role{iam.RoleSystemAdmin}, WorkspaceIDs: []string{"workspace-a"}, Memberships: []iam.Membership{{WorkspaceID: "workspace-a", Role: iam.WorkspaceAdmin}}}
	for _, scope := range []assetlibrary.Scope{assetlibrary.ScopeWorkspace, assetlibrary.ScopePublic} {
		t.Run(string(scope), func(t *testing.T) {
			marketplace, err := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
			if err != nil {
				t.Fatal(err)
			}
			if err := marketplace.SetAgentCapabilityValidator(agentHubCapabilityValidator{}); err != nil {
				t.Fatal(err)
			}

			workspace := "workspace-a"
			// 原始服务作为升级前历史数据入口；公开 HTTP 始终执行 Hub 政策。
			legacy, err := marketplace.Create(t.Context(), principal, assetlibrary.CreateRequest{Kind: assetlibrary.KindAgent, Name: "external", DisplayName: "External", Scope: scope, WorkspaceID: workspace, Content: card})
			if err != nil {
				t.Fatal(err)
			}
			managed, err := marketplace.Create(t.Context(), principal, assetlibrary.CreateRequest{Kind: assetlibrary.KindAgent, Name: "reviewer", DisplayName: "Reviewer", Scope: scope, WorkspaceID: workspace, Content: role})
			if err != nil {
				t.Fatal(err)
			}
			handler := New(Config{Marketplace: marketplace})
			query := fmt.Sprintf("scope=%s&workspaceId=%s&kind=agent&page=1&size=1", scope, workspace)
			result := assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, "/api/v1/marketplace/asset-list?"+query, "", principal, ""), http.StatusOK, "ok")
			if result.Total == nil || *result.Total != 1 || len(result.Data.([]any)) != 1 || result.Data.([]any)[0].(map[string]any)["id"] != managed.ID {
				t.Fatalf("filtered page=%#v", result)
			}
			assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, "/api/v1/marketplace/asset-get?assetId="+legacy.ID, "", principal, ""), http.StatusNotFound, "marketplace.asset.not_found")
			create := fmt.Sprintf(`{"kind":"agent","name":"blocked","displayName":"Blocked","scope":%q,"workspaceId":%q,"content":%s}`, scope, workspace, card)
			assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, "/api/v1/marketplace/asset-create", create, principal, "blocked-create"), http.StatusBadRequest, "marketplace.agent.managed_role_required")
			save := fmt.Sprintf(`{"assetId":%q,"scope":%q,"expectedRevision":1,"content":%s}`, managed.ID, scope, card)
			assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, "/api/v1/marketplace/asset-save-draft", save, principal, "blocked-save"), http.StatusBadRequest, "marketplace.agent.managed_role_required")
			publish := fmt.Sprintf(`{"assetId":%q,"scope":%q,"version":"1.0.0","notes":"blocked","expectedRevision":1}`, legacy.ID, scope)
			assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, "/api/v1/marketplace/asset-publish", publish, principal, "blocked-publish"), http.StatusBadRequest, "marketplace.agent.managed_role_required")
			promote := fmt.Sprintf(`{"assetId":%q,"fromScope":%q,"targetScope":"workspace","workspaceId":"workspace-a","version":"1.0.0","notes":"blocked","expectedRevision":1}`, legacy.ID, scope)
			assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, "/api/v1/marketplace/asset-promote", promote, principal, "blocked-promote"), http.StatusBadRequest, "marketplace.agent.managed_role_required")
			for _, id := range []string{legacy.ID, managed.ID} {
				current, err := marketplace.Get(t.Context(), principal, id)
				if err != nil || current.Revision != 1 || len(current.Releases) != 0 {
					t.Fatalf("history changed=%#v err=%v", current, err)
				}
			}

			// 关闭 A2A 后，托管角色的创建、CAS 保存仍可走同一公开 API。
			create = fmt.Sprintf(`{"kind":"agent","name":"created-role","displayName":"Created role","scope":%q,"workspaceId":%q,"content":%s}`, scope, workspace, role)
			created := assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, "/api/v1/marketplace/asset-create", create, principal, "managed-create"), http.StatusCreated, "ok")
			createdID := created.Data.(map[string]any)["id"].(string)
			save = fmt.Sprintf(`{"assetId":%q,"scope":%q,"expectedRevision":1,"content":%s}`, createdID, scope, role)
			assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, "/api/v1/marketplace/asset-save-draft", save, principal, "managed-save"), http.StatusOK, "ok")

			publish = fmt.Sprintf(`{"assetId":%q,"scope":%q,"version":"1.0.0","notes":"managed release","expectedRevision":2}`, createdID, scope)
			assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, "/api/v1/marketplace/asset-publish", publish, principal, "managed-publish"), http.StatusCreated, "ok")
			assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, "/api/v1/marketplace/asset-get?assetId="+createdID, "", principal, ""), http.StatusOK, "ok")
		})
	}
}

type agentHubCapabilityValidator struct{}

func (agentHubCapabilityValidator) ValidateManagedRoleCapabilities(context.Context, iam.Principal, string, []assetlibrary.ManagedCapabilityReference) error {
	return nil
}
