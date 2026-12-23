package notificationconnection

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

type memoryStore struct {
	sync.Mutex
	values map[string][]Record
}

func (m *memoryStore) Get(_ context.Context, id string, revision uint64) (Record, error) {
	m.Lock()
	defer m.Unlock()
	versions := m.values[id]
	if len(versions) == 0 || revision > uint64(len(versions)) {
		return Record{}, ErrNotFound
	}
	if revision == 0 {
		revision = uint64(len(versions))
	}
	return versions[revision-1], nil
}

func (m *memoryStore) List(context.Context) ([]Record, error) {
	m.Lock()
	defer m.Unlock()
	result := []Record{}
	for _, versions := range m.values {
		result = append(result, versions[len(versions)-1])
	}
	return result, nil
}

func (m *memoryStore) Save(_ context.Context, value Record, expected uint64) (Record, error) {
	m.Lock()
	defer m.Unlock()
	if uint64(len(m.values[value.ID])) != expected {
		return Record{}, ErrConflict
	}
	m.values[value.ID] = append(m.values[value.ID], value)
	return value, nil
}

func fixture(t *testing.T) (Service, iam.Principal, iam.Principal) {
	t.Helper()
	cipher, err := llmgateway.NewAESKeyProvider("test", []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	admin := iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}, WorkspaceIDs: []string{"a", "b"}}
	member := iam.Principal{SubjectID: "member", WorkspaceIDs: []string{"a"}, Memberships: []iam.Membership{{WorkspaceID: "a", Role: iam.WorkspaceMember}}}
	return Service{Store: &memoryStore{values: map[string][]Record{}}, Cipher: cipher}, admin, member
}

