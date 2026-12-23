package enterpriseconnector_test

import (
	"errors"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLarkAdapterExchangesAndFetchesMarkdown(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/open-apis/authen/v2/oauth/token":
			body, _ := io.ReadAll(request.Body)
			if !strings.Contains(string(body), "code_verifier") || !strings.Contains(string(body), `"client_id":"app"`) || !strings.Contains(string(body), `"redirect_uri":"https://fusion.test/login-callback"`) || strings.Contains(string(body), `"app_secret"`) {
				t.Errorf("OAuth request = %s", body)
			}
			writer.Header().Set("Content-Type", "application/json")
			_, _ = writer.Write([]byte(`{"code":0,"access_token":"u-token","refresh_token":"refresh","expires_in":3600,"scope":"docs:document.content:read"}`))
		case "/open-apis/authen/v1/user_info":
			if request.Header.Get("Authorization") != "Bearer u-token" {
				t.Errorf("authorization = %q", request.Header.Get("Authorization"))
			}
			_, _ = writer.Write([]byte(`{"code":0,"data":{"open_id":"ou_1","union_id":"on_1","email":"a@example.test","name":"A","tenant_key":"tenant"}}`))
		case "/open-apis/docs/v1/content":
			if request.URL.Query().Get("doc_token") != "abc123" || request.URL.Query().Get("content_type") != "markdown" {
				t.Errorf("query = %s", request.URL.RawQuery)
			}
			_, _ = writer.Write([]byte(`{"code":0,"data":{"content":"# PRD\n","revision_id":"r2"}}`))
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()
	adapter, err := enterpriseconnector.NewLarkAdapter(enterpriseconnector.LarkConfig{AppID: "app", AppSecret: "secret", APIBaseURL: server.URL, AuthorizationURL: server.URL + "/authorize", RedirectURL: "https://fusion.test/login-callback", LoginScopes: []string{"contact:user.base:readonly"}, ContentScopes: []string{"docs:document.content:read"}})
	if err != nil {
		t.Fatal(err)
	}
	authorize, err := adapter.AuthorizationURL(t.Context(), enterpriseconnector.AuthorizationRequest{Purpose: enterpriseconnector.PurposeLogin, State: "state", Nonce: "nonce", CodeChallenge: "challenge", RedirectURI: "https://fusion.test/login-callback"})
	if err != nil || !strings.Contains(authorize, "client_id=app") || strings.Contains(authorize, "app_id=") {
		t.Fatalf("authorization URL = %q error=%v", authorize, err)
	}
	identity, err := adapter.ExchangeLogin(t.Context(), "code", "verifier", "nonce")
	if err != nil {
		t.Fatal(err)
	}
	if identity.Subject != "ou_1" || identity.UnionID != "on_1" || identity.Provider != "lark" || identity.ExternalTenantID != "tenant" {
		t.Fatalf("identity = %#v", identity)
	}
	grant, err := adapter.ExchangeContentGrant(t.Context(), "code", "verifier")
	if err != nil {
		t.Fatal(err)
	}
	if grant.TenantID != "tenant" {
		t.Fatalf("grant tenant = %q", grant.TenantID)
	}
	document, err := adapter.FetchDocument(t.Context(), grant, "https://tenant.feishu.cn/docx/abc123")
	if err != nil {
		t.Fatal(err)
	}
	if document.Markdown != "# PRD\n" || document.Ref.ExternalRevision != "r2" {
		t.Fatalf("document = %#v", document)
	}
}

func TestLarkReadGrantAlwaysVerifiesSubjectEvenWithTokenTenant(t *testing.T) {
	userinfoCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/open-apis/authen/v2/oauth/token":
			_, _ = io.WriteString(w, `{"code":0,"access_token":"u-token","refresh_token":"refresh","expires_in":3600,"scope":"search:message","tenant_key":"tenant-a"}`)
		case "/open-apis/authen/v1/user_info":
			userinfoCalls++
			_, _ = io.WriteString(w, `{"code":0,"data":{"open_id":"ou_1","tenant_key":"tenant-a"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	adapter, err := enterpriseconnector.NewLarkAdapter(enterpriseconnector.LarkConfig{AppID: "app", AppSecret: "secret", APIBaseURL: server.URL, RedirectURL: "https://fusion.test/login", RequireContentSubject: true})
	if err != nil {
		t.Fatal(err)
	}
	grant, err := adapter.ExchangeContentGrant(t.Context(), "code", "verifier")
	if err != nil || grant.Subject != "ou_1" || grant.TenantID != "tenant-a" || userinfoCalls != 1 {
		t.Fatalf("grant=%#v userinfo=%d err=%v", grant, userinfoCalls, err)
	}
}

func TestLarkDocumentRefRejectsUntrustedHost(t *testing.T) {
	t.Parallel()
	if _, _, err := enterpriseconnector.LarkDocumentRef("https://attacker.example/docx/abc123"); !errors.Is(err, enterpriseconnector.ErrInvalid) {
		t.Fatalf("error = %v", err)
	}
}

func TestLarkAdapterCanRepresentTheIndependentFeishuProvider(t *testing.T) {
	t.Parallel()
	adapter, err := enterpriseconnector.NewLarkAdapter(enterpriseconnector.LarkConfig{ProviderID: "feishu", AppID: "app", AppSecret: "secret", RedirectURL: "https://fusion.test/auth/enterprise/feishu/callback"})
	if err != nil {
		t.Fatal(err)
	}
	if adapter.ID() != "feishu" {
		t.Fatalf("provider ID = %q", adapter.ID())
	}
}

// TestLarkLoginProfileEmail 验证真实 OAuth 资料合同：飞书可仅返回企业邮箱，
// 但两种邮箱都缺失时仍保留空资料，由 IAM 拒绝首次开户。
func TestLarkLoginProfileEmail(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, profile, wantEmail string }{
		{"contact_email", `"email":"contact@example.test"`, "contact@example.test"},
		{"enterprise_email_only", `"enterprise_email":"work@example.test"`, "work@example.test"},
		{"empty_contact_email", `"email":"", "enterprise_email":"work@example.test"`, "work@example.test"},
		{"blank_contact_email", `"email":"  ", "enterprise_email":" work@example.test "`, "work@example.test"},
		{"prefer_contact_email", `"email":" contact@example.test ", "enterprise_email":"work@example.test"`, "contact@example.test"},
		{"no_email", `"email":"", "enterprise_email":""`, ""},
	}
	for _, provider := range []string{"feishu", "lark"} {
		for _, tc := range cases {
			t.Run(provider+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					switch r.URL.Path {
					case "/open-apis/authen/v2/oauth/token":
						_, _ = io.WriteString(w, `{"code":0,"access_token":"test-token","scope":"contact:user.base:readonly contact:user.email:readonly"}`)
					case "/open-apis/authen/v1/user_info":
						if r.Header.Get("Authorization") != "Bearer test-token" {
							t.Error("missing user access token")
						}
						_, _ = io.WriteString(w, `{"code":0,"data":{"open_id":"ou_test","tenant_key":"test-tenant","name":"Test User",`+tc.profile+`}}`)
					default:
						http.NotFound(w, r)
					}
				}))
				defer server.Close()
				adapter, err := enterpriseconnector.NewLarkAdapter(enterpriseconnector.LarkConfig{ProviderID: provider, AppID: "test-app", AppSecret: "test-secret", APIBaseURL: server.URL, RedirectURL: "https://fusion.test/login"})
				if err != nil {
					t.Fatal(err)
				}
				identity, err := adapter.ExchangeLogin(t.Context(), "test-code", "test-verifier", "test-nonce")
				if err != nil {
					t.Fatal(err)
				}
				if identity.Email != tc.wantEmail {
					t.Fatalf("email = %q, want %q", identity.Email, tc.wantEmail)
				}
				if identity.Provider != provider || identity.Subject != "ou_test" || identity.ExternalTenantID != "test-tenant" || identity.DisplayName != "Test User" {
					t.Fatalf("identity mapping changed: %#v", identity)
				}
			})
		}
	}
}
