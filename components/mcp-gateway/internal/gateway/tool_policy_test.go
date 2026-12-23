package gateway

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/mcp-gateway/internal/oauth"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func TestPersonalPolicyAllowsReselectionAndExplicitEmpty(t *testing.T) {
	s, _, calls := fixture(t)
	q := binding()
	q.Source.AllowedTools = nil
	catalog, err := s.ToolCatalog(t.Context(), q)
	if err != nil || len(catalog.Tools) != 2 || catalog.AllowedTools != nil {
		t.Fatal("initial catalog", catalog, err)
	}
	for _, selected := range [][]string{{"read"}, {}, {"write"}, {"read", "write"}} {
		policy, err := s.SaveToolPolicy(t.Context(), api.ToolPolicyRequest{Binding: q, AllowedTools: selected})
		if err != nil || !slices.Equal(policy.AllowedTools, selected) || policy.AllowedTools == nil {
			t.Fatal("save policy", policy, err)
		}
		listed, err := s.Discover(t.Context(), q)
		if err != nil || len(listed.Tools) != len(selected) {
			t.Fatal("runtime ignored personal selection", listed, err)
		}
		catalog, err = s.ToolCatalog(t.Context(), q)
		if err != nil || len(catalog.Tools) != 2 || !slices.Equal(catalog.AllowedTools, selected) {
			t.Fatal("catalog lost previously unchecked tools", catalog, err)
		}
		if len(selected) == 0 {
			if _, err := s.call(t.Context(), catalog.ConnectionID, "read", json.RawMessage(`{}`)); !errors.Is(err, ErrForbidden) {
				t.Fatal("empty policy allowed call", err)
			}
		}
	}
	if calls.Load() != 0 {
		t.Fatal("policy management executed a tool")
	}
}

func TestPersonalPolicyCannotWidenPublishedOrAdminScope(t *testing.T) {
	s, _, _ := fixture(t)
	q := binding()
	for _, names := range [][]string{nil, {"write"}, {"missing"}, {"read", "read"}, {"bad name"}} {
		if _, err := s.SaveToolPolicy(t.Context(), api.ToolPolicyRequest{Binding: q, AllowedTools: names}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted names=%v err=%v", names, err)
		}
	}
	p, err := s.Prepare(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.policy(t.Context(), api.PolicyRequest{ConnectionID: p.ConnectionID, Enabled: true, AllowedTools: []string{}}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.SaveToolPolicy(t.Context(), api.ToolPolicyRequest{Binding: q, AllowedTools: []string{"read"}}); !errors.Is(err, ErrInvalid) {
		t.Fatal("personal save widened admin policy", err)
	}
	if _, err = s.policy(t.Context(), api.PolicyRequest{ConnectionID: p.ConnectionID, Enabled: false}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.SaveToolPolicy(t.Context(), api.ToolPolicyRequest{Binding: q, AllowedTools: []string{}}); !errors.Is(err, ErrForbidden) {
		t.Fatal("disabled connection accepted policy", err)
	}
	c, _, err := s.load(t.Context(), p.ConnectionID)
	if err != nil || c.Enabled {
		t.Fatal("personal save restored admin-disabled connection", err)
	}
}

func TestPersonalPolicyRemainsIsolatedAcrossUsers(t *testing.T) {
	s, server, _ := fixture(t)
	q := binding()
	q.Source.AllowedTools = nil
	raw, _ := json.Marshal(api.ToolPolicyRequest{Binding: q, AllowedTools: []string{}})
	post(t, server.URL+"/v1/tool-policy", string(raw), "Bearer "+s.config.ManagementToken, 200)
	q.OwnerUserID = "bob"
	catalog, err := s.ToolCatalog(t.Context(), q)
	if err != nil || catalog.AllowedTools != nil || len(catalog.Tools) != 2 {
		t.Fatal("personal policy leaked across users", catalog, err)
	}
	raw, _ = json.Marshal(q)
	post(t, server.URL+"/v1/tool-catalog", string(raw), "Bearer "+s.config.ManagementToken, 200)
}

func TestPersonalSelectionSurvivesOAuthReauthorization(t *testing.T) {
	s, _, _ := fixture(t)
	s.config.Client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"access_token":"access","token_type":"Bearer"}`))}, nil
	})}
	s.oauth = oauth.New(s.config.Store, s.config.Client, s.checkURL)
	q := binding()
	q.Source = api.Source{Type: "openapi", URL: "http://api.test", Document: previewDocument, Auth: api.Authentication{Type: "oauth", OAuth: &api.OAuthConfig{ClientID: "client", AuthorizationURL: "https://auth.test/authorize", TokenURL: "https://auth.test/token"}}}
	p, err := s.Prepare(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	authorizeSSEFixture(t, s, p.ConnectionID)
	if _, err = s.SaveToolPolicy(t.Context(), api.ToolPolicyRequest{Binding: q, AllowedTools: []string{}}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.revokeOAuth(t.Context(), api.ConnectionRequest{ConnectionID: p.ConnectionID}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ToolCatalog(t.Context(), q); !errors.Is(err, ErrAuthorization) {
		t.Fatal("revoked authorization allowed discovery", err)
	}
	authorizeSSEFixture(t, s, p.ConnectionID)
	catalog, err := s.ToolCatalog(t.Context(), q)
	if err != nil || catalog.AllowedTools == nil || len(catalog.AllowedTools) != 0 || len(catalog.Tools) != 1 {
		t.Fatal("reauthorization reset personal selection", catalog, err)
	}
}
