package project

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/state"
	edit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
	material "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/material/v1"
)

func materialWorkspace(t *testing.T) (string, *sessionWorkspaceHandler, *WorkspaceEditor) {
	t.Helper()
	root := t.TempDir()
	handler := newSessionWorkspaceHandler(root, "user-1").(*sessionWorkspaceHandler)
	prepareSessionWorkspace(t, handler)
	editor, err := OpenWorkspaceEditor(t.Context(), root, 7)
	if err != nil {
		t.Fatal(err)
	}
	handler.editor = editor
	t.Cleanup(func() {
		if err := editor.Close(); err != nil {
			t.Error(err)
		}
	})
	return root, handler, editor
}
func materialRequest(content string) material.ImportRequest {
	return material.ImportRequest{WorkspaceID: "workspace-1", ConversationID: "chat-conversation-1", InputID: "input", AttachmentID: "attachment", Extension: ".pdf", ContentBase64: base64.StdEncoding.EncodeToString([]byte(content)), ContentDigest: contentRevision([]byte(content))}
}
func sendMaterial(t *testing.T, h http.Handler, q material.ImportRequest) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	request := authenticatedWorkspaceRequest(http.MethodPost, "/internal/v1/session-workspaces/material-import")
	request.Body = ioNopBytes(raw)
	response := httptest.NewRecorder()
	h.ServeHTTP(response, request)
	return response
}
func materialDiskPath(root string) string {
	return filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "inputs", "group-materials", "input", "attachment.pdf")
}
func TestMaterialPreparationWithoutSourcePreservesCompatibility(t *testing.T) {
	t.Parallel()
	root, h, _ := materialWorkspace(t)
	q := materialRequest("body")
	for _, expected := range []string{"created", "present"} {
		response := sendMaterial(t, h, q)
		var result material.ImportResult
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &result) != nil || result.State != expected {
			t.Fatal(response.Code, response.Body.String())
		}
	}
	data, err := os.ReadFile(materialDiskPath(root))
	if err != nil || string(data) != "body" {
		t.Fatal(string(data), err)
	}
	response := sendMaterial(t, h, materialRequest("different"))
	if response.Code != http.StatusConflict {
		t.Fatal(response.Code, response.Body.String())
	}
}
func TestMaterialPreparationAllowsIndependentUnknown(t *testing.T) {
	t.Parallel()
	_, h, e := materialWorkspace(t)
	resource := state.WorkspaceResource{ID: "resource", Path: "/resource", Identity: "identity", Generation: 1, SourceFence: "source"}
	if err := e.Store().RegisterWorkspaceResource(t.Context(), resource); err != nil {
		t.Fatal(err)
	}
	if response := sendMaterial(t, h, materialRequest("body")); response.Code != http.StatusOK {
		t.Fatal(response.Code, response.Body.String())
	}
	receipt := state.WorkspaceFileReceipt{ResourceID: resource.ID, RequestID: "pending", HolderID: "holder", Generation: 1, Digest: "digest", Intent: json.RawMessage(`{}`)}
	receipt, _, err := e.Store().ReserveWorkspaceFile(t.Context(), receipt, "", "source", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	receipt.Phase = edit.PhaseApplying
	if err = e.Store().AdvanceWorkspaceFile(t.Context(), receipt, edit.PhaseReserved, time.Now()); err != nil {
		t.Fatal(err)
	}
	receipt.Phase = edit.PhaseUnknown
	if err = e.Store().AdvanceWorkspaceFile(t.Context(), receipt, edit.PhaseApplying, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err = e.Store().InvalidateWorkspaceGrants(t.Context()); err != nil {
		t.Fatal(err)
	}
	if response := sendMaterial(t, h, materialRequest("body")); response.Code != http.StatusOK {
		t.Fatal(response.Code, response.Body.String())
	}
}
func TestMaterialPreparationRejectsSymlinksAndInvalidInput(t *testing.T) {
	t.Parallel()
	for _, which := range []string{"group", "input", "target"} {
		t.Run(which, func(t *testing.T) {
			root, h, _ := materialWorkspace(t)
			destination := materialDiskPath(root)
			switch which {
			case "group":
				destination = filepath.Dir(filepath.Dir(destination))
			case "input":
				destination = filepath.Dir(destination)
			}
			if err := os.MkdirAll(filepath.Dir(destination), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(t.TempDir(), destination); err != nil {
				t.Fatal(err)
			}
			if response := sendMaterial(t, h, materialRequest("body")); response.Code != http.StatusConflict {
				t.Fatal(response.Code, response.Body.String())
			}
		})
	}
	_, h, _ := materialWorkspace(t)
	for _, change := range []func(*material.ImportRequest){func(q *material.ImportRequest) { q.InputID = "../other" }, func(q *material.ImportRequest) { q.Extension = ".sh" }, func(q *material.ImportRequest) { q.ContentDigest = "wrong" }, func(q *material.ImportRequest) { q.AttachmentID = ".." }} {
		q := materialRequest("body")
		change(&q)
		if response := sendMaterial(t, h, q); response.Code != http.StatusBadRequest {
			t.Fatal(response.Code, response.Body.String())
		}
	}
}
func TestMaterialPreparationConcurrentRetryNeverOverwrites(t *testing.T) {
	t.Parallel()
	root, h, _ := materialWorkspace(t)
	var wg sync.WaitGroup
	responses := make(chan int, 4)
	for range 4 {
		wg.Go(func() { responses <- sendMaterial(t, h, materialRequest("original")).Code })
	}
	wg.Wait()
	close(responses)
	for code := range responses {
		if code != http.StatusOK {
			t.Fatal(code)
		}
	}
	path := materialDiskPath(root)
	if err := os.WriteFile(path, []byte("external update"), 0600); err != nil {
		t.Fatal(err)
	}
	if response := sendMaterial(t, h, materialRequest("original")); response.Code != http.StatusConflict {
		t.Fatal(response.Code, response.Body.String())
	}
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(data, []byte("external update")) {
		t.Fatal(string(data), err)
	}
}

func TestMaterialPresentRetryRequiresDurability(t *testing.T) {
	t.Parallel()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	file, err := root.Create("material.pdf")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.Write([]byte("body")); err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	failure := os.ErrPermission
	present, err := materialPresentSync(root, "material.pdf", contentRevision([]byte("body")), func() error { return failure })
	if present || !errors.Is(err, failure) {
		t.Fatal(present, err)
	}
	present, err = materialPresent(root, "material.pdf", contentRevision([]byte("body")))
	if !present || err != nil {
		t.Fatal(present, err)
	}
}

func TestMaterialPreparationRejectsAuthorityAndGenericEditing(t *testing.T) {
	t.Parallel()
	_, h, _ := materialWorkspace(t)
	for _, tc := range []struct {
		method, body, user, generation string
		status                         int
	}{
		{http.MethodGet, "{}", "user-1", "7", http.StatusMethodNotAllowed},
		{http.MethodPost, `{"path":"outside","action":"write"}`, "user-1", "7", http.StatusBadRequest},
		{http.MethodPost, "{}", "other", "7", http.StatusForbidden},
		{http.MethodPost, "{}", "user-1", "6", http.StatusForbidden},
	} {
		req := authenticatedWorkspaceRequest(tc.method, "/internal/v1/session-workspaces/material-import")
		req.Header.Set("X-Forwarded-User", tc.user)
		req.Header.Set("X-Fusion-Runtime-Generation", tc.generation)
		req.Body = ioNopBytes([]byte(tc.body))
		response := httptest.NewRecorder()
		h.ServeHTTP(response, req)
		if response.Code != tc.status {
			t.Fatal(response.Code, response.Body.String())
		}
	}
	if response := sendMaterial(t, h, materialRequest("body")); response.Code != http.StatusOK {
		t.Fatal("file API required writer")
	}
}

func TestMaterialPreparationMissingInputsAndClosedAuthority(t *testing.T) {
	t.Parallel()
	root, h, e := materialWorkspace(t)
	if err := os.Remove(filepath.Dir(filepath.Dir(filepath.Dir(materialDiskPath(root))))); err != nil {
		t.Fatal(err)
	}
	if response := sendMaterial(t, h, materialRequest("body")); response.Code == http.StatusOK {
		t.Fatal("missing scope accepted")
	}
	e.mu.Lock()
	e.closed = true
	e.mu.Unlock()
	if response := sendMaterial(t, h, materialRequest("body")); response.Code != http.StatusConflict {
		t.Fatal(response.Code, response.Body.String())
	}
}

func TestMaterialAtomicPublishAndChangedObject(t *testing.T) {
	t.Parallel()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if err = publishMaterial(root, "target", []byte("original")); err != nil {
		t.Fatal(err)
	}
	if err = publishMaterial(root, "target", []byte("replacement")); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	before, err := root.Stat("target")
	if err != nil {
		t.Fatal(err)
	}
	if err = root.Rename("target", "old"); err != nil {
		t.Fatal(err)
	}
	if err = publishMaterial(root, "target", []byte("new object")); err != nil {
		t.Fatal(err)
	}
	if _, err = openMaterialFile(root, "target", before); err == nil {
		t.Fatal("rebound object accepted")
	}
	if _, err = openMaterialDirectory(root, "target", false); err == nil {
		t.Fatal("file used as directory")
	}
	if _, err = openMaterialDirectory(root, "missing", false); err == nil {
		t.Fatal("missing directory accepted")
	}
	if err = createMaterialDirectory(root, "target/child"); err == nil {
		t.Fatal("non-directory parent accepted")
	}
	directory, err := root.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	names, err := directory.Readdirnames(-1)
	_ = directory.Close()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if strings.HasPrefix(name, ".fusion-edit-") {
			t.Fatal("temporary leaked", name)
		}
	}
}
