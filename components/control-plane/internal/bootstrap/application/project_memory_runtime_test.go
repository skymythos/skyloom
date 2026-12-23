package application

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/records"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store/memstore"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestProjectMemoryRuntimeRequiresCompletePrivateConfiguration(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	memStore := memstore.New()
	operations, err := records.New(t.Context(), moduleTestPool(t))
	if err != nil {
		t.Fatal(err)
	}
	tokenFile := filepath.Join(root, "master")
	if err := os.WriteFile(tokenFile, []byte(strings.Repeat("s", 32)), 0600); err != nil {
		t.Fatal(err)
	}
	for _, input := range [][2]string{{"", ""}, {"", tokenFile}, {"http://memory:8085", ""}, {"ftp://memory", tokenFile}, {"http://memory/?key=value", tokenFile}} {
		if _, err := newProjectMemoryRuntime(t.Context(), memStore, operations, input[0], input[1], ""); err == nil {
			t.Fatal("invalid config accepted", input[0], input[1])
		}
	}
	runtime, err := newProjectMemoryRuntime(t.Context(), memStore, operations, "http://memory:8085", tokenFile, "")
	if err != nil {
		t.Fatal(err)
	}
	runtime.guard = func(context.Context, projectmemory.Scope) error { return nil }
	token, err := runtime.tokenForUser("user-a")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(runtime.server.Handler)
	defer server.Close()
	client, err := projectmemory.NewHTTPBackend(projectmemory.HTTPConfig{Endpoint: server.URL, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = client.ListProjectMemories(t.Context(), projectmemory.Scope{UserID: "user-a", WorkspaceID: "workspace-a", ProjectID: "project-a"}, true); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/internal/memory/projects/list", bytes.NewBufferString(`{"scope":{"UserID":"user-b","WorkspaceID":"workspace-a","ProjectID":"project-a"}}`))
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	runtime.server.Handler.ServeHTTP(response, request)
	if response.Code == http.StatusOK {
		t.Fatal("cross-user request accepted")
	}
	if err = os.Chmod(tokenFile, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err = readMemoryServiceToken(tokenFile); err == nil {
		t.Fatal("world-readable master accepted")
	}
}

func projectMemoryTestRuntime(t *testing.T, pool *pgxpool.Pool) *projectMemoryRuntime {
	t.Helper()
	if pool == nil {
		pool = moduleTestPool(t)
	}
	operations, err := records.New(t.Context(), pool)
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := newProjectMemoryRuntime(t.Context(), memstore.New(), operations, "http://memory:8085", writeMemoryToken(t, t.TempDir(), "token"), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	runtime.guard = func(context.Context, projectmemory.Scope) error { return nil }
	return runtime
}