func create(t *testing.T, service Service, actor iam.Principal, scope, workspace string) Connection {
	t.Helper()
	secret := strings.Repeat("secret-", 8)
	c, err := service.Save(t.Context(), actor, SaveRequest{Connection: Connection{Name: "notify", Scope: scope, WorkspaceID: workspace, AllowedWorkspaces: []string{}, AllowedFields: []string{"runId", "status", "outputs"}, URL: "https://hooks.example/first", Enabled: true}, Secret: &secret})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestPlatformSharingIsExplicitAndWorkspaceConnectionsAreIsolated(t *testing.T) {
	s, admin, member := fixture(t)
	platform := create(t, s, admin, "platform", "")
	workspace := create(t, s, admin, "workspace", "b")
	for _, id := range []string{platform.ID, workspace.ID} {
		if _, err := s.Resolve(t.Context(), member, "a", id, 0); !errors.Is(err, ErrForbidden) {
			t.Fatalf("ungranted connection: %v", err)
		}
	}
	platform.AllowedWorkspaces = []string{"a"}
	platform, err := s.Save(t.Context(), admin, SaveRequest{Connection: platform, ExpectedRevision: platform.Revision})
	if err != nil {
		t.Fatal(err)
	}
	options, err := s.Usable(t.Context(), member, "a")
	if err != nil || len(options) != 1 || options[0].ID != platform.ID {
		t.Fatalf("options=%v error=%v", options, err)
	}
	if listed, listErr := s.List(t.Context(), member, "workspace", "a"); listErr != nil || len(listed) != 0 {
		t.Fatalf("workspace list=%v error=%v", listed, listErr)
	}
	if _, err = s.Save(t.Context(), member, SaveRequest{Connection: platform, ExpectedRevision: platform.Revision}); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
}

func TestFrozenDestinationAndCredentialStayVersionedUntilRevoked(t *testing.T) {
	s, admin, member := fixture(t)
	c := create(t, s, admin, "workspace", "a")
	firstSecret, err := s.Credentials(t.Context(), member, "a", c.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	replacement := strings.Repeat("replacement-", 4)
	c.URL = "https://hooks.example/second"
	c, err = s.Save(t.Context(), admin, SaveRequest{Connection: c, ExpectedRevision: 1, Secret: &replacement})
	if err != nil {
		t.Fatal(err)
	}
	frozen, err := s.Resolve(t.Context(), member, "a", c.ID, 1)
	if err != nil || frozen.URL != "" || !frozen.URLConfigured {
		t.Fatalf("%v %v", frozen, err)
	}
	secret, err := s.Credentials(t.Context(), member, "a", c.ID, 1)
	if err != nil || secret != firstSecret {
		t.Fatal("frozen credential changed", err)
	}
	c.Enabled = false
	if _, err = s.Save(t.Context(), admin, SaveRequest{Connection: c, ExpectedRevision: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Credentials(t.Context(), member, "a", c.ID, 1); !errors.Is(err, ErrForbidden) {
		t.Fatal("revocation did not affect frozen credential", err)
	}
}

func TestEncryptionMetadataBindingAndPublicResponses(t *testing.T) {
	s, admin, member := fixture(t)
	c := create(t, s, admin, "workspace", "a")
	record, err := s.Store.Get(t.Context(), c.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(record.Ciphertext, "secret-") {
		t.Fatal("plaintext at rest")
	}
	wrong := c
	wrong.WorkspaceID = "b"
	if _, err = s.Cipher.Unwrap(t.Context(), record.KeyVersion, record.Ciphertext, aad(wrong)); err == nil {
		t.Fatal("ciphertext accepted in another workspace")
	}
	options, err := s.Usable(t.Context(), member, "a")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(options)
	if strings.Contains(string(body), "https://") || strings.Contains(string(body), "secret-") || strings.Contains(string(body), "ciphertext") {
		t.Fatal(string(body))
	}
}

func TestExportRestrictionUpdatesAndCompareAndSwap(t *testing.T) {
	s, admin, member := fixture(t)
	c := create(t, s, admin, "workspace", "a")
	export := map[string]string{"result": "outputs.report.result"}
	if _, err := s.ResolveExport(t.Context(), member, "a", c.ID, 1, export); err != nil {
		t.Fatal(err)
	}
	c.AllowedFields = []string{"runId"}
	if _, err := s.Save(t.Context(), admin, SaveRequest{Connection: c, ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ResolveExport(t.Context(), member, "a", c.ID, 1, export); !errors.Is(err, ErrForbidden) {
		t.Fatal("frozen export escaped current policy", err)
	}
	if _, err := s.Save(t.Context(), admin, SaveRequest{Connection: c, ExpectedRevision: 1}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	c.Scope, c.WorkspaceID = "platform", ""
	if _, err := s.Save(t.Context(), admin, SaveRequest{Connection: c, ExpectedRevision: 2}); !errors.Is(err, ErrForbidden) {
		t.Fatal("scope reassignment accepted", err)
	}
}

func TestInvalidTargetsSecretsAndScopesAreRejected(t *testing.T) {
	s, admin, _ := fixture(t)
	secret := strings.Repeat("s", 32)
	base := Connection{Name: "notify", Scope: "workspace", WorkspaceID: "a", URL: "https://hooks.example", AllowedFields: []string{"status"}}
	for _, address := range []string{"ftp://hooks.example", "http:///callback", "http://user:secret@hooks.example", "http://hooks.example/#fragment", "https://user:secret@hooks.example", "https://hooks.example/#fragment"} {
		value := base
		value.URL = address
		if _, err := s.Save(t.Context(), admin, SaveRequest{Connection: value, Secret: &secret}); !errors.Is(err, ErrInvalid) {
			t.Fatal(address, err)
		}
	}
	short := "short"
	if _, err := s.Save(t.Context(), admin, SaveRequest{Connection: base, Secret: &short}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := s.Save(t.Context(), admin, SaveRequest{Connection: base}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

func TestSharingValidationAndUnavailableDependencies(t *testing.T) {
	s, admin, member := fixture(t)
	secret := strings.Repeat("s", 32)
	base := Connection{Name: "notify", Scope: "platform", URL: "https://hooks.example", AllowedFields: []string{"status"}, Enabled: true}
	for _, grants := range [][]string{{""}, {"a", "a"}, {" a"}} {
		c := base
		c.AllowedWorkspaces = grants
		if _, err := s.Save(t.Context(), admin, SaveRequest{Connection: c, Secret: &secret}); !errors.Is(err, ErrInvalid) {
			t.Fatal(grants, err)
		}
	}
	for _, fields := range [][]string{{"status", "status"}, {"outputs..x"}, {"\nstatus"}, {"*"}} {
		c := base
		c.AllowedFields = fields
		if _, err := s.Save(t.Context(), admin, SaveRequest{Connection: c, Secret: &secret}); !errors.Is(err, ErrInvalid) {
			t.Fatal(fields, err)
		}
	}
	base.AllWorkspaces = true
	c, err := s.Save(t.Context(), admin, SaveRequest{Connection: base, Secret: &secret})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Resolve(t.Context(), member, "a", c.ID, 0); err != nil {
		t.Fatal(err)
	}
	listed, err := s.List(t.Context(), admin, "platform", "")
	if err != nil || len(listed) != 1 {
		t.Fatal(listed, err)
	}
	if _, err = s.Resolve(t.Context(), member, "", c.ID, 0); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if _, err = s.Resolve(t.Context(), member, "a", c.ID, 99); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	missing := Service{Cipher: s.Cipher}
	if _, err = missing.List(t.Context(), admin, "platform", ""); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err = missing.Usable(t.Context(), member, "a"); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err = missing.Resolve(t.Context(), member, "a", c.ID, 0); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err = missing.Save(t.Context(), admin, SaveRequest{Connection: c}); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	s.Cipher = nil
	if _, err = s.Credentials(t.Context(), member, "a", c.ID, 1); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}
