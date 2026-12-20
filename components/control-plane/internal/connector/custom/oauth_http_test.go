package customconnector_test

import (
	"encoding/json"
	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestHTTPExchangerUsesServerSideClientSecretAndPKCE(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		clientID, clientSecret, ok := request.BasicAuth()
		if !ok || clientID != "client-id" || clientSecret != "client-secret" {
			t.Errorf("basic auth = %q %q %t", clientID, clientSecret, ok)
		}
		if err := request.ParseForm(); err != nil {
			t.Error(err)
		}
		if request.Form.Get("grant_type") != "authorization_code" || request.Form.Get("code") != "code" || request.Form.Get("code_verifier") != "verifier" || request.Form.Get("redirect_uri") != "https://console.example/auth/custom-connectors/callback" {
			t.Errorf("form = %#v", request.Form)
		}
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{"access_token": "access", "refresh_token": "refresh", "token_type": "Bearer", "scope": "read write", "expires_in": 3600})
	}))
	defer server.Close()
	exchanger := customconnector.NewHTTPExchanger(server.Client())
	grant, err := exchanger.Exchange(t.Context(), customconnector.Connector{TokenURL: server.URL, ClientID: "client-id"}, "client-secret", "code", "verifier", "https://console.example/auth/custom-connectors/callback")
	if err != nil {
		t.Fatal(err)
	}
	if grant.AccessToken != "access" || grant.RefreshToken != "refresh" || len(grant.Scopes) != 2 || grant.ExpiresAt == nil || time.Until(*grant.ExpiresAt) < 59*time.Minute {
		t.Fatalf("grant = %#v", grant)
	}
}
