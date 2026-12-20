package capabilityhttp

import (
	"encoding/json"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMCPOAuthBrowserBindingRejectsCrossBrowserAndReplay(t *testing.T) {
	calls := 0
	used := false
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if used {
			w.WriteHeader(400)
			if err := json.NewEncoder(w).Encode(api.Fault{Code: "invalid_request"}); err != nil {
				t.Error(err)
			}
			return
		}
		used = true
		if err := json.NewEncoder(w).Encode(api.OAuthFinished{ReturnTo: "/connections"}); err != nil {
			t.Error(err)
		}
	}))
	defer gateway.Close()
	client, _ := mcpgateway.New(gateway.URL, "service-token")
	handler, _, _ := gatewayMarketFixture(t, client)
	started := httptest.NewRecorder()
	if err := handler.bindMCPOAuthBrowser(started, "https://auth.example.test/authorize?state=random-state"); err != nil {
		t.Fatal(err)
	}
	cookies := started.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatal("missing browser cookie")
	}
	cookie := cookies[0]
	if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" || cookie.Domain != "" || cookie.MaxAge != 600 || !strings.HasPrefix(cookie.Name, "__Host-") {
		t.Fatalf("cookie policy=%v", cookie)
	}
	if ttl := time.Until(cookie.Expires); ttl < 9*time.Minute || ttl > 10*time.Minute {
		t.Fatalf("ttl=%s", ttl)
	}
	send := func(browserCookie *http.Cookie) int {
		request := httptest.NewRequest("GET", "/api/v1/marketplace/mcp-oauth-callback?state=random-state&code=code", nil)
		if browserCookie != nil {
			request.AddCookie(browserCookie)
		}
		result := httptest.NewRecorder()
		handler.MCPOAuthCallback(result, request)
		cleared := result.Result().Cookies()
		if len(cleared) != 1 || cleared[0].MaxAge != -1 {
			t.Fatal("callback did not consume browser cookie")
		}
		return result.Code
	}
	if status := send(nil); status != 400 || calls != 0 {
		t.Fatalf("cross-browser status=%d calls=%d", status, calls)
	}
	wrong := *cookie
	wrong.Value = "wrong"
	if status := send(&wrong); status != 400 || calls != 0 {
		t.Fatalf("wrong browser status=%d calls=%d", status, calls)
	}
	if status := send(cookie); status != 303 || calls != 1 {
		t.Fatalf("same-browser status=%d calls=%d", status, calls)
	}
	if status := send(cookie); status != 400 || calls != 2 {
		t.Fatalf("replayed state status=%d calls=%d", status, calls)
	}
}
func TestMCPOAuthBrowserCookieSupportsParallelStates(t *testing.T) {
	handler := New(Config{MCPPublicBaseURL: "https://localhost:8080"})
	firstRecorder, secondRecorder := httptest.NewRecorder(), httptest.NewRecorder()
	if err := handler.bindMCPOAuthBrowser(firstRecorder, "https://auth.example.test?state=first"); err != nil {
		t.Fatal(err)
	}
	if err := handler.bindMCPOAuthBrowser(secondRecorder, "https://auth.example.test?state=second"); err != nil {
		t.Fatal(err)
	}
	first, second := firstRecorder.Result().Cookies()[0], secondRecorder.Result().Cookies()[0]
	if first.Name == second.Name || !first.Secure || !strings.HasPrefix(first.Name, "__Host-") {
		t.Fatal("parallel cookie policy mismatch")
	}
	for _, endpoint := range []string{"javascript:alert(1)", "https://auth.example.test/authorize", "https://auth.example.test/authorize?state=one&state=two"} {
		if err := handler.bindMCPOAuthBrowser(httptest.NewRecorder(), endpoint); err == nil {
			t.Fatalf("accepted invalid authorization URL=%s", endpoint)
		}
	}
}

func TestMCPOAuthRequiresHTTPSPublicCallback(t *testing.T) {
	for _, base := range []string{"http://localhost:8080", "http://fusion.example.test", "", "https://user:pass@fusion.example.test", "https://fusion.example.test?query=1"} {
		if _, err := mcpOAuthCallbackURL(base); err == nil {
			t.Fatalf("accepted public callback base %s", base)
		}
	}
	if callback, err := mcpOAuthCallbackURL("https://fusion.example.test"); err != nil || callback != "https://fusion.example.test/api/v1/marketplace/mcp-oauth-callback" {
		t.Fatalf("callback=%s err=%v", callback, err)
	}
}

func mcpBrowserTestCookie(state string) *http.Cookie {
	name, value := mcpOAuthBrowserIdentity(state)
	return &http.Cookie{Name: name, Value: value}
}
