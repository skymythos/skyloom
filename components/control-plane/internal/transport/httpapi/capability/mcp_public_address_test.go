package capabilityhttp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func TestMCPOAuthUsesLiveConsoleAddressAndDoesNotFallback(t *testing.T) {
	var callbacks []string
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request api.OAuthBeginRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		callbacks = append(callbacks, request.CallbackURL)
		_ = json.NewEncoder(w).Encode(api.OAuthBegin{URL: "https://provider.example/authorize?state=test-state"})
	}))
	t.Cleanup(gateway.Close)
	client, err := mcpgateway.New(gateway.URL, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	h := New(Config{MCPPublicBaseURL: "https://obsolete.example"})
	base := "https://first.example"
	var failure error
	h.config.ResolveMCPPublicBaseURL = func(context.Context) (string, error) { return base, failure }
	for _, address := range []string{"https://first.example", "https://changed.example", ""} {
		base = address
		request := httptest.NewRequest(http.MethodPost, "https://untrusted.example/", nil)
		status := httptest.NewRecorder()
		h.mcpConnectionStatus(status, request, api.Prepared{}, api.Source{Auth: api.Authentication{Type: "oauth"}})
		callback := base + "/api/v1/marketplace/mcp-oauth-callback"
		if status.Code != 200 || (base != "" && !strings.Contains(status.Body.String(), callback)) || (base == "" && strings.Contains(status.Body.String(), "callbackUrl")) {
			t.Fatalf("base=%q status=%d body=%s", base, status.Code, status.Body)
		}
		begin := httptest.NewRecorder()
		h.beginMCPOAuth(begin, request, client, "connection", "/connectors")
		if base == "" {
			if begin.Code != 503 || len(callbacks) != 2 {
				t.Fatalf("empty address began authorization: %d %v", begin.Code, callbacks)
			}
		} else if begin.Code != 200 || callbacks[len(callbacks)-1] != callback {
			t.Fatalf("begin=%d callbacks=%v", begin.Code, callbacks)
		}
	}
	failure = errors.New("private storage diagnostic")
	for _, operation := range []string{"status", "begin"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "https://untrusted.example/", nil)
		if operation == "status" {
			h.mcpConnectionStatus(w, r, api.Prepared{}, api.Source{Auth: api.Authentication{Type: "oauth"}})
		} else {
			h.beginMCPOAuth(w, r, client, "connection", "/connectors")
		}
		if w.Code != 503 || strings.Contains(w.Body.String(), failure.Error()) || len(callbacks) != 2 {
			t.Fatalf("failure=%s status=%d body=%s callbacks=%v", operation, w.Code, w.Body, callbacks)
		}
	}
}

func TestMCPOAuthInFlightCallbackDoesNotReadNewConsoleAddress(t *testing.T) {
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.OAuthFinished{ReturnTo: "/connectors"})
	}))
	t.Cleanup(gateway.Close)
	client, err := mcpgateway.New(gateway.URL, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	h, _, _ := gatewayMarketFixture(t, client)
	h.config.ResolveMCPPublicBaseURL = func(context.Context) (string, error) {
		t.Error("in-flight callback read a new platform address")
		return "", errors.New("storage unavailable")
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v1/marketplace/mcp-oauth-callback?state=pending&code=code", nil)
	request.AddCookie(mcpBrowserTestCookie("pending"))
	w := httptest.NewRecorder()
	h.MCPOAuthCallback(w, request)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/connectors" {
		t.Fatalf("status=%d location=%q", w.Code, w.Header().Get("Location"))
	}
}
