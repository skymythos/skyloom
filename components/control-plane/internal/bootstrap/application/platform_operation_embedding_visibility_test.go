package application

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/operation"
)

func platformCatalogSearch(t *testing.T, bridge *platformOperationBridge, user, query string, limit int) []operation.Definition {
	t.Helper()
	raw, err := bridge.Search(t.Context(), user, query, limit)
	var result struct {
		Operations []operation.Definition `json:"operations"`
		Count      int                    `json:"count"`
	}
	if err != nil || json.Unmarshal(raw, &result) != nil || result.Count != len(result.Operations) {
		t.Fatalf("invalid catalog result: %s %v", raw, err)
	}
	return result.Operations
}

func TestPlatformOperationBridgeEmbeddingDiscoveryFollowsPlatformPermissions(t *testing.T) {
	t.Parallel()
	bridge, _, identities, _ := newPlatformBridgeFixture(t)
	identities.users["operator"] = iam.Principal{SubjectID: "operator", Status: iam.UserActive, PlatformRole: iam.PlatformRoleOperations}
	identities.users["workspace-admin"] = iam.Principal{SubjectID: "workspace-admin", Status: iam.UserActive, PlatformRole: iam.PlatformRoleMember,
		WorkspaceIDs: []string{"workspace-a"}, Memberships: []iam.Membership{{WorkspaceID: "workspace-a", Role: iam.WorkspaceAdmin}}}
	var embeddingIDs []string
	for _, definition := range platformCatalogSearch(t, bridge, "admin", "embedding", 20) {
		if strings.HasPrefix(definition.Path, "/api/v1/embedding-") {
			embeddingIDs = append(embeddingIDs, definition.OperationID)
		}
	}
	if len(embeddingIDs) == 0 {
		t.Fatal("real catalog has no platform Embedding operations")
	}
	for _, user := range []string{"a", "workspace-admin", "admin", "operator"} {
		t.Run(user, func(t *testing.T) {
			allowed := user == "admin" || user == "operator"
			for _, definition := range platformCatalogSearch(t, bridge, user, "embedding", 20) {
				if !allowed && strings.HasPrefix(definition.Path, "/api/v1/embedding-") {
					t.Fatalf("Workspace actor discovered %s", definition.OperationID)
				}
			}
			for _, id := range embeddingIDs {
				raw, err := bridge.Describe(t.Context(), user, id)
				if err != nil || (allowed && !strings.Contains(string(raw), `"operationId":"`+id+`"`)) || (!allowed && platformBridgeStatus(t, raw) != "not_found") {
					t.Fatalf("direct contract access %s: %s %v", id, raw, err)
				}
			}
		})
	}
	found := platformCatalogSearch(t, bridge, "a", "knowledgeBaseCreate", 1)
	if len(found) != 1 || found[0].OperationID != "knowledgeBaseCreate" {
		t.Fatalf("ordinary knowledge operation hidden: %#v", found)
	}
}

func TestPlatformOperationBridgeEmbeddingDiscoveryUsesCurrentRole(t *testing.T) {
	t.Parallel()
	bridge, _, identities, _ := newPlatformBridgeFixture(t)
	raw, _ := bridge.Describe(t.Context(), "admin", "embeddingGatewayOptions")
	if !strings.Contains(string(raw), `"operationId":"embeddingGatewayOptions"`) {
		t.Fatal(string(raw))
	}
	principal := identities.users["admin"]
	principal.PlatformRole = iam.PlatformRoleMember
	identities.users["admin"] = principal
	raw, _ = bridge.Describe(t.Context(), "admin", "embeddingGatewayOptions")
	if platformBridgeStatus(t, raw) != "not_found" {
		t.Fatalf("old role retained contract access: %s", raw)
	}
	for _, definition := range platformCatalogSearch(t, bridge, "admin", "embedding", 20) {
		if strings.HasPrefix(definition.Path, "/api/v1/embedding-") {
			t.Fatal("old role retained search access")
		}
	}
}

func TestPlatformOperationBridgeEmbeddingInvocationKeepsHTTPAuthorization(t *testing.T) {
	t.Parallel()
	bridge, mux, _, external := newPlatformBridgeFixture(t)
	calls := 0
	protected := bridge.Authenticator(external).Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := authz.RequirePlatformOperator(r.Context()); err != nil {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		calls++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":"ok","info":"","data":{}}`))
	}))
	mux.Handle("GET /api/v1/embedding-gateway/options", protected)
	denied, _ := bridge.Invoke(t.Context(), "a", "member-embedding-read", "embeddingGatewayOptions", nil, nil)
	if platformBridgeStatus(t, denied) != "rejected" || calls != 0 {
		t.Fatalf("direct invocation bypassed HTTP permission: %s calls=%d", denied, calls)
	}
	allowed, _ := bridge.Invoke(t.Context(), "admin", "admin-embedding-read", "embeddingGatewayOptions", nil, nil)
	if platformBridgeStatus(t, allowed) != "completed" || calls != 1 || external.calls != 0 {
		t.Fatalf("platform invocation changed: %s calls=%d external=%d", allowed, calls, external.calls)
	}
}
