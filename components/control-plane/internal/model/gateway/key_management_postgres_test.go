package llmgateway

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

type customFixture struct {
	mu      sync.Mutex
	ids     map[string]string
	enabled map[string]bool
	created int
}

func (f *customFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer test-management-token" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	encoder := json.NewEncoder(w)
	switch {
	case r.URL.Path == "/capabilities":
		_ = encoder.Encode(map[string]any{"version": "v1", "operations": []string{"credentials.ensure", "credentials.lookup", "credentials.set-status"}})
	case r.URL.Path == "/credentials/ensure":
		f.ensure(w, r)
	case strings.HasPrefix(r.URL.Path, "/credentials/by-request/"):
		id := f.ids[strings.TrimPrefix(r.URL.Path, "/credentials/by-request/")]
		if id == "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = encoder.Encode(map[string]any{"key_id": id, "enabled": f.enabled[id]})
	case strings.HasPrefix(r.URL.Path, "/credentials/status/"):
		id := strings.TrimPrefix(r.URL.Path, "/credentials/status/")
		var input struct{ Enabled bool }
		if _, ok := f.enabled[id]; !ok || json.NewDecoder(r.Body).Decode(&input) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.enabled[id] = input.Enabled
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *customFixture) ensure(w http.ResponseWriter, r *http.Request) {
	var input map[string]string
	if json.NewDecoder(r.Body).Decode(&input) != nil || input["installation_id"] != "test-installation" || input["gateway_id"] != "custom-gateway" || input["subject_id"] == "" || input["request_id"] == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	request := input["request_id"]
	id := f.ids[request]
	if id == "" {
		f.created++
		id = "key-" + input["subject_id"]
		f.ids[request], f.enabled[id] = id, true
		// 第一次提交成功后丢失响应，第二次对账必须重交付同一 Key。
		if f.created == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"key_id": id, "api_key": "secret-" + id, "enabled": f.enabled[id]})
}

type keyPostgresFixture struct {
	ctx      context.Context
	admin    identity.Principal
	registry *Registry
	identity *identity.Service
	users    *identity.PostgresRepository
	store    *PostgresRepository
	remote   *customFixture
	url      string
}

