package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestOpenAPICookieCredentialStaysInGateway(t *testing.T) {
	s, _, _ := fixture(t)
	calls := 0
	s.config.Client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		cookie, err := r.Cookie("fusion_session")
		if err != nil || cookie.Value != "personal-session" || r.URL.Path != "/api/v1/auth/me" {
			t.Error("trusted session cookie did not reach the declared API")
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"code":"ok","data":{"userId":"alice"}}`))}, nil
	})}
	q := binding()
	q.Source = api.Source{Type: "openapi", URL: "http://api.test", Auth: api.Authentication{Type: "header"}, Headers: map[string]string{"Cookie": "fusion_session=personal-session"}, Document: `{"openapi":"3.1.0","components":{"securitySchemes":{"sessionCookie":{"type":"apiKey","in":"cookie","name":"fusion_session"}}},"paths":{"/api/v1/auth/me":{"get":{"operationId":"authMeGet","security":[{"sessionCookie":[]}]}}}}`}
	prepared, err := s.Prepare(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	discovery, err := s.Discover(t.Context(), q)
	if err != nil || len(discovery.Tools) != 1 || calls != 0 {
		t.Fatalf("cookie source discovery failed: %v", err)
	}
	raw, err := json.Marshal(struct {
		Prepared api.Prepared
		Tools    []api.Tool
	}{prepared, discovery.Tools})
	if err != nil || strings.Contains(string(raw), "personal-session") || strings.Contains(string(raw), "fusion_session") {
		t.Fatal("upstream credential or cookie parameter escaped to the runtime", err)
	}
	for _, arguments := range []string{`{"headers":{"Cookie":"fusion_session=forged"}}`, `{"cookie":{"fusion_session":"forged"}}`} {
		result, err := s.call(t.Context(), prepared.ConnectionID, "authMeGet", json.RawMessage(arguments))
		if err == nil && !result.IsError {
			t.Fatal("model-supplied cookie was accepted")
		}
	}
	if calls != 0 {
		t.Fatal("invalid credential arguments reached upstream")
	}
	result, err := s.call(t.Context(), prepared.ConnectionID, "authMeGet", json.RawMessage(`{}`))
	if err != nil || result.IsError || calls != 1 {
		t.Fatalf("cookie-authenticated call failed: %v", err)
	}
	var body struct {
		Status int                   `json:"status"`
		Body   struct{ Code string } `json:"body"`
	}
	if json.Unmarshal([]byte(result.Content[0].(*mcp.TextContent).Text), &body) != nil || body.Status != 200 || body.Body.Code != "ok" {
		t.Fatal("upstream business response was not preserved")
	}
}
