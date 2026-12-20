package trackerconnector_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	trackerconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/trackerconnectortest"
)

func newTestKeys(t *testing.T) *llmgateway.AESKeyProvider {
	t.Helper()
	keys, err := llmgateway.NewAESKeyProvider("test-v1", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	return keys
}

func newTestRegistry(t *testing.T, options ...trackerconnector.ServiceOption) (*trackerconnector.Registry, *trackerconnectortest.MemoryRepository, *llmgateway.AESKeyProvider) {
	t.Helper()
	keys := newTestKeys(t)
	repository := trackerconnectortest.NewMemoryRepository()
	return trackerconnector.NewService(repository, keys, options...), repository, keys
}

func adminContext() context.Context {
	return identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
}

func userContext(userID string) context.Context {
	return identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: userID})
}

func bootstrapLinear(t *testing.T, registry *trackerconnector.Registry) {
	t.Helper()
	if err := registry.Bootstrap(t.Context(), trackerconnector.Connector{ID: "linear", Name: "Linear", Provider: trackerconnector.ProviderLinear, BaseURL: trackerconnector.LinearDefaultBaseURL, APIBaseURL: trackerconnector.LinearDefaultAPIBaseURL, Enabled: true}); err != nil {
		t.Fatal(err)
	}
}

func setLinearToken(t *testing.T, registry *trackerconnector.Registry, ctx context.Context, token string, expected uint64) trackerconnector.CredentialStatus {
	t.Helper()
	status, err := registry.SetCurrent(ctx, trackerconnector.SetCredentialRequest{ConnectorID: "linear", Token: token, ExpectedRevision: expected})
	if err != nil {
		t.Fatalf("SetCurrent(expected=%d) error = %v", expected, err)
	}
	return status
}

func TestBootstrapDefaultsIsIdempotentAndPreservesAdmin(t *testing.T) {
	registry, repository, _ := newTestRegistry(t)
	ctx := t.Context()
	for range 2 {
		if err := registry.BootstrapDefaults(ctx); err != nil {
			t.Fatal(err)
		}
	}
	linear, err := repository.GetConnector(ctx, "linear")
	if err != nil || linear.Provider != trackerconnector.ProviderLinear || linear.Name != "Linear" || linear.BaseURL != "https://linear.app" || linear.APIBaseURL != "https://api.linear.app/graphql" || linear.Enabled || linear.Revision != 1 {
		t.Fatalf("seed = %#v, %v", linear, err)
	}
	updated, err := registry.Save(adminContext(), trackerconnector.SaveRequest{Connector: trackerconnector.Connector{ID: "linear", Name: "Company Linear", Provider: trackerconnector.ProviderLinear, BaseURL: "https://linear.example", Enabled: false}, ExpectedRevision: 1})
	if err != nil || updated.Revision != 2 {
		t.Fatalf("Save() = %#v, %v", updated, err)
	}
	if err := registry.BootstrapDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	linear, err = repository.GetConnector(ctx, "linear")
	if err != nil || linear.Name != "Company Linear" || linear.Enabled || linear.Revision != 2 || linear.BaseURL != "https://linear.example" || linear.APIBaseURL != "https://api.linear.app/graphql" {
		t.Fatalf("admin definition was overwritten: %#v, %v", linear, err)
	}
}

