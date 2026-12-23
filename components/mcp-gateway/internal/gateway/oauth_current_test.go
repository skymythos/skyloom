package gateway

import (
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func TestOAuthCurrentSavedSourcesReuseGrantAndKeepPersonalIsolation(t *testing.T) {
	s, request, probe := oauthReuseFixture(t)
	assertCurrentOAuthReuse(t, s, request, probe)
}

func TestPostgresOAuthCurrentSavedSourcesReuseGrantAndKeepPersonalIsolation(t *testing.T) {
	fixture := newPostgresOAuthFixture(t)
	assertCurrentOAuthReuse(t, fixture.first, fixture.binding, fixture.probe)
}

func assertCurrentOAuthReuse(t *testing.T, s *Service, request api.BindingRequest, probe *oauthReuseProbe) {
	t.Helper()
	request.Version = "current"
	first := prepareOAuthVersion(t, s, request)
	authorizeOAuthReuse(t, s, first.ConnectionID, "first")

	request.Source.AllowedTools = []string{"hello"}
	second := prepareOAuthVersion(t, s, request)
	if second.AuthStatus != "authorized" || first.ConnectionID == second.ConnectionID || s.verify(second.ConnectionID, first.Headers["Authorization"]) {
		t.Fatalf("saved current source lost compatible grant or source isolation: %#v", second)
	}
	request.OwnerUserID = "other-user"
	other := prepareOAuthVersion(t, s, request)
	if other.AuthStatus != "authorization_required" {
		t.Fatalf("current alias shared another user's grant: %#v", other)
	}
	if probe.tokens.Load() != 1 {
		t.Fatalf("saved current source unexpectedly reauthorized: %d", probe.tokens.Load())
	}
	if _, err := s.revokeOAuth(t.Context(), api.ConnectionRequest{ConnectionID: second.ConnectionID}); err != nil {
		t.Fatal(err)
	}
	connection, _, err := s.load(t.Context(), first.ConnectionID)
	if err != nil {
		t.Fatal(err)
	}
	status, err := s.authStatus(t.Context(), first.ConnectionID, connection.Binding)
	if err != nil || status != "revoked" {
		t.Fatalf("old current definition bypassed shared revocation: %s, %v", status, err)
	}
}

func TestOAuthCurrentSourceChangesRequireCompatibleAuthorization(t *testing.T) {
	for _, field := range []string{"resource", "client", "scopes"} {
		t.Run(field, func(t *testing.T) {
			s, request, _ := oauthReuseFixture(t)
			request.Version = "current"
			first := prepareOAuthVersion(t, s, request)
			authorizeOAuthReuse(t, s, first.ConnectionID, "first")
			switch field {
			case "resource":
				request.Source.URL = "http://other.test"
			case "client":
				request.Source.Auth.OAuth.ClientID = "other-client"
			case "scopes":
				request.Source.Auth.OAuth.Scopes = []string{"write"}
			}
			changed := prepareOAuthVersion(t, s, request)
			if changed.AuthStatus != "authorization_required" {
				t.Fatalf("changed %s reused incompatible current authorization: %#v", field, changed)
			}
		})
	}
}
