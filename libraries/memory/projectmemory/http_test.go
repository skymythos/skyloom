package projectmemory

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestHTTPBackendUsesServiceCredentialAndMapsConflict(t *testing.T) {
	master := []byte("01234567890123456789012345678901")
	token, err := TokenForUser(master, "user")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			t.Errorf("authorization = %q", r.Header.Get("Authorization"))
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/internal/memory/projects/list" {
			_, _ = w.Write([]byte(`{"items":[],"nextCursor":""}`))
			return
		}
		w.WriteHeader(http.StatusConflict)
	}))
	defer server.Close()
	backend, err := NewHTTPBackend(HTTPConfig{Endpoint: server.URL, Token: token, Client: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	scope := Scope{UserID: "user", WorkspaceID: "workspace", ProjectID: "project"}
	items, err := backend.ListProjectMemories(t.Context(), scope, false)
	if err != nil || len(items) != 0 {
		t.Fatalf("list = %#v, %v", items, err)
	}
	_, err = backend.ApplyProjectMemory(t.Context(), Command{Operation: "project.memory.upsert", Scope: scope, IdempotencyKey: "key", Memory: api.ProjectMemory{ID: "memory", ProjectID: "project", Title: "标题", Content: "正文"}})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("apply conflict = %v", err)
	}
}

func TestNewHTTPBackendRestrictsEndpointAndClient(t *testing.T) {
	token := strings.Repeat("t", 32)
	for _, endpoint := range []string{"ftp://memory.internal", "https://user:pass@memory.internal", "https://memory.internal/path?query=1", "https://memory.internal/#fragment"} {
		if _, err := NewHTTPBackend(HTTPConfig{Endpoint: endpoint, Token: token}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("endpoint %q = %v", endpoint, err)
		}
	}
	backend, err := NewHTTPBackend(HTTPConfig{Endpoint: "https://memory.internal", Token: token, Client: &http.Client{}})
	if err != nil {
		t.Fatal(err)
	}
	if backend.client.Timeout != 30*time.Second || backend.client.CheckRedirect == nil {
		t.Fatal("HTTP client lacks bounded redirect-safe defaults")
	}
}
