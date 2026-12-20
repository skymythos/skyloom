package application

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestRetiredRoutesDoNotFallBackToConsole(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte("console"), 0600); err != nil {
		t.Fatal(err)
	}
	handler := spaHandler(root)
	paths := []string{
		"/auth/apigo", "/auth/apigo/status", "/auth/apigo/start", "/auth/apigo/callback", "/auth/apigo/finish", "/auth/apigo/binding", "/auth/apigo/unlink",
		"/api/v1/user-llm-credential/set", "/api/v1/user-llm-credential/delete",
	}
	for _, path := range paths {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			t.Run(method+path, func(t *testing.T) {
				response := httptest.NewRecorder()
				handler.ServeHTTP(response, httptest.NewRequest(method, path, nil))
				if response.Code != http.StatusNotFound {
					t.Fatalf("retired route returned %d", response.Code)
				}
			})
		}
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/login", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("regular login page returned %d", response.Code)
	}
}

func TestUnregisteredAPIRoutesDoNotFallBackToConsole(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte("console"), 0600); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/", spaHandler(root))
	mux.HandleFunc("GET /api/v1/registered", func(writer http.ResponseWriter, request *http.Request) {
		writer.WriteHeader(http.StatusNoContent)
	})
	for path, want := range map[string]int{
		"/api/v1/skybot/personal-runner/status": http.StatusNotFound,
		"/api/v1/registered":                    http.StatusNoContent,
		"/api/v1":                               http.StatusNotFound,
		"/w/workspace/connectors":               http.StatusOK,
	} {
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != want {
			t.Errorf("%s returned %d, want %d", path, response.Code, want)
		}
	}
}
