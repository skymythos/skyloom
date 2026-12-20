package discovery

import (
	"encoding/json"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGatewayDiscoveryAndJSONCall(t *testing.T) {
	var owner string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var value any
		if r.URL.Path == "/v1/discover" {
			var binding api.BindingRequest
			if err := json.NewDecoder(r.Body).Decode(&binding); err != nil {
				t.Error(err)
			}
			owner = binding.OwnerUserID
			value = api.Discovery{ConnectionID: "conn", AuthStatus: "authorized", Tools: []api.Tool{{Name: "read", InputSchema: json.RawMessage(`{"type":"object"}`)}}}
		} else {
			value = map[string]any{"content": []any{map[string]any{"type": "text", "text": `{"ok":true}`}}}
		}
		if err := json.NewEncoder(w).Encode(value); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	client, _ := mcpgateway.New(server.URL, "service-token")
	binding := api.BindingRequest{OwnerUserID: "alice"}
	tools, result, err := GatewayTools(t.Context(), client, binding)
	if err != nil || len(tools) != 1 || tools[0].Name != "read" || result.AuthStatus != "authorized" || owner != "alice" {
		t.Fatalf("tools=%v result=%v err=%v", tools, result, err)
	}
	raw, err := GatewayCall(t.Context(), client, binding, "read", map[string]any{})
	if err != nil || string(raw) != `{"ok":true}` {
		t.Fatalf("raw=%s err=%v", raw, err)
	}
	if _, err = GatewayCall(t.Context(), client, binding, "read", json.RawMessage("invalid")); err == nil {
		t.Fatal("invalid arguments accepted")
	}
}
func TestGatewayDiscoveryAndCallPreserveFailures(t *testing.T) {
	for _, body := range []string{`{"isError":true,"content":[]}`, `{"content":[]}`, `invalid`} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, err := w.Write([]byte(body)); err != nil {
				t.Error(err)
			}
		}))
		client, _ := mcpgateway.New(server.URL, "service-token")
		if _, err := GatewayCall(t.Context(), client, api.BindingRequest{}, "read", map[string]any{}); err == nil {
			t.Fatalf("accepted %s", body)
		}
		server.Close()
	}
	if _, _, err := GatewayTools(t.Context(), nil, api.BindingRequest{}); err == nil {
		t.Fatal("missing gateway accepted")
	}
}
