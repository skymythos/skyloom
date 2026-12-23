package openapikeyhttp

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	openapikeytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/openapikeytest"
)

func testServiceFixture(now *time.Time, active map[string]iam.Principal) (openapikey.Service, *openapikeytest.MemoryStore) {
	store := openapikeytest.NewMemoryStore()
	svc := openapikey.Service{
		Store: store,
		Resolve: func(_ context.Context, uid string) (iam.Principal, error) {
			p, ok := active[uid]
			if !ok {
				return iam.Principal{}, iam.ErrAuthenticationFailed
			}
			return p, nil
		},
		Now:       func() time.Time { return *now },
		TouchSync: true,
	}
	return svc, store
}

func adminUser(id, ws string) iam.Principal {
	return iam.Principal{
		SubjectID:    id,
		DisplayName:  "Admin " + id,
		Status:       iam.UserActive,
		PlatformRole: iam.PlatformRoleMember,
		Memberships:  []iam.Membership{{WorkspaceID: ws, Role: iam.WorkspaceAdmin}},
	}
}

func TestManagementEndpointsEndToEnd(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	admin := adminUser("u-admin", "ws-1")
	svc, _ := testServiceFixture(&now, map[string]iam.Principal{"u-admin": admin})
	h := Handler{Service: svc}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/openapi-keys/create", strings.NewReader(`{
		"workspaceId":"ws-1","name":"CI Caller","expiresInDays":30,
		"grants":[{"scope":"automation:runs:create","resourceType":"automation_flow","resourceIds":["flow-1"]}]
	}`))
	req = req.WithContext(iam.WithPrincipal(req.Context(), admin))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"token":"fok_`) {
		t.Fatalf("create = %d %s", rec.Code, rec.Body.String())
	}
	var env struct {
		Data openapikey.CreatedKey `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}

	// 普通成员拒绝访问 list 全量
	member := iam.Principal{SubjectID: "u-mem", Status: iam.UserActive, Memberships: []iam.Membership{{WorkspaceID: "ws-1", Role: iam.WorkspaceMember}}}
	listReq := httptest.NewRequest(http.MethodGet, "/api/v1/openapi-keys/list?workspaceId=ws-1", nil)
	listReq = listReq.WithContext(iam.WithPrincipal(listReq.Context(), member))
	listRec := httptest.NewRecorder()
	h.ServeHTTP(listRec, listReq)
	if listRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for member list, got %d %s", listRec.Code, listRec.Body.String())
	}

	// 续期与吊销
	renewReq := httptest.NewRequest(http.MethodPost, "/api/v1/openapi-keys/renew", strings.NewReader(
		`{"workspaceId":"ws-1","keyId":"`+env.Data.Key.ID+`","expectedRevision":1,"expiresInDays":90}`,
	))
	renewReq = renewReq.WithContext(iam.WithPrincipal(renewReq.Context(), admin))
	renewRec := httptest.NewRecorder()
	h.ServeHTTP(renewRec, renewReq)
	if renewRec.Code != http.StatusOK {
		t.Fatalf("renew = %d %s", renewRec.Code, renewRec.Body.String())
	}

	eventsReq := httptest.NewRequest(http.MethodGet, "/api/v1/openapi-keys/events?workspaceId=ws-1&keyId="+env.Data.Key.ID, nil)
	eventsReq = eventsReq.WithContext(iam.WithPrincipal(eventsReq.Context(), admin))
	eventsRec := httptest.NewRecorder()
	h.ServeHTTP(eventsRec, eventsReq)
	if eventsRec.Code != http.StatusOK || !strings.Contains(eventsRec.Body.String(), `"action":"renewed"`) {
		t.Fatalf("events = %d %s", eventsRec.Code, eventsRec.Body.String())
	}
}

func TestDualAuthMiddlewareGuardsAndNoCookieFallback(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	admin := adminUser("u-admin", "ws-1")
	active := map[string]iam.Principal{"u-admin": admin}
	svc, store := testServiceFixture(&now, active)

	created, err := svc.Create(t.Context(), admin, openapikey.CreateInput{
		WorkspaceID: "ws-1",
		Name:        "Search Key",
		Grants:      []openapikey.Grant{{Scope: openapikey.ScopeKnowledgeBasesSearch, ResourceType: openapikey.ResourceKnowledgeBase, ResourceIDs: []string{"kb-1"}}},
		ExpiresAt:   func() *time.Time { v := now.AddDate(0, 0, 30); return &v }(),
	})
	if err != nil {
		t.Fatal(err)
	}

	sessionCalled := false
	mw := DualAuthMiddleware(&svc, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sessionCalled = true
			next.ServeHTTP(w, r.WithContext(iam.WithPrincipal(r.Context(), admin)))
		})
	}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		caller, hasCaller := openapikey.CallerFromContext(r.Context())
		p, _ := iam.PrincipalFromContext(r.Context())
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(caller.KeyID + "|" + p.SubjectID + "|" + map[bool]string{true: "machine", false: "user"}[hasCaller]))
	}))

	// 1. 无 Authorization 走会话
	rec := httptest.NewRecorder()
	mw.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/knowledge-base/search", nil))
	if rec.Code != http.StatusOK || !sessionCalled || !strings.Contains(rec.Body.String(), "|user") {
		t.Fatalf("session pass = %d %s called=%v", rec.Code, rec.Body.String(), sessionCalled)
	}

	// 2. 携带非开放路由 Bearer 时直接 403，不回退会话
	sessionCalled = false
	blocked := httptest.NewRequest(http.MethodPost, "/api/v1/knowledge-document/save-draft", nil)
	blocked.Header.Set("Authorization", "Bearer "+created.Token)
	rec = httptest.NewRecorder()
	mw.ServeHTTP(rec, blocked)
	if rec.Code != http.StatusForbidden || sessionCalled || !strings.Contains(rec.Body.String(), "openapikey.endpoint_not_exposed") {
		t.Fatalf("expected 403 endpoint_not_exposed, got %d %s sessionCalled=%v", rec.Code, rec.Body.String(), sessionCalled)
	}

	// 3. Scope 不足 -> 403
	deniedScope := httptest.NewRequest(http.MethodGet, "/api/v1/knowledge-document/content", nil)
	deniedScope.Header.Set("Authorization", "Bearer "+created.Token)
	rec = httptest.NewRecorder()
	mw.ServeHTTP(rec, deniedScope)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "openapikey.insufficient_scope") {
		t.Fatalf("expected 403 insufficient_scope, got %d %s", rec.Code, rec.Body.String())
	}

	// 4. 正确路由 -> 注入 Caller 与受限 ActorID
	allowedReq := httptest.NewRequest(http.MethodPost, "/api/v1/knowledge-base/search", nil)
	allowedReq.Header.Set("Authorization", "Bearer "+created.Token)
	rec = httptest.NewRecorder()
	mw.ServeHTTP(rec, allowedReq)
	if rec.Code != http.StatusOK || rec.Body.String() != created.Key.ID+"|openapi-key:"+created.Key.ID+"|machine" {
		t.Fatalf("allowed response = %d %s", rec.Code, rec.Body.String())
	}

	// 5. legacy_ksk 在 /api/v1/knowledge-sync/import 保留 knowledge-sync-token ActorID
	kskSecret := base64.RawURLEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	kskToken := "ksk_" + kskSecret
	sum := sha256.Sum256([]byte(kskToken))
	store.SeedLegacyForTest(openapikey.StoredRecord{
		Key: openapikey.Key{
			ID: "legacy-ksk-1", WorkspaceID: "ws-1", Name: "sync", HashScheme: openapikey.HashSchemeLegacyKsk,
			Revision: 1, CreatedBy: "u-admin", CreatedAt: now, ExpiresAt: now.AddDate(0, 0, 10),
			Grants: []openapikey.Grant{{Scope: openapikey.ScopeKnowledgeSyncImport, ResourceType: openapikey.ResourceKnowledgeSyncTask, ResourceIDs: []string{"task-1"}}},
		},
		SecretHash: sum[:],
	})
	syncReq := httptest.NewRequest(http.MethodPost, "/api/v1/knowledge-sync/import", nil)
	syncReq.Header.Set("Authorization", "Bearer "+kskToken)
	rec = httptest.NewRecorder()
	mw.ServeHTTP(rec, syncReq)
	if rec.Code != http.StatusOK || rec.Body.String() != "legacy-ksk-1|knowledge-sync-token:legacy-ksk-1|machine" {
		t.Fatalf("ksk import response = %d %s", rec.Code, rec.Body.String())
	}

	// 6. 委托人失效 -> 403 owner_inactive
	delete(active, "u-admin")
	inactiveReq := httptest.NewRequest(http.MethodPost, "/api/v1/knowledge-base/search", nil)
	inactiveReq.Header.Set("Authorization", "Bearer "+created.Token)
	rec = httptest.NewRecorder()
	mw.ServeHTTP(rec, inactiveReq)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "openapikey.owner_inactive") {
		t.Fatalf("expected owner_inactive 403, got %d %s", rec.Code, rec.Body.String())
	}
}
