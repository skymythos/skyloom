package oidcprovider

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	coreoidc "github.com/coreos/go-oidc/v3/oidc"
	"github.com/jackc/pgx/v5/pgxpool"
)

const testSecret = "oidc-test-client-secret-32-characters"
const testPassword = "ProtocolTestPassword123!"

type fixture struct {
	server     *httptest.Server
	provider   *Provider
	pool       *pgxpool.Pool
	config     Config
	identities *identity.Service
	repository *identitytest.MemoryRepository
	user       identity.User
	key        []byte
	client     *http.Client
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	repository := identitytest.NewMemoryRepository()
	identities := identity.NewService(repository)
	user, err := identities.Bootstrap(t.Context(), identity.BootstrapInput{Email: "admin@example.test", DisplayName: "Protocol Admin", Password: testPassword, OrganizationName: "Test", OrganizationSlug: "test"})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(nil)
	config := Config{Issuer: "https://" + server.Listener.Addr().String() + "/oidc", AllowHTTP: true, Clients: []Client{{ID: "maas", Secret: testSecret, Redirects: []string{"http://127.0.0.1:45839/callback"}}}}
	key := []byte(strings.Repeat("k", 32))
	provider, err := New(t.Context(), config, pool, identities, key)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{server: server, provider: provider, pool: pool, config: config, identities: identities, repository: repository, user: user, key: key}
	mux := http.NewServeMux()
	mux.Handle("/oidc/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { f.provider.ServeHTTP(w, r) }))
	mux.Handle("/auth/login", identity.NewSessionAuthenticator(identities).LoginHandler())
	server.Config.Handler = mux
	server.StartTLS()
	t.Cleanup(server.Close)
	jar, _ := cookiejar.New(nil)
	f.client = &http.Client{Transport: server.Client().Transport, Jar: jar, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return f
}

func (f *fixture) verifiedClaims(t *testing.T, tokens map[string]any) map[string]any {
	t.Helper()
	ctx := coreoidc.ClientContext(t.Context(), f.client)
	discovered, err := coreoidc.NewProvider(ctx, f.config.Issuer)
	if err != nil {
		t.Fatal(err)
	}
	token, err := discovered.Verifier(&coreoidc.Config{ClientID: "maas"}).Verify(ctx, tokens["id_token"].(string))
	if err != nil {
		t.Fatal(err)
	}
	var claims map[string]any
	if err = token.Claims(&claims); err != nil {
		t.Fatal(err)
	}
	return claims
}

func (f *fixture) login(t *testing.T) {
	t.Helper()
	response, err := f.client.Post(f.server.URL+"/auth/login", "application/json", strings.NewReader(`{"email":"admin@example.test","password":"`+testPassword+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("password login HTTP %d", response.StatusCode)
	}
}

func (f *fixture) authorization(t *testing.T, changes url.Values) string {
	t.Helper()
	query := url.Values{"client_id": {"maas"}, "redirect_uri": {f.config.Clients[0].Redirects[0]}, "response_type": {"code"}, "scope": {"openid profile email"}, "state": {"rp-state"}, "nonce": {"rp-nonce"}, "code_challenge": {digest(strings.Repeat("v", 43))}, "code_challenge_method": {"S256"}}
	maps.Copy(query, changes)
	response, err := f.client.Get(f.config.Issuer + "/authorize?" + query.Encode())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != 302 {
		var body any
		_ = json.NewDecoder(response.Body).Decode(&body)
		t.Fatalf("authorize HTTP %d: %v", response.StatusCode, body)
	}
	return response.Header.Get("Location")
}

type httpResult struct {
	StatusCode int
	Header     http.Header
}

func (f *fixture) get(t *testing.T, target string) httpResult {
	t.Helper()
	if strings.HasPrefix(target, "/") {
		target = f.server.URL + target
	}
	response, err := f.client.Get(target)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	return httpResult{StatusCode: response.StatusCode, Header: response.Header.Clone()}
}
func (f *fixture) code(t *testing.T) string {
	t.Helper()
	resume := f.authorization(t, nil)
	callback := f.get(t, resume).Header.Get("Location")
	response := f.get(t, callback)
	redirect, err := url.Parse(response.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	code := redirect.Query().Get("code")
	if code == "" {
		t.Fatalf("missing code: %s", redirect)
	}
	return code
}
func (f *fixture) exchange(t *testing.T, code, verifier string) (httpResult, map[string]any) {
	t.Helper()
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {f.config.Clients[0].Redirects[0]}, "code_verifier": {verifier}}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, f.config.Issuer+"/oauth/token", strings.NewReader(form.Encode()))
	req.SetBasicAuth("maas", testSecret)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := f.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	var payload map[string]any
	if err = json.NewDecoder(response.Body).Decode(&payload); err != nil {
		t.Fatal(err)
	}
	return httpResult{StatusCode: response.StatusCode, Header: response.Header.Clone()}, payload
}
