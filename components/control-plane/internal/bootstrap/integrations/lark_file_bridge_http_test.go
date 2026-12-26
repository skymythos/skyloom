package integrations

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
)

type memoryBridgeFiles struct {
	localActive  bool
	localFiles   map[string][]byte
	s3Files      map[string][]byte
	sandboxFiles map[string][]byte
	personal     map[string][]byte
}

func (m *memoryBridgeFiles) HasActiveLocalWorkspace(context.Context, string) bool {
	return m.localActive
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
	if _, ok := m.sandboxFiles[ownerUserID+"|"+wsID+"|"+targetID+"|__hot"]; !ok {
		return errFileBridgeNotFound
	}
	m.sandboxFiles[ownerUserID+"|"+wsID+"|"+targetID+"|"+relPath] = append([]byte(nil), data...)
	return nil
}

func (m *memoryBridgeFiles) ReadSandboxFile(_ context.Context, ownerUserID, wsID, sandboxID, relPath string) ([]byte, error) {
	v, ok := m.personal[ownerUserID+"|"+wsID+"|"+sandboxID+"|"+relPath]
	if !ok {
		return nil, errFileBridgeNotFound
	}
	return v, nil
}

func (m *memoryBridgeFiles) WriteSandboxFile(_ context.Context, ownerUserID, wsID, sandboxID, relPath string, data []byte) error {
	m.personal[ownerUserID+"|"+wsID+"|"+sandboxID+"|"+relPath] = append([]byte(nil), data...)
	return nil
}

type stubPersonalSandboxRuntime struct {
	env developmentenvironment.Environment
	url string
	gen uint64
}

func (s stubPersonalSandboxRuntime) Get(context.Context, identity.Principal) (developmentenvironment.Environment, error) {
	return s.env, nil
}

func (s stubPersonalSandboxRuntime) ConversationWorkspaceEndpoint(context.Context, identity.Principal) (string, uint64, error) {
	return s.url, s.gen, nil
}

