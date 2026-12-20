package maasintegration

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
)

type testStore struct {
	mu             sync.Mutex
	operation      sync.Mutex
	selected       selection
	accounts       map[string]account
	failAccount    bool
	accountWrites  int
	platformWrites int
}

func (s *testStore) LoadSelection(context.Context) (selection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.selected, nil
}
func (s *testStore) Select(_ context.Context, binding string, revision uint64) (selection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if revision != s.selected.Revision || s.selected.Selected {
		return selection{}, ErrConflict
	}
	s.selected = selection{Selected: true, Binding: binding, Revision: revision + 1}
	return s.selected, nil
}
func (s *testStore) SavePlatform(_ context.Context, ready bool, revision uint64, problem string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.platformWrites++
	s.selected.Ready, s.selected.CredentialRevision, s.selected.Error = ready, revision, problem
	return nil
}
func (s *testStore) LoadAccount(_ context.Context, id string) (account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, ok := s.accounts[id]
	if !ok {
		value = account{UserID: id, State: "pending"}
	}
	return value, nil
}
func (s *testStore) SaveAccount(_ context.Context, value account) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.accountWrites++
	if s.failAccount && value.State == "ready" {
		s.failAccount = false
		return errors.New("receipt write failed")
	}
	value.UpdatedAt = time.Now().UTC()
	s.accounts[value.UserID] = value
	return nil
}
func (s *testStore) WithLock(ctx context.Context, _ string, action func(context.Context) error) error {
	s.operation.Lock()
	defer s.operation.Unlock()
	return action(ctx)
}

type remoteFixture struct {
	mu             sync.Mutex
	members        map[string]memberRequest
	keys           map[string]credential
	calls          int
	loseNext       bool
	failSuspension bool
	afterKey       func(string)
}

func (f *remoteFixture) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if r.Header.Get("X-Platform-Authorization") != "integration-test-token" {
		w.WriteHeader(401)
		return
	}
	var data any
	switch strings.TrimPrefix(r.URL.Path, "/api/v1/integrations/") {
	case "capabilities":
		data = map[string]any{"version": "v1", "catalog_version": "ai-gateway.v1", "operations": []string{"members.ensure", "credentials.ensure", "platform-credential.ensure"}}
	case "members/ensure":
		var request memberRequest
		if json.NewDecoder(r.Body).Decode(&request) != nil {
			w.WriteHeader(400)
			return
		}
		if f.failSuspension && request.AccessStatus == "suspended" {
			w.WriteHeader(503)
			return
		}
		f.members[request.ExternalID] = request
		data = map[string]any{"member": map[string]string{"id": "remote-" + request.ExternalID, "external_id": request.ExternalID}}
	case "credentials/ensure", "platform-credential/ensure":
		var request map[string]string
		if json.NewDecoder(r.Body).Decode(&request) != nil {
			w.WriteHeader(400)
			return
		}
		id := request["external_id"]
		if id == "" {
			id = "platform-project"
		}
		key, ok := f.keys[id]
		if !ok {
			key = credential{KeyID: "key-" + id, APIKey: "secret-" + id, Generation: 1}
			f.keys[id] = key
		}
		data = key
		if f.afterKey != nil {
			f.afterKey(id)
		}
		if !f.loseNext {
			break
		}
		f.loseNext = false
		connection, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = connection.Close()
		}
		return
	default:
		w.WriteHeader(404)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": data})
}

type fixture struct {
	service   *Service
	store     *testStore
	remote    *remoteFixture
	users     *identitytest.MemoryRepository
	admin     identity.Principal
	member    identity.User
	adminCtx  context.Context
	memberCtx context.Context
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	users := identitytest.NewMemoryRepository()
	identities := identity.NewService(users)
	adminUser, err := identities.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.test", DisplayName: "Admin", Password: "local integration password", OrganizationName: "Test", OrganizationSlug: "test"})
	if err != nil {
		t.Fatal(err)
	}
	admin, err := identities.ResolveActivePrincipal(t.Context(), adminUser.ID)
	if err != nil {
		t.Fatal(err)
	}
	member := identity.User{ID: "00000000-0000-4000-8000-000000000099", Email: "member@example.test", DisplayName: "Member", Status: identity.UserActive, Kind: identity.UserKindHuman, Revision: 1}
	if err = users.CreateUser(t.Context(), member); err != nil {
		t.Fatal(err)
	}
	if err = users.UpsertOrganizationMembership(t.Context(), identity.OrganizationMembership{OrganizationID: identity.DefaultOrganizationID, UserID: member.ID, Role: identity.PlatformRoleMember}); err != nil {
		t.Fatal(err)
	}
	registry, err := gateway.New(gateway.Config{Path: filepath.Join(t.TempDir(), "gateways.json"), EncryptionKey: []byte(strings.Repeat("a", 32))})
	if err != nil {
		t.Fatal(err)
	}
	if err = registry.SetCredentialAuthority(identities); err != nil {
		t.Fatal(err)
	}
	remote := &remoteFixture{members: map[string]memberRequest{}, keys: map[string]credential{}}
	server := httptest.NewServer(http.HandlerFunc(remote.serve))
	t.Cleanup(server.Close)
	config := Config{Enabled: true, AllowHTTP: true, ControlPlaneURL: server.URL, GatewayURL: server.URL + "/v1", ConsoleURL: server.URL, Issuer: "https://fusion.example.test/oidc", IntegrationToken: "integration-test-token"}
	service, err := NewService(config, &PostgresStore{}, users, identities, registry)
	if err != nil {
		t.Fatal(err)
	}
	store := &testStore{accounts: map[string]account{}}
	service.store = store
	return fixture{service: service, store: store, remote: remote, users: users, admin: admin, member: member, adminCtx: identity.WithPrincipal(t.Context(), admin), memberCtx: identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: member.ID})}
}

func (f fixture) selectAndReconcile(t *testing.T) {
	t.Helper()
	if _, err := f.service.Select(f.adminCtx, SelectRequest{}); err != nil {
		t.Fatal(err)
	}
	if err := f.service.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
}
