package application

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	enterpriseconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/enterpriseconnectortest"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/enterprisebridge"
)

func TestIdentityLinkHTTPFlowAndSecurityGuards(t *testing.T) {
	t.Parallel()
	idRepo := identitytest.NewMemoryRepository()
	idSvc := identity.NewService(idRepo)
	admin, err := idSvc.Bootstrap(t.Context(), identity.BootstrapInput{
		Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple",
		OrganizationName: "Acme", OrganizationSlug: "acme",
	})
	if err != nil {
		t.Fatal(err)
	}
	adminPrincipal, err := idSvc.ResolveActivePrincipal(t.Context(), admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	memberPass := base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))
	if _, err := idSvc.CreatePlatformAccount(t.Context(), adminPrincipal, "member@example.com", "Member", identity.PlatformRoleMember, memberPass); err != nil {
		t.Fatal(err)
	}

	adminLogin, err := idSvc.Login(t.Context(), admin.Email, "correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	memberLogin, err := idSvc.Login(t.Context(), "member@example.com", memberPass)
	if err != nil {
		t.Fatal(err)
	}

	idpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/open-apis/authen/v2/oauth/token":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0, "access_token": "uat-1", "expires_in": 3600, "tenant_key": "tenant-1",
			})
		case "/open-apis/authen/v1/user_info":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"open_id": "ou_shared_subject", "email": "im@corp.example", "name": "Feishu User", "tenant_key": "tenant-1",
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer idpServer.Close()

	adapter, err := enterpriseconnector.NewLarkAdapter(enterpriseconnector.LarkConfig{
		ProviderID:       "feishu",
		AppID:            "app-1",
		AppSecret:        "secret-1",
		AuthorizationURL: idpServer.URL + "/open-apis/authen/v1/authorize",
		APIBaseURL:       idpServer.URL,
		RedirectURL:      "https://fusion.example/auth/enterprise/feishu/callback",
		LoginScopes:      []string{"contact:user.base:readonly"},
		Issuer:           "https://open.feishu.cn",
		HTTPClient:       idpServer.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}

	cipher, err := llmgateway.NewAESKeyProvider("v1", []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	connRepo := enterpriseconnectortest.NewMemoryRepository()
	connSvc, err := enterpriseconnector.New(enterpriseconnector.Config{
		Repository:   connRepo,
		Providers:    []enterpriseconnector.Provider{adapter},
		Issuer:       enterprisebridge.LoginIssuer{Identity: idSvc, ConnectionID: identity.DefaultOrganizationID + ":feishu"},
		Importer:     enterprisebridge.KnowledgeImporter{},
		Cipher:       cipher,
		BindingGuard: idSvc,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := connRepo.SaveOrganizationIMPolicy(t.Context(), enterpriseconnector.OrganizationIMPolicy{
		OrganizationID: identity.DefaultOrganizationID, ActiveProvider: "feishu", UpdatedBy: admin.ID,
	}, 0); err != nil {
		t.Fatal(err)
	}

	handler := enterprisebridge.Handler{Service: connSvc, Identity: idSvc}
	mux := http.NewServeMux()
	registerAuthRoutes(mux, authRoutes{
		enterprise:              handler,
		customConnectorCallback: func(http.ResponseWriter, *http.Request) {},
		login:                   http.NotFoundHandler(),
		logout:                  http.NotFoundHandler(),
	})

	// 未登录访问返回 401；跨站 Origin 返回 403。
	unauth := httptest.NewRecorder()
	mux.ServeHTTP(unauth, httptest.NewRequest(http.MethodGet, "https://fusion.example/auth/identity-link", nil))
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("unauth status=%d", unauth.Code)
	}
	csrfReq := httptest.NewRequest(http.MethodPost, "https://fusion.example/auth/identity-link/begin", strings.NewReader(`{"provider":"feishu"}`))
	csrfReq.AddCookie(&http.Cookie{Name: "fusion_session", Value: adminLogin.Token})
	csrfReq.Header.Set("Origin", "https://evil.example")
	csrfReq.Header.Set("Content-Type", "application/json")
	csrfRes := httptest.NewRecorder()
	mux.ServeHTTP(csrfRes, csrfReq)
	if csrfRes.Code != http.StatusForbidden {
		t.Fatalf("csrf status=%d", csrfRes.Code)
	}

	begin := func(token string) (string, *http.Cookie) {
		req := httptest.NewRequest(http.MethodPost, "https://fusion.example/auth/identity-link/begin", strings.NewReader(`{"provider":"feishu"}`))
		req.AddCookie(&http.Cookie{Name: "fusion_session", Value: token})
		req.Header.Set("Origin", "https://fusion.example")
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, req)
		if res.Code != http.StatusOK {
			t.Fatalf("begin status=%d body=%s", res.Code, res.Body.String())
		}
		var payload struct {
			URL string `json:"url"`
		}
		if err := json.Unmarshal(res.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		parsed, err := url.Parse(payload.URL)
		if err != nil {
			t.Fatal(err)
		}
		var proofCookie *http.Cookie
		for _, c := range res.Result().Cookies() {
			if c.Name == enterprisebridge.IdentityLinkProofCookie {
				proofCookie = c
			}
		}
		if proofCookie == nil || proofCookie.Value == "" {
			t.Fatalf("missing proof cookie: %v", res.Result().Cookies())
		}
		return parsed.Query().Get("state"), proofCookie
	}

	// 1) 缺失 proof Cookie 时回调拒绝绑定，跳回个人资料错误提示。
	state1, _ := begin(adminLogin.Token)
	missingProof := httptest.NewRecorder()
	mux.ServeHTTP(missingProof, httptest.NewRequest(http.MethodGet, "https://fusion.example/auth/enterprise/feishu/callback?state="+url.QueryEscape(state1)+"&code=c1", nil))
	if missingProof.Code != http.StatusSeeOther || missingProof.Header().Get("Location") != "/account/profile?identityLinkError=link_expired#login-methods" {
		t.Fatalf("missing proof code=%d location=%q", missingProof.Code, missingProof.Header().Get("Location"))
	}

	// 2) 用户拒绝授权（access_denied）跳回个人资料而非 /login。
	stateDenied, proofDenied := begin(adminLogin.Token)
	deniedReq := httptest.NewRequest(http.MethodGet, "https://fusion.example/auth/enterprise/feishu/callback?state="+url.QueryEscape(stateDenied)+"&error=access_denied", nil)
	deniedReq.AddCookie(proofDenied)
	deniedRes := httptest.NewRecorder()
	mux.ServeHTTP(deniedRes, deniedReq)
	if deniedRes.Code != http.StatusSeeOther || deniedRes.Header().Get("Location") != "/account/profile?identityLinkError=authorization_denied#login-methods" {
		t.Fatalf("denied code=%d location=%q", deniedRes.Code, deniedRes.Header().Get("Location"))
	}

	// 3) 管理员携带真实 proof Cookie 完成绑定。
	stateOK, proofOK := begin(adminLogin.Token)
	okReq := httptest.NewRequest(http.MethodGet, "https://fusion.example/auth/enterprise/feishu/callback?state="+url.QueryEscape(stateOK)+"&code=c-ok", nil)
	okReq.AddCookie(proofOK)
	okRes := httptest.NewRecorder()
	mux.ServeHTTP(okRes, okReq)
	if okRes.Code != http.StatusSeeOther || okRes.Header().Get("Location") != "/account/profile?identityLink=linked#login-methods" {
		t.Fatalf("ok code=%d location=%q", okRes.Code, okRes.Header().Get("Location"))
	}

	// 查询状态确认已绑定且可解绑。
	statusReq := httptest.NewRequest(http.MethodGet, "https://fusion.example/auth/identity-link", nil)
	statusReq.AddCookie(&http.Cookie{Name: "fusion_session", Value: adminLogin.Token})
	statusRes := httptest.NewRecorder()
	mux.ServeHTTP(statusRes, statusReq)
	var statusBody enterprisebridge.IdentityLinkStatusView
	if statusRes.Code != http.StatusOK || json.Unmarshal(statusRes.Body.Bytes(), &statusBody) != nil || statusBody.Linked == nil || statusBody.Linked.Provider != "feishu" || !statusBody.CanUnbind {
		t.Fatalf("status code=%d body=%s", statusRes.Code, statusRes.Body.String())
	}

	// 4) 第二位成员尝试绑定同一个 IM 主体，被冲突拦截并跳回错误提示。
	stateConflict, proofConflict := begin(memberLogin.Token)
	conflictReq := httptest.NewRequest(http.MethodGet, "https://fusion.example/auth/enterprise/feishu/callback?state="+url.QueryEscape(stateConflict)+"&code=c-conflict", nil)
	conflictReq.AddCookie(proofConflict)
	conflictRes := httptest.NewRecorder()
	mux.ServeHTTP(conflictRes, conflictReq)
	if conflictRes.Code != http.StatusSeeOther || conflictRes.Header().Get("Location") != "/account/profile?identityLinkError=identity_already_linked#login-methods" {
		t.Fatalf("conflict code=%d location=%q", conflictRes.Code, conflictRes.Header().Get("Location"))
	}

	// 5) 管理员解绑后，第二位成员绑定同一 IM 主体成功。
	unbindReq := httptest.NewRequest(http.MethodPost, "https://fusion.example/auth/identity-link/unbind", strings.NewReader(`{}`))
	unbindReq.AddCookie(&http.Cookie{Name: "fusion_session", Value: adminLogin.Token})
	unbindReq.Header.Set("Origin", "https://fusion.example")
	unbindReq.Header.Set("Content-Type", "application/json")
	unbindRes := httptest.NewRecorder()
	mux.ServeHTTP(unbindRes, unbindReq)
	if unbindRes.Code != http.StatusNoContent {
		t.Fatalf("unbind status=%d body=%s", unbindRes.Code, unbindRes.Body.String())
	}

	stateMemberOK, proofMemberOK := begin(memberLogin.Token)
	memberOKReq := httptest.NewRequest(http.MethodGet, "https://fusion.example/auth/enterprise/feishu/callback?state="+url.QueryEscape(stateMemberOK)+"&code=c-member", nil)
	memberOKReq.AddCookie(proofMemberOK)
	memberOKRes := httptest.NewRecorder()
	mux.ServeHTTP(memberOKRes, memberOKReq)
	if memberOKRes.Code != http.StatusSeeOther || memberOKRes.Header().Get("Location") != "/account/profile?identityLink=linked#login-methods" {
		t.Fatalf("member ok code=%d location=%q", memberOKRes.Code, memberOKRes.Header().Get("Location"))
	}
}
