package integrations

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type memoryBridgeFiles struct {
	localFiles   map[string][]byte
	s3Files      map[string][]byte
	sandboxFiles map[string][]byte
}

func (m *memoryBridgeFiles) ReadWorkspaceFile(_ context.Context, userID, dirID, relPath string) ([]byte, error) {
	v, ok := m.localFiles[userID+"|"+dirID+"|"+relPath]
	if !ok {
		return nil, errFileBridgeNotFound
	}
	return v, nil
}

func (m *memoryBridgeFiles) WriteWorkspaceFile(_ context.Context, userID, dirID, relPath string, data []byte) error {
	m.localFiles[userID+"|"+dirID+"|"+relPath] = append([]byte(nil), data...)
	return nil
}

func (m *memoryBridgeFiles) ReadManagedS3File(_ context.Context, ownerUserID, wsID, runID, layer, relPath string) ([]byte, error) {
	v, ok := m.s3Files[ownerUserID+"|"+wsID+"|"+runID+"|"+layer+"|"+relPath]
	if !ok {
		return nil, errFileBridgeNotFound
	}
	return v, nil
}

func (m *memoryBridgeFiles) WriteManagedS3File(_ context.Context, ownerUserID, wsID, runID, layer, relPath string, data []byte) error {
	m.s3Files[ownerUserID+"|"+wsID+"|"+runID+"|"+layer+"|"+relPath] = append([]byte(nil), data...)
	return nil
}

func (m *memoryBridgeFiles) ReadManagedSandboxFile(_ context.Context, ownerUserID, wsID, targetID, relPath string) ([]byte, error) {
	v, ok := m.sandboxFiles[ownerUserID+"|"+wsID+"|"+targetID+"|"+relPath]
	if !ok {
		return nil, errFileBridgeNotFound
	}
	return v, nil
}

func (m *memoryBridgeFiles) WriteManagedSandboxFile(_ context.Context, ownerUserID, wsID, targetID, relPath string, data []byte) error {
	m.sandboxFiles[ownerUserID+"|"+wsID+"|"+targetID+"|"+relPath] = append([]byte(nil), data...)
	return nil
}

func TestLarkFileBridgeAuthIsolationAndProviders(t *testing.T) {
	store := &memoryBridgeFiles{
		localFiles:   map[string][]byte{"user-1|dir-1|docs/hello.txt": []byte("local-data")},
		s3Files:      map[string][]byte{"user-1|ws-1|run-1|artifacts|out.pdf": []byte("pdf-bytes")},
		sandboxFiles: map[string][]byte{"user-1|ws-1|env-1|notes.md": []byte("sandbox-md")},
	}
	secret := strings.Repeat("s", 32)
	now := time.Unix(1700000000, 0).UTC()
	handler := LarkFileBridgeHandler(LarkFileBridgeConfig{
		Token:   secret,
		Local:   store,
		Managed: store,
		Now:     func() time.Time { return now },
	})
	tokUser, err := SignFileBridgeToken(secret, FileBridgeClaims{
		OwnerUserID:   "user-1",
		WorkspaceID:   "ws-1",
		EnvironmentID: "env-1",
		ExpiresAtUnix: now.Add(5 * time.Minute).Unix(),
	})
	if err != nil {
		t.Fatal(err)
	}
	tokShared, err := SignFileBridgeToken(secret, FileBridgeClaims{
		OwnerUserID:   "user-1",
		WorkspaceID:   "ws-1",
		Shared:        true,
		ExpiresAtUnix: now.Add(5 * time.Minute).Unix(),
	})
	if err != nil {
		t.Fatal(err)
	}

	reqGet := func(tok, ref string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/internal/v1/lark-file-bridge?ref="+ref, nil)
		r.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		return rec
	}

	if rec := reqGet(tokUser, "local://dir-1/docs/hello.txt"); rec.Code != http.StatusOK || rec.Body.String() != "local-data" {
		t.Fatalf("local GET failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := reqGet(tokUser, "s3://run-1/artifacts/out.pdf"); rec.Code != http.StatusOK || rec.Body.String() != "pdf-bytes" {
		t.Fatalf("s3 GET failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := reqGet(tokUser, "notes.md"); rec.Code != http.StatusOK || rec.Body.String() != "sandbox-md" {
		t.Fatalf("default env GET failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := reqGet(tokUser, "../.env"); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on traversal/.env, got %d", rec.Code)
	}
	if rec := reqGet(tokUser, ".ssh/id_rsa"); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on .ssh/id_rsa, got %d", rec.Code)
	}

	putShared := httptest.NewRequest(http.MethodPut, "/internal/v1/lark-file-bridge?ref=local://dir-1/new.txt", bytes.NewBufferString("blocked"))
	putShared.Header.Set("Authorization", "Bearer "+tokShared)
	recShared := httptest.NewRecorder()
	handler.ServeHTTP(recShared, putShared)
	if recShared.Code != http.StatusForbidden {
		t.Fatalf("expected 403 in shared mode PUT, got %d", recShared.Code)
	}

	putOK := httptest.NewRequest(http.MethodPut, "/internal/v1/lark-file-bridge?ref=local://dir-1/saved.txt", bytes.NewBufferString("saved-body"))
	putOK.Header.Set("Authorization", "Bearer "+tokUser)
	recOK := httptest.NewRecorder()
	handler.ServeHTTP(recOK, putOK)
	if recOK.Code != http.StatusNoContent {
		t.Fatalf("expected 204 on PUT, got %d", recOK.Code)
	}
	if got := string(store.localFiles["user-1|dir-1|saved.txt"]); got != "saved-body" {
		t.Fatalf("saved mismatch: %q", got)
	}
}
