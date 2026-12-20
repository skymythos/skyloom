package capabilityhttp

import (
	"encoding/json"
	"net/http"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
)

func TestMarketplaceCurrentTemplateCreateDoesNotRequireUserVersion(t *testing.T) {
	for _, kind := range []assetlibrary.Kind{assetlibrary.KindFlow, assetlibrary.KindWorkNode} {
		t.Run(string(kind), func(t *testing.T) {
			service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
			content := json.RawMessage(`{"apiVersion":"fusion.io/v1alpha1","kind":"Flow","metadata":{"name":"scope-probe"},"spec":{"title":"Scope Probe","worknodes":[{"id":"run","title":"Run","kind":"generated","employee":{"id":"own"},"model":"","outputs":["result"]}]}}`)
			if kind == assetlibrary.KindWorkNode {
				var value map[string]any
				if err := json.Unmarshal([]byte(workNodeCreateContent), &value); err != nil {
					t.Fatal(err)
				}
				delete(value["metadata"].(map[string]any), "version")
				content, _ = json.Marshal(value)
			}
			body, _ := json.Marshal(marketplaceCreateRequest{Kind: kind, Name: "scope-probe", DisplayName: "Scope Probe", Content: content, Scope: assetlibrary.ScopeWorkspace, WorkspaceID: "workspace-a"})
			result := serveCapability(New(Config{Marketplace: service, TemplateAssignments: marketplaceEmployeeGuard()}), http.MethodPost, "/api/v1/marketplace/asset-create", string(body), marketplaceCreatePrincipal(iam.PlatformRoleMember, iam.WorkspaceMember), "current-probe")
			assertCapabilityEnvelope(t, result, http.StatusCreated, "ok")
			var envelope struct {
				Data assetlibrary.Asset `json:"data"`
			}
			if err := json.Unmarshal(result.Body.Bytes(), &envelope); err != nil {
				t.Fatal(err)
			}
			if envelope.Data.LatestVersion == "" || len(envelope.Data.Releases) != 1 || envelope.Data.HasDraftChanges {
				t.Fatalf("created resource has no usable snapshot: %#v", envelope.Data)
			}
			var saved map[string]any
			if err := json.Unmarshal(envelope.Data.Draft.Content, &saved); err != nil {
				t.Fatal(err)
			}
			if _, ok := saved["metadata"].(map[string]any)["version"]; ok {
				t.Fatal("internal version leaked into mutable source")
			}
		})
	}
}
