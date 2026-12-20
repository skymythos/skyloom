package enterpriseconnector_test

import (
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	enterpriseconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/enterpriseconnectortest"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
)

func TestConfiguredDocumentGrantRequestsReadOnlyDirectoryScopesWithoutExpandingLogin(t *testing.T) {
	expected := []string{"docs:document.content:read", "docx:document:readonly", "space:document:retrieve", "drive:drive.metadata:readonly", "wiki:space:retrieve", "wiki:node:retrieve", "wiki:node:read", "offline_access", "contact:user.base:readonly"}
	for _, id := range []string{"feishu", "lark"} {
		runtime, err := enterpriseconnector.RuntimeForConfig(enterpriseconnector.ProviderConfig{ID: id, AppID: "fixture-app", LoginEnabled: true, ContentEnabled: true, LoginCallbackURL: "https://fusion.test/callback"}, "fixture-secret", 1)
		if err != nil {
			t.Fatal(err)
		}
		for _, purpose := range []enterpriseconnector.Purpose{enterpriseconnector.PurposeContentGrant, enterpriseconnector.PurposeLogin} {
			raw, authorizeErr := runtime.ProviderForTest().AuthorizationURL(t.Context(), enterpriseconnector.AuthorizationRequest{Purpose: purpose, State: "state", Nonce: "nonce", CodeChallenge: "challenge", RedirectURI: "https://fusion.test/callback"})
			if authorizeErr != nil {
				t.Fatal(authorizeErr)
			}
			parsed, parseErr := url.Parse(raw)
			if parseErr != nil {
				t.Fatal(parseErr)
			}
			got := strings.Fields(parsed.Query().Get("scope"))
			want := expected
			if purpose == enterpriseconnector.PurposeLogin {
				want = []string{"contact:user.base:readonly"}
			}
			if !slices.Equal(got, want) {
				t.Fatalf("provider=%s purpose=%s scopes=%v", id, purpose, got)
			}
		}
	}
}

func TestConfiguredDocumentGrantDoesNotInventScopesForExistingAuthorization(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/open-apis/authen/v2/oauth/token" {
			t.Errorf("unexpected provider request %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"code":0,"access_token":"fixture-token","refresh_token":"fixture-refresh","expires_in":3600,"tenant_key":"tenant-1","scope":"docs:document.content:read offline_access"}`))
	}))
	defer server.Close()
	runtime, err := enterpriseconnector.RuntimeForConfig(enterpriseconnector.ProviderConfig{ID: "lark", AppID: "fixture-app", ContentEnabled: true, LoginCallbackURL: "https://fusion.test/callback"}, "fixture-secret", 1)
	if err != nil {
		t.Fatal(err)
	}
	adapter := runtime.ProviderForTest().(*enterpriseconnector.LarkAdapter)
	enterpriseconnector.LarkConfigPtr(adapter).APIBaseURL = server.URL
	enterpriseconnector.SetLarkClientForTest(adapter, server.Client())
	repository := enterpriseconnectortest.NewMemoryRepository()
	service, err := enterpriseconnector.New(enterpriseconnector.Config{Repository: repository, Providers: []enterpriseconnector.Provider{adapter}, Issuer: fakeIssuer{}, Importer: &fakeImporter{}, Cipher: testCipher{}, TenantVerifier: fakeTenantVerifier{}})
	if err != nil {
		t.Fatal(err)
	}
	owner := enterpriseconnector.Principal{SubjectID: "owner", WorkspaceIDs: []string{"ws"}}
	redirect, err := service.BeginContentGrant(t.Context(), owner, enterpriseconnector.BeginContentGrantRequest{Provider: "lark", WorkspaceID: "ws"})
	if err != nil {
		t.Fatal(err)
	}
	connection, err := service.FinishContentGrant(t.Context(), enterpriseconnector.OAuthCallback{State: stateFromURL(t, redirect.URL), Code: "fixture-code"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(connection.GrantedScopes, []string{"docs:document.content:read", "offline_access"}) {
		t.Fatalf("invented scopes=%v", connection.GrantedScopes)
	}
	loaded, _, err := repository.GetConnection(t.Context(), connection.ID)
	if err != nil || slices.Contains(loaded.GrantedScopes, "wiki:space:retrieve") {
		t.Fatalf("old grant changed=%#v %v", loaded, err)
	}
}