func TestBootstrapDefaultsPreservesEnabledServiceAndCredential(t *testing.T) {
	registry, repository, keys := newTestRegistry(t)
	ctx := t.Context()
	if err := registry.BootstrapDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	connector := trackerconnector.Connector{ID: "linear", Name: "Company Linear", Provider: trackerconnector.ProviderLinear, BaseURL: "https://linear.example", APIBaseURL: "https://linear.example/graphql", Enabled: true}
	saved, err := registry.Save(adminContext(), trackerconnector.SaveRequest{Connector: connector, ExpectedRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	setLinearToken(t, registry, userContext("user-a"), "user-token", 0)
	credential, err := repository.GetCredential(ctx, "user-a", "linear", 0)
	if err != nil {
		t.Fatal(err)
	}
	restarted := trackerconnector.NewService(repository, keys)
	if err := restarted.BootstrapDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := repository.GetConnector(ctx, "linear")
	if err != nil || got != saved {
		t.Fatalf("connector after restart = %#v, %v; want %#v", got, err, saved)
	}
	gotCredential, err := repository.GetCredential(ctx, "user-a", "linear", 0)
	if err != nil || gotCredential != credential {
		t.Fatalf("credential changed after restart: %v", err)
	}
}

func TestAdminAndAvailabilityPermissions(t *testing.T) {
	registry, _, _ := newTestRegistry(t)
	member := userContext("user-a")
	if _, err := registry.Save(member, trackerconnector.SaveRequest{Connector: trackerconnector.Connector{ID: "linear", Name: "Linear", Provider: trackerconnector.ProviderLinear}}); !errors.Is(err, trackerconnector.ErrForbidden) {
		t.Fatalf("Save() error = %v", err)
	}
	if _, err := registry.ListAdmin(member); !errors.Is(err, trackerconnector.ErrForbidden) {
		t.Fatalf("ListAdmin() error = %v", err)
	}
	if _, err := registry.ListAvailable(context.Background()); !errors.Is(err, trackerconnector.ErrForbidden) {
		t.Fatalf("ListAvailable(unauthenticated) error = %v", err)
	}
	bootstrapLinear(t, registry)
	if _, err := registry.Save(adminContext(), trackerconnector.SaveRequest{Connector: trackerconnector.Connector{ID: "linear-disabled", Name: "Disabled", Provider: trackerconnector.ProviderLinear, BaseURL: "https://disabled.linear.example", Enabled: false}}); err != nil {
		t.Fatal(err)
	}
	available, err := registry.ListAvailable(member)
	if err != nil || len(available) != 1 || available[0].ID != "linear" || !available[0].Enabled {
		t.Fatalf("ListAvailable() = %#v, %v", available, err)
	}
	if _, err = registry.SetCurrent(member, trackerconnector.SetCredentialRequest{ConnectorID: "linear-disabled", Token: "token"}); !errors.Is(err, trackerconnector.ErrNotFound) {
		t.Fatalf("SetCurrent(disabled) error = %v", err)
	}
	listed, err := registry.ListAdmin(adminContext())
	if err != nil || len(listed) != 2 {
		t.Fatalf("ListAdmin() = %#v, %v", listed, err)
	}
}

func TestSaveCanonicalValidationAndDefaults(t *testing.T) {
	registry, _, _ := newTestRegistry(t)
	invalid := []trackerconnector.Connector{
		{ID: "Linear", Name: "Linear", Provider: trackerconnector.ProviderLinear},
		{ID: "linear", Name: " Linear", Provider: trackerconnector.ProviderLinear},
		{ID: "linear", Name: "", Provider: trackerconnector.ProviderLinear},
		{ID: "linear", Name: "Linear", Provider: trackerconnector.Provider("jira")},
		{ID: "linear", Name: "Linear", Provider: trackerconnector.ProviderLinear, BaseURL: "http://linear.app"},
		{ID: "linear", Name: "Linear", Provider: trackerconnector.ProviderLinear, BaseURL: "https://linear.app", APIBaseURL: "http://api.linear.app/graphql"},
		{ID: "linear", Name: "Linear", Provider: trackerconnector.ProviderLinear, BaseURL: "https://user@linear.app"},
		{ID: "linear", Name: "Linear", Provider: trackerconnector.ProviderLinear, BaseURL: "https://linear.app?x=1"},
	}
	for _, connector := range invalid {
		if _, err := registry.Save(adminContext(), trackerconnector.SaveRequest{Connector: connector}); !errors.Is(err, trackerconnector.ErrInvalid) {
			t.Fatalf("Save(%#v) error = %v", connector, err)
		}
	}
	saved, err := registry.Save(adminContext(), trackerconnector.SaveRequest{Connector: trackerconnector.Connector{ID: "linear", Name: "Linear", Provider: trackerconnector.ProviderLinear}})
	if err != nil || saved.BaseURL != "https://linear.app" || saved.APIBaseURL != "https://api.linear.app/graphql" {
		t.Fatalf("defaults = %#v, %v", saved, err)
	}
}

func TestSetCurrentValidatesTokenAndConnector(t *testing.T) {
	registry, _, _ := newTestRegistry(t)
	bootstrapLinear(t, registry)
	member := userContext("user-a")
	for _, token := range []string{"", " token", "token ", "tok\x00en", "tok\x1ben", "tok\u0085en", strings.Repeat("a", trackerconnector.CredentialMaxBytes+1)} {
		if _, err := registry.SetCurrent(member, trackerconnector.SetCredentialRequest{ConnectorID: "linear", Token: token}); !errors.Is(err, trackerconnector.ErrInvalid) {
			t.Fatalf("token %q error = %v", token, err)
		}
	}
	if _, err := registry.SetCurrent(member, trackerconnector.SetCredentialRequest{ConnectorID: "BAD", Token: "token"}); !errors.Is(err, trackerconnector.ErrInvalid) {
		t.Fatalf("invalid connector error = %v", err)
	}
	if _, err := registry.SetCurrent(member, trackerconnector.SetCredentialRequest{ConnectorID: "missing", Token: "token"}); !errors.Is(err, trackerconnector.ErrNotFound) {
		t.Fatalf("missing connector error = %v", err)
	}
	status := setLinearToken(t, registry, member, strings.Repeat("a", trackerconnector.CredentialMaxBytes), 0)
	if !status.Configured || status.Revision != 1 || status.UpdatedAt == nil {
		t.Fatalf("status = %#v", status)
	}
}

func TestCredentialCASStatusAndDelete(t *testing.T) {
	registry, _, _ := newTestRegistry(t)
	bootstrapLinear(t, registry)
	member := userContext("user-a")
	first := setLinearToken(t, registry, member, "first-token", 0)
	if !first.Configured || first.Revision != 1 || first.NeedsReauthorization {
		t.Fatalf("first = %#v", first)
	}
	if _, err := registry.SetCurrent(member, trackerconnector.SetCredentialRequest{ConnectorID: "linear", Token: "stale-token"}); !errors.Is(err, trackerconnector.ErrRevisionConflict) {
		t.Fatalf("stale SetCurrent error = %v", err)
	}
	rotated := setLinearToken(t, registry, member, "rotated-token", first.Revision)
	if rotated.Revision != 2 {
		t.Fatalf("rotated = %#v", rotated)
	}
	statuses, err := registry.StatusCurrent(member, "linear")
	if err != nil || len(statuses) != 1 || !statuses[0].Configured || statuses[0].Revision != 2 {
		t.Fatalf("StatusCurrent() = %#v, %v", statuses, err)
	}
	if _, err = registry.StatusCurrent(member, "missing"); !errors.Is(err, trackerconnector.ErrNotFound) {
		t.Fatalf("StatusCurrent(missing) error = %v", err)
	}
	if _, err = registry.StatusCurrent(member, "BAD"); !errors.Is(err, trackerconnector.ErrInvalid) {
		t.Fatalf("StatusCurrent(invalid) error = %v", err)
	}
	deleted, err := registry.DeleteCurrent(member, trackerconnector.DeleteCredentialRequest{ConnectorID: "linear", ExpectedRevision: rotated.Revision})
	if err != nil || deleted.Configured || deleted.Revision != 3 {
		t.Fatalf("DeleteCurrent() = %#v, %v", deleted, err)
	}
	if _, err = registry.DeleteCurrent(member, trackerconnector.DeleteCredentialRequest{ConnectorID: "linear", ExpectedRevision: rotated.Revision}); !errors.Is(err, trackerconnector.ErrRevisionConflict) {
		t.Fatalf("stale DeleteCurrent error = %v", err)
	}
	if _, err = registry.DeleteCurrent(member, trackerconnector.DeleteCredentialRequest{ConnectorID: "linear"}); !errors.Is(err, trackerconnector.ErrInvalid) {
		t.Fatalf("DeleteCurrent(expected=0) error = %v", err)
	}
	if _, err = registry.SetCurrent(member, trackerconnector.SetCredentialRequest{ConnectorID: "linear", Token: "after-delete"}); !errors.Is(err, trackerconnector.ErrRevisionConflict) {
		t.Fatalf("SetCurrent after delete error = %v", err)
	}
	if _, err = registry.StatusCurrent(context.Background(), ""); !errors.Is(err, trackerconnector.ErrForbidden) {
		t.Fatalf("StatusCurrent(unauthenticated) error = %v", err)
	}
}

func TestNeedsReauthorizationAfterDefinitionChange(t *testing.T) {
	registry, _, _ := newTestRegistry(t)
	bootstrapLinear(t, registry)
	member := userContext("user-a")
	first := setLinearToken(t, registry, member, "first-token", 0)
	statuses, err := registry.StatusCurrent(member, "linear")
	if err != nil || len(statuses) != 1 || !statuses[0].Configured || statuses[0].NeedsReauthorization {
		t.Fatalf("before change = %#v, %v", statuses, err)
	}
	if _, err = registry.Save(adminContext(), trackerconnector.SaveRequest{Connector: trackerconnector.Connector{ID: "linear", Name: "Linear", Provider: trackerconnector.ProviderLinear, BaseURL: "https://linear.example", APIBaseURL: "https://api.linear.app/graphql", Enabled: true}, ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	statuses, err = registry.StatusCurrent(member, "linear")
	if err != nil || len(statuses) != 1 || statuses[0].Configured || !statuses[0].NeedsReauthorization || statuses[0].Revision != first.Revision {
		t.Fatalf("after change = %#v, %v", statuses, err)
	}
	if _, err = registry.GetRemoteIssue(member, "linear", "https://linear.example/acme/issue/ENG-123"); !errors.Is(err, trackerconnector.ErrSecretUnavailable) {
		t.Fatalf("GetRemoteIssue after definition change error = %v", err)
	}
	if _, err = registry.SetCurrent(member, trackerconnector.SetCredentialRequest{ConnectorID: "linear", Token: "second-token", ExpectedRevision: first.Revision}); err != nil {
		t.Fatalf("reauthorize error = %v", err)
	}
	statuses, err = registry.StatusCurrent(member, "linear")
	if err != nil || len(statuses) != 1 || !statuses[0].Configured || statuses[0].NeedsReauthorization {
		t.Fatalf("after reauthorization = %#v, %v", statuses, err)
	}
}

func TestCredentialAADBindsUserConnectorRevisionAndDefinition(t *testing.T) {
	registry, _, keys := newTestRegistry(t)
	connector := trackerconnector.Connector{ID: "linear", Name: "Linear", Provider: trackerconnector.ProviderLinear, BaseURL: "https://linear.app", APIBaseURL: "https://api.linear.app/graphql", Enabled: true}
	ciphertext, wrapped, err := trackerconnector.EncryptBound(t.Context(), registry, connector, "user-a", "secret-token", 3)
	if err != nil {
		t.Fatal(err)
	}
	if secret, err := trackerconnector.DecryptBound(t.Context(), registry, connector, "user-a", 3, ciphertext, wrapped, keys.Version()); err != nil || secret != "secret-token" {
		t.Fatalf("decryptBound() = %q, %v", secret, err)
	}
	otherConnector := connector
	otherConnector.BaseURL = "https://linear.example"
	for _, test := range []struct {
		name       string
		userID     string
		connector  trackerconnector.Connector
		revision   uint64
		keyVersion string
	}{
		{"other user", "user-b", connector, 3, keys.Version()},
		{"other revision", "user-a", connector, 4, keys.Version()},
		{"other connector", "user-a", otherConnector, 3, keys.Version()},
		{"other key version", "user-a", connector, 3, "other-v1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := trackerconnector.DecryptBound(t.Context(), registry, test.connector, test.userID, test.revision, ciphertext, wrapped, test.keyVersion); !errors.Is(err, trackerconnector.ErrSecretUnavailable) {
				t.Fatalf("decryptBound() error = %v", err)
			}
		})
	}
	tampered := "A" + ciphertext[1:]
	if ciphertext[0] == 'A' {
		tampered = "B" + ciphertext[1:]
	}
	if _, err := trackerconnector.DecryptBound(t.Context(), registry, connector, "user-a", 3, tampered, wrapped, keys.Version()); !errors.Is(err, trackerconnector.ErrSecretUnavailable) {
		t.Fatalf("tampered ciphertext error = %v", err)
	}
}

func TestGetRemoteIssueUsesCurrentUserCredential(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost || request.URL.Path != "/graphql" {
			t.Errorf("request = %s %s", request.Method, request.URL.Path)
		}
		if request.Header.Get("Authorization") != "lin_api_key" {
			t.Errorf("Authorization = %q", request.Header.Get("Authorization"))
		}
		var payload trackerconnector.LinearGraphQLRequest
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil || payload.Variables["key"] != "ENG-123" {
			t.Errorf("body = %#v, %v", payload, err)
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"data":{"issue":{"identifier":"ENG-123","title":"Fix login","url":"https://linear.app/acme/issue/ENG-123/fix-login","description":"Body","state":{"name":"In Progress"},"team":{"key":"ENG"}}}}`))
	}))
	defer server.Close()
	registry, _, _ := newTestRegistry(t, trackerconnector.WithHTTPClient(server.Client()))
	if _, err := registry.Save(adminContext(), trackerconnector.SaveRequest{Connector: trackerconnector.Connector{ID: "linear-test", Name: "Linear", Provider: trackerconnector.ProviderLinear, BaseURL: server.URL, APIBaseURL: server.URL + "/graphql", Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	member := userContext("user-a")
	if _, err := registry.SetCurrent(member, trackerconnector.SetCredentialRequest{ConnectorID: "linear-test", Token: "lin_api_key"}); err != nil {
		t.Fatal(err)
	}
	issue, err := registry.GetRemoteIssue(member, "linear-test", server.URL+"/acme/issue/ENG-123/fix-login")
	if err != nil || issue.Key != "ENG-123" || issue.Title != "Fix login" || issue.State != "In Progress" || issue.Repository != "ENG" || issue.Provider != trackerconnector.ProviderLinear || issue.ConnectorID != "linear-test" || issue.Description != "Body" {
		t.Fatalf("GetRemoteIssue() = %#v, %v", issue, err)
	}
	if _, err = registry.GetRemoteIssue(userContext("user-b"), "linear-test", server.URL+"/acme/issue/ENG-123"); !errors.Is(err, trackerconnector.ErrSecretUnavailable) {
		t.Fatalf("other user error = %v", err)
	}
	if _, err = registry.GetRemoteIssue(member, "missing", server.URL+"/acme/issue/ENG-123"); !errors.Is(err, trackerconnector.ErrNotFound) {
		t.Fatalf("missing connector error = %v", err)
	}
}