func TestLarkFileBridgeAuthIsolationAndProviders(t *testing.T) {
	store := &memoryBridgeFiles{
		localFiles: map[string][]byte{
			"user-1|dir-1|docs/hello.txt": []byte("local-data"),
			"user-1||docs/auto.txt":       []byte("local-auto"),
		},
		s3Files: map[string][]byte{
			"user-1|ws-1|run-1|artifacts|out.pdf":               []byte("pdf-bytes"),
			"user-1|ws-1|run-cold|inputs|inputs/attachments/a":  []byte("cold-input"),
			"user-1|ws-1|run-cold|artifacts|downloads/cold.pdf": []byte("cold-art"),
		},
		sandboxFiles: map[string][]byte{
			"user-1|ws-1|env-1|notes.md":                    []byte("sandbox-md"),
			"user-1|ws-1|run-hot|__hot":                     []byte("1"),
			"user-1|ws-1|run-hot|inputs/attachments/hot.md": []byte("hot-input"),
		},
		personal: map[string][]byte{
			"user-1|ws-1||cloud.txt": []byte("cloud-personal"),
		},
	}
	secret := strings.Repeat("s", 32)
	now := time.Unix(1700000000, 0).UTC()
	handler := LarkFileBridgeHandler(LarkFileBridgeConfig{
		Token:   secret,
		Local:   store,
		Managed: store,
		Sandbox: store,
		Now:     func() time.Time { return now },
	})
	sign := func(claims FileBridgeClaims) string {
		claims.ExpiresAtUnix = now.Add(5 * time.Minute).Unix()
		tok, err := SignFileBridgeToken(secret, claims)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	doReq := func(method, tok, ref, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/internal/v1/lark-file-bridge?ref="+ref, bytes.NewBufferString(body))
		r.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		return rec
	}

	tokUser := sign(FileBridgeClaims{OwnerUserID: "user-1", WorkspaceID: "ws-1", EnvironmentID: "env-1"})
	tokShared := sign(FileBridgeClaims{OwnerUserID: "user-1", WorkspaceID: "ws-1", Shared: true})
	tokDefault := sign(FileBridgeClaims{OwnerUserID: "user-1", WorkspaceID: "ws-1", EnvironmentID: "default"})
	tokHot := sign(FileBridgeClaims{OwnerUserID: "user-1", WorkspaceID: "ws-1", EnvironmentID: "default", ManagedRunID: "run-hot"})
	tokCold := sign(FileBridgeClaims{OwnerUserID: "user-1", WorkspaceID: "ws-1", EnvironmentID: "default", ManagedRunID: "run-cold"})

	if rec := doReq(http.MethodGet, tokUser, "local://dir-1/docs/hello.txt", ""); rec.Code != http.StatusOK || rec.Body.String() != "local-data" {
		t.Fatalf("local GET failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodGet, tokUser, "s3://run-1/artifacts/out.pdf", ""); rec.Code != http.StatusOK || rec.Body.String() != "pdf-bytes" {
		t.Fatalf("s3 GET failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodGet, tokUser, "notes.md", ""); rec.Code != http.StatusOK || rec.Body.String() != "sandbox-md" {
		t.Fatalf("explicit env GET failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodGet, tokDefault, "cloud.txt", ""); rec.Code != http.StatusOK || rec.Body.String() != "cloud-personal" {
		t.Fatalf("default cloud personal GET failed: %d %s", rec.Code, rec.Body.String())
	}
	store.localActive = true
	if rec := doReq(http.MethodGet, tokDefault, "docs/auto.txt", ""); rec.Code != http.StatusOK || rec.Body.String() != "local-auto" {
		t.Fatalf("default online localconnector GET failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodGet, tokHot, "inputs/attachments/hot.md", ""); rec.Code != http.StatusOK || rec.Body.String() != "hot-input" {
		t.Fatalf("managed hot relative GET failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodPut, tokHot, "downloads/out.txt", "hot-out"); rec.Code != http.StatusNoContent || string(store.sandboxFiles["user-1|ws-1|run-hot|downloads/out.txt"]) != "hot-out" {
		t.Fatalf("managed hot relative PUT failed: %d", rec.Code)
	}
	if rec := doReq(http.MethodGet, tokCold, "inputs/attachments/a", ""); rec.Code != http.StatusOK || rec.Body.String() != "cold-input" {
		t.Fatalf("managed cold input fallback failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodGet, tokCold, "downloads/cold.pdf", ""); rec.Code != http.StatusOK || rec.Body.String() != "cold-art" {
		t.Fatalf("managed cold artifact fallback failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodPut, tokCold, "downloads/new.pdf", "cold-new"); rec.Code != http.StatusNoContent || string(store.s3Files["user-1|ws-1|run-cold|artifacts|downloads/new.pdf"]) != "cold-new" {
		t.Fatalf("managed cold PUT fallback failed: %d", rec.Code)
	}
	if rec := doReq(http.MethodGet, tokHot, "s3://run-1/artifacts/out.pdf", ""); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 cross-run s3 GET, got %d", rec.Code)
	}
	if rec := doReq(http.MethodGet, tokHot, "local://dir-1/docs/hello.txt", ""); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 local access from managed run, got %d", rec.Code)
	}
	if rec := doReq(http.MethodGet, tokUser, "../.env", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on traversal/.env, got %d", rec.Code)
	}
	if rec := doReq(http.MethodGet, tokUser, ".ssh/id_rsa", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on .ssh/id_rsa, got %d", rec.Code)
	}
	if rec := doReq(http.MethodPut, tokShared, "local://dir-1/new.txt", "blocked"); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 in shared mode PUT, got %d", rec.Code)
	}
	if rec := doReq(http.MethodPut, tokUser, "local://dir-1/saved.txt", "saved-body"); rec.Code != http.StatusNoContent || string(store.localFiles["user-1|dir-1|saved.txt"]) != "saved-body" {
		t.Fatalf("saved mismatch: code=%d body=%q", rec.Code, string(store.localFiles["user-1|dir-1|saved.txt"]))
	}
}

func TestPersonalSandboxBridgeAdapterChecksOwnershipAndGeneration(t *testing.T) {
	var gotUser, gotGen, gotPath, gotWS string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser = r.Header.Get("X-Forwarded-User")
		gotGen = r.Header.Get("X-Fusion-Runtime-Generation")
		gotPath = r.URL.Query().Get("path")
		gotWS = r.URL.Query().Get("workspaceId")
		if r.Method == http.MethodPut {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_, _ = w.Write([]byte("hello-sandbox"))
	}))
	defer srv.Close()

	adapter := PersonalSandboxBridgeAdapter{
		Runtime: stubPersonalSandboxRuntime{
			env: developmentenvironment.Environment{ID: "env-user-1"},
			url: srv.URL,
			gen: 9,
		},
		ResolveUser: func(_ context.Context, userID string) (identity.Principal, error) {
			return identity.Principal{
				SubjectID:    userID,
				WorkspaceIDs: []string{"ws-1"},
				Memberships:  []iamMembership{{WorkspaceID: "ws-1", Role: identity.WorkspaceMember}},
			}, nil
		},
		Client: srv.Client(),
	}
	data, err := adapter.ReadSandboxFile(t.Context(), "user-1", "ws-1", "env-user-1", "docs/a.md")
	if err != nil || string(data) != "hello-sandbox" || gotUser != "user-1" || gotGen != "9" || gotPath != "docs/a.md" || gotWS != "ws-1" {
		t.Fatalf("unexpected read: data=%q err=%v user=%s gen=%s path=%s ws=%s", string(data), err, gotUser, gotGen, gotPath, gotWS)
	}
	if err = adapter.WriteSandboxFile(t.Context(), "user-1", "ws-1", "", "downloads/b.pdf", []byte("ok")); err != nil {
		t.Fatalf("unexpected write err: %v", err)
	}
	if _, err = adapter.ReadSandboxFile(t.Context(), "user-1", "ws-1", "other-env", "docs/a.md"); !errors.Is(err, errFileBridgeForbidden) {
		t.Fatalf("expected forbidden for mismatched sandbox ID, got %v", err)
	}
	if _, err = adapter.ReadSandboxFile(t.Context(), "user-1", "ws-other", "", "docs/a.md"); !errors.Is(err, errFileBridgeForbidden) {
		t.Fatalf("expected forbidden for unauthorized workspace, got %v", err)
	}
}

type iamMembership = identity.Membership
