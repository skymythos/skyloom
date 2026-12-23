package capabilityhttp

import (
	"net/http"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
)

func TestAgentRoleTagsHTTPAuthorizationAndCRUD(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	handler := New(Config{Marketplace: service})

	admin := iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin}
	wsAdmin := iam.Principal{SubjectID: "ws-admin", Memberships: []iam.Membership{{WorkspaceID: "ws-1", Role: iam.WorkspaceAdmin}}}
	otherWSAdmin := iam.Principal{SubjectID: "other-ws-admin", Memberships: []iam.Membership{{WorkspaceID: "ws-2", Role: iam.WorkspaceAdmin}}}
	member := iam.Principal{SubjectID: "member", Memberships: []iam.Membership{{WorkspaceID: "ws-1", Role: iam.WorkspaceMember}}}

	listPath := "/api/v1/marketplace/agent-role-tag-list"
	createPath := "/api/v1/marketplace/agent-role-tag-create"
	savePath := "/api/v1/marketplace/agent-role-tag-save"
	deletePath := "/api/v1/marketplace/agent-role-tag-delete"

	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, listPath, "", iam.Principal{}, ""), http.StatusUnauthorized, "auth.unauthenticated")
	initial := assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, listPath, "", member, ""), http.StatusOK, "ok")
	items := initial.Data.(map[string]any)["items"].([]any)
	if len(items) != 4 {
		t.Fatalf("initial items = %+v", items)
	}

	createBody := `{"workspaceId":"ws-1","id":"security-ops","label":"安全运维"}`
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, createPath, createBody, wsAdmin, ""), http.StatusBadRequest, "request.idempotency_key_required")
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, createPath, createBody, member, "k1"), http.StatusForbidden, "auth.forbidden")
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, createPath, createBody, otherWSAdmin, "k2"), http.StatusForbidden, "auth.forbidden")

	created := assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, createPath, createBody, wsAdmin, "k3"), http.StatusCreated, "ok")
	if created.Data.(map[string]any)["id"] != "security-ops" {
		t.Fatalf("created = %+v", created.Data)
	}
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, createPath, `{"workspaceId":"ws-1","label":"安全运维"}`, admin, "k4"), http.StatusConflict, "marketplace.asset.name_exists")

	saveBody := `{"workspaceId":"ws-1","id":"security-ops","label":"安全合规","expectedRevision":1}`
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, savePath, saveBody, member, "k5"), http.StatusForbidden, "auth.forbidden")
	saved := assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, savePath, saveBody, wsAdmin, "k6"), http.StatusOK, "ok")
	if saved.Data.(map[string]any)["revision"] != float64(2) {
		t.Fatalf("saved = %+v", saved.Data)
	}
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, savePath, saveBody, wsAdmin, "k7"), http.StatusConflict, "marketplace.asset.revision_conflict")

	deleteBody := `{"workspaceId":"ws-1","id":"security-ops","expectedRevision":2}`
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, deletePath, deleteBody, member, "k8"), http.StatusForbidden, "auth.forbidden")
	deleted := assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, deletePath, deleteBody, wsAdmin, "k9"), http.StatusOK, "ok")
	if deleted.Data.(map[string]any)["deleted"] != true {
		t.Fatalf("deleted = %+v", deleted.Data)
	}
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, deletePath, deleteBody, wsAdmin, "k10"), http.StatusNotFound, "marketplace.asset.not_found")
}

func TestAgentRoleTagsHTTPUnavailable(t *testing.T) {
	admin := iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin}
	handler := New(Config{})
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodGet, "/api/v1/marketplace/agent-role-tag-list", "", admin, ""), 503, "marketplace.asset.unavailable")
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, "/api/v1/marketplace/agent-role-tag-create", `{"label":"x"}`, admin, "k1"), 503, "marketplace.asset.unavailable")
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, "/api/v1/marketplace/agent-role-tag-save", `{"id":"x","label":"y","expectedRevision":1}`, admin, "k2"), 503, "marketplace.asset.unavailable")
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, "/api/v1/marketplace/agent-role-tag-delete", `{"id":"x"}`, admin, "k3"), 503, "marketplace.asset.unavailable")
}
