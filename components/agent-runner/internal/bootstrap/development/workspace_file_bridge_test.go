package development

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestWorkspaceFileBridgeAuthActiveDirAndGuards(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	projectDir := filepath.Join(root, "projects", "ws-1", "proj-1")
	if err := os.MkdirAll(filepath.Join(projectDir, "docs"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "docs", "spec.md"), []byte("active-spec"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "fallback.txt"), []byte("root-fallback"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(projectDir, "escape.txt")); err != nil {
		t.Fatal(err)
	}

	h := newWorkspaceFileBridgeHandler(root, "user-1", 7, func(ws string) string {
		if ws == "ws-1" {
			return projectDir
		}
		return ""
	}, nil)

	doReq := func(method, user, gen, query string, body []byte) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, workspaceFileBridgePath+"?"+query, bytes.NewReader(body))
		if user != "" {
			req.Header.Set("X-Forwarded-User", user)
		}
		if gen != "" {
			req.Header.Set("X-Fusion-Runtime-Generation", gen)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	if rec := doReq(http.MethodGet, "other", "7", "workspaceId=ws-1&path=docs/spec.md", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 wrong user, got %d", rec.Code)
	}
	if rec := doReq(http.MethodGet, "user-1", "6", "workspaceId=ws-1&path=docs/spec.md", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 wrong generation, got %d", rec.Code)
	}
	if rec := doReq(http.MethodGet, "user-1", "7", "workspaceId=ws-1&path=docs/spec.md", nil); rec.Code != http.StatusOK || rec.Body.String() != "active-spec" {
		t.Fatalf("expected active dir read, got %d %q", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodGet, "user-1", "7", "workspaceId=ws-1&path=fallback.txt", nil); rec.Code != http.StatusOK || rec.Body.String() != "root-fallback" {
		t.Fatalf("expected root fallback read, got %d %q", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodPut, "user-1", "7", "workspaceId=ws-1&path=downloads/report.pdf", []byte("pdf-bytes")); rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 put, got %d", rec.Code)
	}
	saved, err := os.ReadFile(filepath.Join(projectDir, "downloads", "report.pdf"))
	if err != nil || string(saved) != "pdf-bytes" {
		t.Fatalf("saved mismatch: %q %v", string(saved), err)
	}
	for _, bad := range []string{"escape.txt", "../secret.txt", ".env", ".ssh/id_rsa", ".fusion/session.json", ".git/config"} {
		rec := doReq(http.MethodGet, "user-1", "7", "workspaceId=ws-1&path="+bad, nil)
		if rec.Code != http.StatusBadRequest && rec.Code != http.StatusForbidden {
			t.Fatalf("expected guard rejection for %q, got %d", bad, rec.Code)
		}
	}
	oversize := make([]byte, maxWorkspaceBridgeBytes+1)
	if rec := doReq(http.MethodPut, "user-1", "7", "workspaceId=ws-1&path=big.bin", oversize); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 oversize put, got %d", rec.Code)
	}
}