func newKeyPostgresFixture(t *testing.T) keyPostgresFixture {
	t.Helper()
	pool, users, err := identity.OpenPostgres(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	store := NewPostgresRepository(pool)
	if err = store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	identities := identity.NewService(users)
	admin, err := identities.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.test", DisplayName: "Admin", Password: "correct horse battery staple", OrganizationName: "Acme", OrganizationSlug: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	principal, err := identities.ResolveActivePrincipal(t.Context(), admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := NewAESKeyProvider("test", testKey())
	if err != nil {
		t.Fatal(err)
	}
	r := NewService(store, keys)
	if err = r.SetCredentialAuthority(identities); err != nil {
		t.Fatal(err)
	}
	remote := &customFixture{ids: map[string]string{}, enabled: map[string]bool{}}
	server := httptest.NewServer(remote)
	t.Cleanup(server.Close)
	return keyPostgresFixture{identity.WithPrincipal(t.Context(), principal), principal, r, identities, users, store, remote, server.URL}
}

func (f keyPostgresFixture) createMember(t *testing.T, name string) string {
	t.Helper()
	password := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	created, err := f.identity.CreatePlatformAccount(f.ctx, f.admin, name+"@example.test", name, identity.PlatformRoleMember, password)
	if err != nil {
		t.Fatal(err)
	}
	return created.User.UserID
}

func (f keyPostgresFixture) round(t *testing.T) {
	t.Helper()
	if err := f.registry.reconcileKeyManagement(f.ctx, f.store, "test-installation", f.users, f.identity); err != nil {
		t.Fatal(err)
	}
}

func (f keyPostgresFixture) status(t *testing.T) KeyManagementStatus {
	t.Helper()
	status, err := f.registry.KeyManagementStatus(f.ctx, "custom-gateway")
	if err != nil {
		t.Fatal(err)
	}
	return status
}

func TestPostgresCustomKeyManagementLifecycle(t *testing.T) {
	f := newKeyPostgresFixture(t)
	member := f.createMember(t, "member")
	manual := f.createMember(t, "manual")
	request := KeyManagementRequest{GatewayID: "custom-gateway", Provider: "custom", Enabled: true, BaseURL: f.url, Token: "test-management-token"}
	if status, err := f.registry.VerifyKeyManagement(f.ctx, request); err != nil || !status.Configured || status.Revision != 0 {
		t.Fatalf("verify unsaved gateway: %+v, %v", status, err)
	}
	if _, err := f.registry.SaveActivatedModels(f.ctx, SaveRequest{Gateway: Gateway{ID: request.GatewayID, Name: "Custom", BaseURL: "https://inference.example.test/v1", CatalogType: "custom"}}); err != nil {
		t.Fatal(err)
	}
	manualCtx := identity.WithPrincipal(f.ctx, identity.Principal{SubjectID: manual})
	if _, err := f.registry.SetCurrent(manualCtx, SetCredentialRequest{GatewayID: request.GatewayID, APIKey: "manual-key"}); err != nil {
		t.Fatal(err)
	}
	saved, err := f.registry.SaveKeyManagement(f.ctx, request)
	if err != nil || !saved.Configured || saved.Revision != 1 {
		t.Fatalf("save: %+v, %v", saved, err)
	}
	checkEncryptedManagementConfig(t, f)
	f.round(t)
	f.round(t)
	f.round(t)
	if status := f.status(t); status.Ready != 2 || status.Failed != 1 || status.Pending != 0 {
		t.Fatalf("delivery status: %+v", status)
	}
	checkDistinctRemoteKeys(t, f, member, manual)
	checkSuspendRestore(t, f, member, saved.Revision)
}

func checkEncryptedManagementConfig(t *testing.T, f keyPostgresFixture) {
	t.Helper()
	c, err := f.store.keyConfig(f.ctx, "custom-gateway")
	if err != nil || c.ciphertext == "" || strings.Contains(c.ciphertext, "test-management-token") {
		t.Fatal("management token not encrypted")
	}
	gateway, err := f.registry.GetAdmin(f.ctx, "custom-gateway")
	if err != nil || gateway.CatalogType != "custom" {
		t.Fatalf("catalog type did not round-trip: %+v, %v", gateway, err)
	}
}

func checkDistinctRemoteKeys(t *testing.T, f keyPostgresFixture, member, manual string) {
	t.Helper()
	for subject, key := range map[string]string{member: "secret-key-" + member, f.admin.SubjectID: "secret-key-" + f.admin.SubjectID, manual: "manual-key"} {
		ctx := identity.WithPrincipal(f.ctx, identity.Principal{SubjectID: subject})
		secret, err := f.registry.ResolveUserCredential(ctx, subject, "custom-gateway", 1)
		if err != nil || secret != key {
			t.Fatalf("unexpected credential for %s: %v", subject, err)
		}
	}
	f.remote.mu.Lock()
	defer f.remote.mu.Unlock()
	if f.remote.created != 2 {
		t.Fatalf("issued %d keys, expected two independent keys", f.remote.created)
	}
}

func checkSuspendRestore(t *testing.T, f keyPostgresFixture, subject string, revision uint64) {
	t.Helper()
	member, err := f.users.FindUserByID(f.ctx, subject)
	if err != nil {
		t.Fatal(err)
	}
	member.Status = identity.UserSuspended
	member, err = f.users.SaveUser(f.ctx, member, member.Revision)
	if err != nil {
		t.Fatal(err)
	}
	f.round(t)
	assertRemoteEnabled(t, f, subject, false)
	owned := identity.WithPrincipal(f.ctx, identity.Principal{SubjectID: subject})
	if _, err = f.registry.ResolveUserCredential(owned, subject, "custom-gateway", 1); !errors.Is(err, ErrForbidden) {
		t.Fatalf("suspended user retained access: %v", err)
	}
	member.Status = identity.UserActive
	if _, err = f.users.SaveUser(f.ctx, member, member.Revision); err != nil {
		t.Fatal(err)
	}
	f.round(t)
	assertRemoteEnabled(t, f, subject, true)
	if _, err = f.registry.SaveKeyManagement(f.ctx, KeyManagementRequest{GatewayID: "custom-gateway", ExpectedRevision: revision}); err != nil {
		t.Fatal(err)
	}
	f.createMember(t, "later")
	f.round(t)
	assertRemoteEnabled(t, f, subject, true)
}

func assertRemoteEnabled(t *testing.T, f keyPostgresFixture, subject string, enabled bool) {
	t.Helper()
	f.remote.mu.Lock()
	defer f.remote.mu.Unlock()
	if f.remote.enabled["key-"+subject] != enabled || f.remote.created != 2 {
		t.Fatalf("remote status/creation count does not match required lifecycle")
	}
}
