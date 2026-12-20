package projectmemory

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHTTPHandlerBindsDerivedTokenToScope(t *testing.T) {
	master := bytes.Repeat([]byte("m"), 32)
	backend, err := newTestBackend(t, testConfig{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewHTTPHandler(backend, master)
	if err != nil {
		t.Fatal(err)
	}
	valid, err := TokenForUser(master, "user-a")
	if err != nil {
		t.Fatal(err)
	}
	forged, err := TokenForUser(bytes.Repeat([]byte("x"), 32), "user-a")
	if err != nil {
		t.Fatal(err)
	}
	request := func(token, user string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(struct {
			Scope Scope     `json:"scope"`
			Query PageQuery `json:"query"`
		}{Scope: Scope{UserID: user, WorkspaceID: "workspace", ProjectID: "project"}, Query: PageQuery{Size: 1}})
		r := httptest.NewRequest(http.MethodPost, "/internal/memory/projects/list", bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if response := request(valid, "user-a"); response.Code != http.StatusOK {
		t.Fatalf("valid user token = %d", response.Code)
	}
	if response := request(valid, "user-b"); response.Code != http.StatusBadRequest {
		t.Fatalf("cross-user scope = %d", response.Code)
	}
	if response := request(forged, "user-a"); response.Code != http.StatusUnauthorized {
		t.Fatalf("forged token = %d", response.Code)
	}
	if response := request(string(master), "user-a"); response.Code != http.StatusUnauthorized {
		t.Fatalf("master bearer = %d", response.Code)
	}
}

func TestHTTPHandlerRejectsUnknownAndOversizeBody(t *testing.T) {
	master := bytes.Repeat([]byte("m"), 32)
	backend, _ := newTestBackend(t, testConfig{Root: t.TempDir()})
	handler, _ := NewHTTPHandler(backend, master)
	token, _ := TokenForUser(master, "user")
	for _, body := range [][]byte{[]byte(`{"scope":{"userId":"user","workspaceId":"workspace","projectId":"project"},"query":{"size":1},"extra":true}`), bytes.Repeat([]byte("x"), maxHTTPBodyBytes+1)} {
		r := httptest.NewRequest(http.MethodPost, "/internal/memory/projects/list", bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("body rejected as %d", w.Code)
		}
	}
}
