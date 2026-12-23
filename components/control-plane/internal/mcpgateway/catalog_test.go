package mcpgateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func TestCatalogClientPreservesEmptyAndUnspecifiedPolicy(t *testing.T) {
	paths := map[string]bool{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths[r.URL.Path] = true
		if r.Header.Get("Authorization") != "Bearer secret" || r.Method != "POST" {
			t.Error("missing management credentials")
		}
		switch r.URL.Path {
		case "/v1/openapi-tools":
			writeGatewayTestBody(t, w, `{"tools":[]}`)
		case "/v1/preview":
			writeGatewayTestBody(t, w, `{"tools":[],"source":{"type":"openapi","url":"https://api.test","document":"{}"}}`)
		case "/v1/tool-catalog":
			writeGatewayTestBody(t, w, `{"connectionId":"c","authStatus":"authorized","tools":[],"allowedTools":null}`)
		case "/v1/tool-policy":
			var q api.ToolPolicyRequest
			if json.NewDecoder(r.Body).Decode(&q) != nil || q.AllowedTools == nil || q.Binding.OwnerUserID != "alice" {
				t.Error("policy lost identity or explicit empty selection")
			}
			writeGatewayTestBody(t, w, `{"connectionId":"c","authStatus":"authorized","allowedTools":[]}`)
		default:
			t.Error("unexpected endpoint")
		}
	}))
	defer server.Close()
	client, _ := New(server.URL, "secret")
	if result, err := client.OpenAPITools(t.Context(), api.PreviewRequest{}); err != nil || result.Tools == nil || result.Source != nil {
		t.Fatal(result, err)
	}
	if result, err := client.Preview(t.Context(), api.PreviewRequest{}); err != nil || result.Source == nil {
		t.Fatal(result, err)
	}
	if result, err := client.ToolCatalog(t.Context(), api.BindingRequest{}); err != nil || result.AllowedTools != nil {
		t.Fatal(result, err)
	}
	if result, err := client.SaveToolPolicy(t.Context(), api.ToolPolicyRequest{Binding: api.BindingRequest{OwnerUserID: "alice"}, AllowedTools: []string{}}); err != nil || result.AllowedTools == nil {
		t.Fatal(result, err)
	}
	if len(paths) != 4 {
		t.Fatal("missing endpoint", paths)
	}
}
