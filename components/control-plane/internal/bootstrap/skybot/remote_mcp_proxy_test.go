package skybot

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/localconnector"
)

func TestProxyMCPRequestForwardsAuthorizedTrafficAndRejectsTraversal(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mcp/bind-123" || r.Header.Get("Authorization") != "Bearer lease-tok" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Mcp-Session-Id", "sess-1")
		_, _ = w.Write([]byte("echo:" + string(body)))
	}))
	defer upstream.Close()

	params, _ := json.Marshal(remoteMCPProxyParams{
		BindingID:  "bind-123",
		Method:     http.MethodPost,
		Headers:    map[string]string{"Authorization": "Bearer lease-tok", "Content-Type": "application/json"},
		BodyBase64: base64.StdEncoding.EncodeToString([]byte(`{"jsonrpc":"2.0"}`)),
	})
	rawRes, err := proxyMCPRequest(t.Context(), upstream.URL, params)
	if err != nil {
		t.Fatal(err)
	}
	var res remoteMCPProxyResult
	if json.Unmarshal(rawRes, &res) != nil || res.Status != http.StatusOK || res.Headers["Mcp-Session-Id"] != "sess-1" {
		t.Fatalf("unexpected proxy result: %+v", res)
	}
	decoded, _ := base64.StdEncoding.DecodeString(res.BodyBase64)
	if string(decoded) != `echo:{"jsonrpc":"2.0"}` {
		t.Fatalf("body mismatch: %q", decoded)
	}

	badParams, _ := json.Marshal(remoteMCPProxyParams{BindingID: "../secret", Method: http.MethodPost})
	if _, err := proxyMCPRequest(t.Context(), upstream.URL, badParams); !errors.Is(err, localconnector.ErrInvalid) {
		t.Fatalf("expected ErrInvalid on traversal, got %v (prefix=%s)", err, strings.TrimSpace(upstream.URL))
	}
}
