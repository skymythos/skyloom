package maasintegrationhttp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	maas "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/maasintegration"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
)

func handlerFixture(t *testing.T) (*Handler, identity.Principal, *identitytest.MemoryRepository) {
	t.Helper()
	users := identitytest.NewMemoryRepository()
	identities := identity.NewService(users)
	user, err := identities.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.test", DisplayName: "Admin", Password: "local integration password", OrganizationName: "Test", OrganizationSlug: "test"})
	if err != nil {
		t.Fatal(err)
	}
	principal, err := identities.ResolveActivePrincipal(t.Context(), user.ID)
	if err != nil {
		t.Fatal(err)
	}
	service, err := maas.NewService(maas.Config{}, nil, users, identities, nil)
	if err != nil {
		t.Fatal(err)
	}
	return New(service), principal, users
}

func TestHandlerContractAndCurrentAuthorization(t *testing.T) {
	h, principal, users := handlerFixture(t)
	if len(h.Paths()) != 4 {
		t.Fatal(h.Paths())
	}
	for _, test := range []struct {
		path, method, body, key string
		status                  int
	}{
		{"/api/v1/platform/maas-get", "GET", "", "", 200},
		{"/api/v1/account/maas-get", "GET", "", "", 200},
		{"/api/v1/account/maas-retry", "POST", "", "retry", 200},
		{"/api/v1/platform/maas-select", "POST", `{"expectedRevision":0}`, "select", 503},
		{"/api/v1/platform/maas-select", "POST", `{`, "select", 400},
		{"/api/v1/platform/maas-select", "POST", `{"apiKey":"forbidden"}`, "select", 400},
		{"/api/v1/platform/maas-select", "POST", `{}`, "", 400},
		{"/api/v1/account/maas-retry", "POST", "", strings.Repeat("x", 257), 400},
		{"/api/v1/platform/maas-get?user=another", "GET", "", "", 400},
		{"/api/v1/platform/maas-get", "POST", "", "", 405},
		{"/missing", "GET", "", "", 404},
	} {
		request := httptest.NewRequest(test.method, test.path, strings.NewReader(test.body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Idempotency-Key", test.key)
		request = request.WithContext(identity.WithPrincipal(request.Context(), principal))
		response := httptest.NewRecorder()
		h.ServeHTTP(response, request)
		if response.Code != test.status {
			t.Fatalf("%s: status %d want %d body %s", test.path, response.Code, test.status, response.Body)
		}
	}
	// 旧管理员 principal 在角色降级后，即使重复请求同一 Idempotency-Key，也不能重放授权结果。
	member := principal
	member.PlatformRole = identity.PlatformRoleMember
	member.Roles = []identity.Role{identity.RolePlatformMember}
	for _, actor := range []identity.Principal{{}, member} {
		request := httptest.NewRequest(http.MethodGet, "/api/v1/platform/maas-get", nil)
		if actor.SubjectID != "" {
			request = request.WithContext(identity.WithPrincipal(request.Context(), actor))
		}
		response := httptest.NewRecorder()
		h.ServeHTTP(response, request)
		if actor.SubjectID == "" && response.Code != 403 {
			t.Fatal(response.Code)
		}
	}
	if err := users.UpsertOrganizationMembership(t.Context(), identity.OrganizationMembership{OrganizationID: identity.DefaultOrganizationID, UserID: principal.SubjectID, Role: identity.PlatformRoleMember}); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v1/platform/maas-get", nil)
	request = request.WithContext(identity.WithPrincipal(request.Context(), principal))
	response := httptest.NewRecorder()
	h.ServeHTTP(response, request)
	if response.Code != 403 {
		t.Fatal("stale administrator principal retained access")
	}
}

func TestHandlerUnavailableAndSafeErrorProjection(t *testing.T) {
	h := New(nil)
	response := httptest.NewRecorder()
	h.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/platform/maas-get", nil))
	if response.Code != 503 {
		t.Fatal(response.Code)
	}
	for _, test := range []struct {
		err    error
		status int
	}{{maas.ErrConflict, 409}, {maas.ErrForbidden, 403}, {maas.ErrInvalid, 400}, {maas.ErrUnavailable, 503}} {
		response = httptest.NewRecorder()
		writeError(response, httptest.NewRequest(http.MethodGet, "/", nil), test.err)
		if response.Code != test.status {
			t.Fatal(response.Code)
		}
		var envelope map[string]any
		if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
		if envelope["code"] == "ok" {
			t.Fatal("error projected as success")
		}
	}
}
