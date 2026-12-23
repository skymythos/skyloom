package enterpriseconnector_test

import (
	"context"
	"encoding/json"
	"errors"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	enterpriseconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/enterpriseconnectortest"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeTenantVerifier answers from a credential table. Unknown credentials are
// rejected; a nil table simulates an unreachable provider.
type fakeTenantVerifier struct {
	accept map[string]enterpriseconnector.VerifiedTenant
	err    error
	calls  *int
}

func (v fakeTenantVerifier) VerifyTenant(_ context.Context, region enterpriseconnector.ProviderRegion, appID, secret string) (enterpriseconnector.VerifiedTenant, error) {
	if v.calls != nil {
		*v.calls++
	}
	if v.err != nil {
		return enterpriseconnector.VerifiedTenant{}, v.err
	}
	if v.accept == nil {
		return enterpriseconnector.VerifiedTenant{TenantKey: "tenant-" + appID, TenantName: "Tenant " + appID + " " + string(region)}, nil
	}
	tenant, ok := v.accept[appID+"\n"+secret]
	if !ok {
		return enterpriseconnector.VerifiedTenant{}, enterpriseconnector.ErrCredentialsRejected
	}
	return tenant, nil
}

func newVerifyingService(t *testing.T, verifier enterpriseconnector.TenantVerifier, observer enterpriseconnector.ProviderConfigObserver) (enterpriseconnector.Service, *enterpriseconnectortest.MemoryRepository) {
	t.Helper()
	repository := enterpriseconnectortest.NewMemoryRepository()
	service, err := enterpriseconnector.New(enterpriseconnector.Config{Repository: repository, Issuer: fakeIssuer{}, Importer: &fakeImporter{}, Cipher: testCipher{}, TenantVerifier: verifier, ConfigObserver: observer})
	if err != nil {
		t.Fatal(err)
	}
	return service, repository
}

func TestVerifyProviderCredentialsClassifiesOutcomes(t *testing.T) {
	t.Parallel()
	admin := enterpriseconnector.Principal{SubjectID: "admin", SystemAdmin: true}
	verifier := fakeTenantVerifier{accept: map[string]enterpriseconnector.VerifiedTenant{"cli_a\nsecret-a": {TenantKey: "tk_a", TenantName: "Acme"}}}
	service, _ := newVerifyingService(t, verifier, nil)
	request := enterpriseconnector.VerifyProviderCredentialsRequest{Provider: "feishu", Region: enterpriseconnector.ProviderRegionFeishu, AppID: "cli_a", AppSecret: new("secret-a")}
	if _, err := service.VerifyProviderCredentials(t.Context(), enterpriseconnector.Principal{SubjectID: "member"}, request); !errors.Is(err, enterpriseconnector.ErrForbidden) {
		t.Fatalf("member error=%v", err)
	}
	tenant, err := service.VerifyProviderCredentials(t.Context(), admin, request)
	if err != nil || tenant.TenantKey != "tk_a" || tenant.TenantName != "Acme" {
		t.Fatalf("tenant=%#v err=%v", tenant, err)
	}
	wrong := request
	wrong.AppSecret = new("wrong")
	if _, err = service.VerifyProviderCredentials(t.Context(), admin, wrong); !errors.Is(err, enterpriseconnector.ErrCredentialsRejected) {
		t.Fatalf("wrong secret error=%v", err)
	}
	for name, bad := range map[string]enterpriseconnector.VerifyProviderCredentialsRequest{
		"slack":        {Provider: "slack", Region: enterpriseconnector.ProviderRegionGlobal, AppID: "x", AppSecret: new("s")},
		"wrong region": {Provider: "feishu", Region: enterpriseconnector.ProviderRegionLark, AppID: "x", AppSecret: new("s")},
		"empty app":    {Provider: "lark", Region: enterpriseconnector.ProviderRegionLark, AppID: " ", AppSecret: new("s")},
		"blank secret": {Provider: "lark", Region: enterpriseconnector.ProviderRegionLark, AppID: "x", AppSecret: new(" ")},
	} {
		if _, err = service.VerifyProviderCredentials(t.Context(), admin, bad); !errors.Is(err, enterpriseconnector.ErrInvalid) {
			t.Fatalf("%s error=%v", name, err)
		}
	}
	// No stored secret yet: omitting the secret cannot verify anything.
	if _, err = service.VerifyProviderCredentials(t.Context(), admin, enterpriseconnector.VerifyProviderCredentialsRequest{Provider: "feishu", Region: enterpriseconnector.ProviderRegionFeishu, AppID: "cli_a"}); !errors.Is(err, enterpriseconnector.ErrSecretUnavailable) {
		t.Fatalf("missing secret error=%v", err)
	}
	unavailable, _ := newVerifyingService(t, fakeTenantVerifier{err: errors.New("dial tcp: i/o timeout")}, nil)
	if _, err = unavailable.VerifyProviderCredentials(t.Context(), admin, request); !errors.Is(err, enterpriseconnector.ErrProviderUnavailable) {
		t.Fatalf("network error=%v", err)
	}
}

func TestSaveProviderConfigStoresDiscoveredTenantAndRejectsBadCredentials(t *testing.T) {
	t.Parallel()
	admin := enterpriseconnector.Principal{SubjectID: "admin", SystemAdmin: true}
	calls := 0
	verifier := fakeTenantVerifier{accept: map[string]enterpriseconnector.VerifiedTenant{"cli_a\nsecret-a": {TenantKey: "tk_a", TenantName: "Acme"}, "cli_b\nsecret-a": {TenantKey: "tk_b", TenantName: "Beta"}}, calls: &calls}
	var observed []enterpriseconnector.ProviderConfig
	var mu sync.Mutex
	service, _ := newVerifyingService(t, verifier, enterpriseconnector.ProviderConfigObserverFunc(func(value enterpriseconnector.ProviderConfig) {
		mu.Lock()
		observed = append(observed, value)
		mu.Unlock()
	}))
	base := enterpriseconnector.ProviderConfig{ID: "feishu", Name: "飞书", Region: enterpriseconnector.ProviderRegionFeishu, AppID: "cli_a", ExternalTenantID: "client-supplied", PublicBaseURL: "https://fusion.example", LoginEnabled: true}
	if _, err := service.SaveProviderConfig(t.Context(), admin, enterpriseconnector.SaveProviderConfigRequest{Config: base, AppSecret: new("wrong")}); !errors.Is(err, enterpriseconnector.ErrCredentialsRejected) {
		t.Fatalf("wrong secret save error=%v", err)
	}
	saved, err := service.SaveProviderConfig(t.Context(), admin, enterpriseconnector.SaveProviderConfigRequest{Config: base, AppSecret: new("secret-a")})
	if err != nil || saved.ExternalTenantID != "tk_a" || saved.Revision != 1 {
		t.Fatalf("saved=%#v err=%v", saved, err)
	}
	if calls != 2 {
		t.Fatalf("verification calls=%d", calls)
	}
	// A policy toggle without a new secret keeps the stored tenant and does
	// not call the provider; the client-supplied tenant is ignored.
	toggled := base
	toggled.ExternalTenantID, toggled.ContentEnabled = "tampered", true
	saved, err = service.SaveProviderConfig(t.Context(), admin, enterpriseconnector.SaveProviderConfigRequest{Config: toggled, ExpectedRevision: saved.Revision})
	if err != nil || saved.ExternalTenantID != "tk_a" || !saved.ContentEnabled || calls != 2 {
		t.Fatalf("toggle saved=%#v err=%v calls=%d", saved, err, calls)
	}
	// Changing the App ID re-verifies with the stored secret and rebinds.
	moved := toggled
	moved.AppID = "cli_b"
	saved, err = service.SaveProviderConfig(t.Context(), admin, enterpriseconnector.SaveProviderConfigRequest{Config: moved, ExpectedRevision: saved.Revision})
	if err != nil || saved.ExternalTenantID != "tk_b" || calls != 3 {
		t.Fatalf("moved saved=%#v err=%v calls=%d", saved, err, calls)
	}
	// Re-verification through the command reuses the stored secret.
	tenant, err := service.VerifyProviderCredentials(t.Context(), admin, enterpriseconnector.VerifyProviderCredentialsRequest{Provider: "feishu", Region: enterpriseconnector.ProviderRegionFeishu, AppID: "cli_b", ExpectedRevision: saved.Revision})
	if err != nil || tenant.TenantKey != "tk_b" {
		t.Fatalf("re-verify tenant=%#v err=%v", tenant, err)
	}
	if _, err = service.VerifyProviderCredentials(t.Context(), admin, enterpriseconnector.VerifyProviderCredentialsRequest{Provider: "feishu", Region: enterpriseconnector.ProviderRegionFeishu, AppID: "cli_b", ExpectedRevision: saved.Revision - 1}); !errors.Is(err, enterpriseconnector.ErrRevisionConflict) {
		t.Fatalf("stale revision error=%v", err)
	}
	if _, err = service.VerifyProviderCredentials(t.Context(), admin, enterpriseconnector.VerifyProviderCredentialsRequest{Provider: "feishu", Region: enterpriseconnector.ProviderRegionFeishu, AppID: "cli_other", ExpectedRevision: saved.Revision}); !errors.Is(err, enterpriseconnector.ErrSecretUnavailable) {
		t.Fatalf("other app with stored secret error=%v", err)
	}
	// A disabled config without any secret keeps no tenant.
	blank, err := service.SaveProviderConfig(t.Context(), admin, enterpriseconnector.SaveProviderConfigRequest{Config: enterpriseconnector.ProviderConfig{ID: "lark", Name: "Lark", Region: enterpriseconnector.ProviderRegionLark, AppID: "cli_x", ExternalTenantID: "guess", PublicBaseURL: "https://fusion.example"}})
	if err != nil || blank.ExternalTenantID != "" {
		t.Fatalf("blank=%#v err=%v", blank, err)
	}
	// Slack keeps the administrator-entered Workspace ID.
	slack, err := service.SaveProviderConfig(t.Context(), admin, enterpriseconnector.SaveProviderConfigRequest{Config: enterpriseconnector.ProviderConfig{ID: "slack", Name: "Slack", Region: enterpriseconnector.ProviderRegionGlobal, AppID: "1.2", ExternalTenantID: "T0123", PublicBaseURL: "https://fusion.example", LoginEnabled: true}, AppSecret: new("slack-secret")})
	if err != nil || slack.ExternalTenantID != "T0123" || calls != 4 {
		t.Fatalf("slack=%#v err=%v calls=%d", slack, err, calls)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(observed) != 5 || observed[0].ID != "feishu" || observed[4].ID != "slack" {
		t.Fatalf("observed=%d", len(observed))
	}
}

func TestMessageEnabledRequiresSecretAndSingleChannelPerOrganization(t *testing.T) {
	t.Parallel()
	admin := enterpriseconnector.Principal{SubjectID: "admin", SystemAdmin: true}
	service, _ := newVerifyingService(t, fakeTenantVerifier{}, nil)
	feishu := enterpriseconnector.ProviderConfig{ID: "feishu", Name: "飞书", Region: enterpriseconnector.ProviderRegionFeishu, AppID: "cli_a", PublicBaseURL: "https://fusion.example", MessageEnabled: true}
	if _, err := service.SaveProviderConfig(t.Context(), admin, enterpriseconnector.SaveProviderConfigRequest{Config: feishu}); !errors.Is(err, enterpriseconnector.ErrSecretUnavailable) {
		t.Fatalf("message without secret error=%v", err)
	}
	saved, err := service.SaveProviderConfig(t.Context(), admin, enterpriseconnector.SaveProviderConfigRequest{Config: feishu, AppSecret: new("secret-a")})
	if err != nil || !saved.MessageEnabled || saved.ExternalTenantID != "tenant-cli_a" || saved.LoginEnabled {
		t.Fatalf("saved=%#v err=%v", saved, err)
	}
	channel, err := service.ResolveMessageChannel(t.Context(), "")
	if err != nil || !channel.MessageEnabled || channel.ID != "feishu" || channel.AppSecret != "secret-a" || channel.ExternalTenantID != "tenant-cli_a" || channel.Revision != 1 {
		t.Fatalf("channel=%#v err=%v", channel, err)
	}
	if encoded, _ := json.Marshal(channel); strings.Contains(string(encoded), "secret-a") {
		t.Fatalf("secret serialized: %s", encoded)
	}
	lark := enterpriseconnector.ProviderConfig{ID: "lark", Name: "Lark", Region: enterpriseconnector.ProviderRegionLark, AppID: "cli_b", PublicBaseURL: "https://fusion.example", MessageEnabled: true}
	if _, err = service.SaveProviderConfig(t.Context(), admin, enterpriseconnector.SaveProviderConfigRequest{Config: lark, AppSecret: new("secret-b")}); !errors.Is(err, enterpriseconnector.ErrRevisionConflict) {
		t.Fatalf("second message channel error=%v", err)
	}
	if _, err = service.SaveProviderConfig(t.Context(), admin, enterpriseconnector.SaveProviderConfigRequest{Config: enterpriseconnector.ProviderConfig{ID: "slack", Name: "Slack", Region: enterpriseconnector.ProviderRegionGlobal, AppID: "1", ExternalTenantID: "T1", PublicBaseURL: "https://fusion.example", MessageEnabled: true}, AppSecret: new("s")}); !errors.Is(err, enterpriseconnector.ErrInvalid) {
		t.Fatalf("slack message channel error=%v", err)
	}
	feishu.MessageEnabled = false
	if _, err = service.SaveProviderConfig(t.Context(), admin, enterpriseconnector.SaveProviderConfigRequest{Config: feishu, ExpectedRevision: saved.Revision}); err != nil {
		t.Fatal(err)
	}
	channel, err = service.ResolveMessageChannel(t.Context(), "")
	if err != nil || channel.MessageEnabled || channel.AppSecret != "" {
		t.Fatalf("disabled channel=%#v err=%v", channel, err)
	}
}

func TestBootstrapDiscoversTenantAndReportsFailuresWithoutCreating(t *testing.T) {
	t.Parallel()
	verifier := fakeTenantVerifier{accept: map[string]enterpriseconnector.VerifiedTenant{"env-app\nenv-secret": {TenantKey: "tk_env", TenantName: "Env"}}}
	service, repository := newVerifyingService(t, verifier, nil)
	request := enterpriseconnector.BootstrapProviderConfigRequest{Config: enterpriseconnector.ProviderConfig{ID: "feishu", Name: "飞书", Region: enterpriseconnector.ProviderRegionFeishu, AppID: "env-app", PublicBaseURL: "https://env.example", LoginEnabled: true, ContentEnabled: true, MessageEnabled: true}, AppSecret: "bad-secret", UpdatedBy: "environment"}
	if _, created, err := service.BootstrapProviderConfig(t.Context(), request); created || !errors.Is(err, enterpriseconnector.ErrCredentialsRejected) {
		t.Fatalf("bad secret created=%v err=%v", created, err)
	}
	if _, err := repository.GetProviderConfig(t.Context(), enterpriseconnector.DefaultOrganizationID, "feishu"); !errors.Is(err, enterpriseconnector.ErrNotFound) {
		t.Fatalf("config created despite failure: %v", err)
	}
	request.AppSecret = "env-secret"
	request.Config.ExternalTenantID = "stale-tenant"
	if _, created, err := service.BootstrapProviderConfig(t.Context(), request); created || !errors.Is(err, enterpriseconnector.ErrCredentialsRejected) {
		t.Fatalf("mismatched tenant created=%v err=%v", created, err)
	}
	request.Config.ExternalTenantID = ""
	stored, created, err := service.BootstrapProviderConfig(t.Context(), request)
	if err != nil || !created || stored.ExternalTenantID != "tk_env" || !stored.MessageEnabled || stored.Revision != 1 {
		t.Fatalf("stored=%#v created=%v err=%v", stored, created, err)
	}
	channel, err := service.ResolveMessageChannel(t.Context(), enterpriseconnector.DefaultOrganizationID)
	if err != nil || channel.ExternalTenantID != "tk_env" || channel.AppSecret != "env-secret" {
		t.Fatalf("channel=%#v err=%v", channel, err)
	}
}

func TestOfficialTenantVerifierUsesTokenAndTenantQuery(t *testing.T) {
	t.Parallel()
	type response struct {
		status int
		body   string
	}
	newServer := func(token response, tenant response) *httptest.Server {
		mux := http.NewServeMux()
		mux.HandleFunc("POST /open-apis/auth/v3/tenant_access_token/internal", func(w http.ResponseWriter, r *http.Request) {
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["app_id"] != "cli_a" || body["app_secret"] != "secret-a" {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"code":10003,"msg":"invalid app_id or app_secret"}`))
				return
			}
			w.WriteHeader(token.status)
			_, _ = w.Write([]byte(token.body))
		})
		mux.HandleFunc("GET /open-apis/tenant/v2/tenant/query", func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer t-abc" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.WriteHeader(tenant.status)
			_, _ = w.Write([]byte(tenant.body))
		})
		mux.HandleFunc("/redirect", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/open-apis/tenant/v2/tenant/query", http.StatusFound)
		})
		return httptest.NewServer(mux)
	}
	ok := newServer(response{200, `{"code":0,"tenant_access_token":"t-abc","expire":7200}`}, response{200, `{"code":0,"data":{"tenant":{"name":"Acme Ltd","tenant_key":"2ed263bf32cf1651"}}}`})
	t.Cleanup(ok.Close)
	verifier := enterpriseconnector.NewOfficialTenantVerifierForTest(ok.Client())
	verifier.ClientForTest().CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	tenant, err := verifier.VerifyForTest(t.Context(), ok.URL, "cli_a", "secret-a")
	if err != nil || tenant.TenantKey != "2ed263bf32cf1651" || tenant.TenantName != "Acme Ltd" {
		t.Fatalf("tenant=%#v err=%v", tenant, err)
	}
	if _, err = verifier.VerifyForTest(t.Context(), ok.URL, "cli_a", "nope"); !errors.Is(err, enterpriseconnector.ErrCredentialsRejected) {
		t.Fatalf("invalid credentials error=%v", err)
	}
	if _, err = verifier.VerifyTenant(t.Context(), enterpriseconnector.ProviderRegionGlobal, "cli_a", "secret-a"); !errors.Is(err, enterpriseconnector.ErrInvalid) {
		t.Fatalf("global region error=%v", err)
	}
	unauthorized := newServer(response{401, `{}`}, response{200, `{}`})
	t.Cleanup(unauthorized.Close)
	if _, err = (enterpriseconnector.NewOfficialTenantVerifierForTest(unauthorized.Client())).VerifyForTest(t.Context(), unauthorized.URL, "cli_a", "secret-a"); !errors.Is(err, enterpriseconnector.ErrCredentialsRejected) {
		t.Fatalf("401 error=%v", err)
	}
	failing := newServer(response{200, `{"code":0,"tenant_access_token":"t-abc"}`}, response{502, `upstream`})
	t.Cleanup(failing.Close)
	if _, err = (enterpriseconnector.NewOfficialTenantVerifierForTest(failing.Client())).VerifyForTest(t.Context(), failing.URL, "cli_a", "secret-a"); !errors.Is(err, enterpriseconnector.ErrProviderUnavailable) {
		t.Fatalf("502 error=%v", err)
	}
	// Feishu answers HTTP 400 with code 99991672 when the application has not
	// been granted tenant:tenant:readonly; the credentials themselves are fine.
	scope := newServer(response{200, `{"code":0,"tenant_access_token":"t-abc"}`}, response{400, `{"code":99991672,"msg":"Access denied. One of the following scopes is required: [tenant:tenant:readonly]"}`})
	t.Cleanup(scope.Close)
	if _, err = (enterpriseconnector.NewOfficialTenantVerifierForTest(scope.Client())).VerifyForTest(t.Context(), scope.URL, "cli_a", "secret-a"); !errors.Is(err, enterpriseconnector.ErrScopeMissing) {
		t.Fatalf("scope error=%v", err)
	}
	garbage := newServer(response{200, `{"code":0,"tenant_access_token":"t-abc"}`}, response{200, `not json`})
	t.Cleanup(garbage.Close)
	if _, err = (enterpriseconnector.NewOfficialTenantVerifierForTest(garbage.Client())).VerifyForTest(t.Context(), garbage.URL, "cli_a", "secret-a"); !errors.Is(err, enterpriseconnector.ErrProviderUnavailable) {
		t.Fatalf("garbage error=%v", err)
	}
	down := newServer(response{200, `{}`}, response{200, `{}`})
	down.Close()
	if _, err = (enterpriseconnector.NewOfficialTenantVerifierForTest(&http.Client{})).VerifyForTest(t.Context(), down.URL, "cli_a", "secret-a"); !errors.Is(err, enterpriseconnector.ErrProviderUnavailable) {
		t.Fatalf("connection refused error=%v", err)
	}
}

func TestProviderAPIOriginHonorsOpenBaseURLOverride(t *testing.T) {
	cases := []struct {
		name       string
		override   string
		region     enterpriseconnector.ProviderRegion
		wantOrigin string
		wantOK     bool
	}{
		{"feishu default", "", enterpriseconnector.ProviderRegionFeishu, "https://open.feishu.cn", true},
		{"lark default", "", enterpriseconnector.ProviderRegionLark, "https://open.larksuite.com", true},
		{"blank override is ignored", "  ", enterpriseconnector.ProviderRegionFeishu, "https://open.feishu.cn", true},
		{"feishu override", "http://fake-lark:8080/", enterpriseconnector.ProviderRegionFeishu, "http://fake-lark:8080", true},
		{"lark override", "http://fake-lark:8080", enterpriseconnector.ProviderRegionLark, "http://fake-lark:8080", true},
		{"global region stays invalid", "http://fake-lark:8080", enterpriseconnector.ProviderRegionGlobal, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(enterpriseconnector.OpenBaseURLEnv, tc.override)
			origin, ok := enterpriseconnector.ProviderAPIOrigin(tc.region)
			if origin != tc.wantOrigin || ok != tc.wantOK {
				t.Fatalf("origin=%q ok=%v, want %q %v", origin, ok, tc.wantOrigin, tc.wantOK)
			}
		})
	}
}
