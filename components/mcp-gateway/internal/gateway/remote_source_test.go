package gateway

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/mcp-gateway/internal/storage"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func TestRemoteSourceTransportValidation(t *testing.T) {
	s, _ := remoteFixture(t, 405)
	for _, mode := range []string{"", "auto", "streamable-http", "sse"} {
		source := remoteBinding(mode, "/mcp").Source
		normalized, err := s.normalize(t.Context(), source)
		if err != nil || normalized.Transport != mode {
			t.Fatalf("mode %q normalized=%v err=%v", mode, normalized, err)
		}
	}
	for _, mode := range []string{"stdio", "SSE", "streamable_http", " "} {
		source := remoteBinding(mode, "/mcp").Source
		if _, err := s.normalize(t.Context(), source); !errors.Is(err, ErrInvalid) {
			t.Fatalf("mode %q accepted: %v", mode, err)
		}
		if _, err := s.remote(t.Context(), source, source.Headers); !errors.Is(err, ErrInvalid) {
			t.Fatalf("remote mode %q accepted: %v", mode, err)
		}
	}
}

func TestOpenAPIDoesNotAcceptTransportSelection(t *testing.T) {
	s, _ := remoteFixture(t, 405)
	source := api.Source{Type: "openapi", URL: "http://api.test", Auth: api.Authentication{Type: "none"}, Document: `{"openapi":"3.1.0","paths":{"/items":{"get":{}}}}`}
	if _, err := s.normalize(t.Context(), source); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"auto", "streamable-http", "sse", "unknown"} {
		source.Transport = mode
		if _, err := s.normalize(t.Context(), source); !errors.Is(err, ErrInvalid) {
			t.Fatalf("OpenAPI transport %q accepted: %v", mode, err)
		}
	}
}

// 存量没有 transport 字段的定义与显式 auto 等价，且仍可轮换凭据而不改发布版本。
func TestLegacyDefinitionMatchesAutoWithoutMigration(t *testing.T) {
	s, _ := remoteFixture(t, 405)
	request := remoteBinding("", "/mcp")
	prepared, err := s.Prepare(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := s.config.Store.Get(t.Context(), "binding:"+prepared.ConnectionID)
	if err != nil || strings.Contains(string(stored.Value), `"transport"`) {
		t.Fatalf("legacy stored definition=%s err=%v", stored.Value, err)
	}
	var legacy connection
	if err := json.Unmarshal(stored.Value, &legacy); err != nil {
		t.Fatal(err)
	}
	request.Source.Transport = "auto"
	request.Source.Headers = map[string]string{"X-Api-Key": "rotated-personal-secret"}
	if !sameDefinition(legacy.Binding.Source, request.Source) || !sameDefinition(request.Source, legacy.Binding.Source) {
		t.Fatal("legacy and auto definitions conflict")
	}
	updated, err := s.Prepare(t.Context(), request)
	if err != nil || updated.ConnectionID != prepared.ConnectionID {
		t.Fatalf("updated=%v err=%v", updated, err)
	}
	request.Source.Transport = "streamable-http"
	if _, err := s.Prepare(t.Context(), request); !errors.Is(err, storage.ErrConflict) {
		t.Fatalf("explicit transport changed existing version: %v", err)
	}
}

func TestRemoteClientKeepsURLAndDNSBoundary(t *testing.T) {
	s, _ := remoteFixture(t, 405)
	if _, err := s.remote(t.Context(), api.Source{URL: "http://127.0.0.1/mcp"}, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("forbidden origin accepted: %v", err)
	}
	s.config.Client.Transport = nil
	client, err := s.remoteClient("http://upstream.test/mcp", nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	guard := client.Transport.(remoteTransport)
	base := guard.base.(*http.Transport)
	if base.DialContext == nil || base.Proxy != nil {
		t.Fatal("missing DNS/IP policy or environment proxy disabled boundary")
	}
	if !errors.Is(client.CheckRedirect(nil, nil), http.ErrUseLastResponse) {
		t.Fatal("redirect policy was not fixed")
	}
}
