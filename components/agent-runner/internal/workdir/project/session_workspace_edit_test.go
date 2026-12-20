package project

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/safefs"
)

func TestSessionFileEditingPreservesExternalChangesAndRejectsUnsafePaths(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	handler := newSessionWorkspaceHandler(root, "user-1")
	prepareSessionWorkspace(t, handler)
	attachTestEditor(t, root, handler)
	grant := testAcquireEdit(t, handler, "chat-conversation-1")
	sequence := 0
	base := filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "inputs")
	call := func(action, name, revision, content, destination string) *httptest.ResponseRecorder {
		t.Helper()
		value := sessionFileEditRequest{WorkspaceID: "workspace-1", ConversationID: "chat-conversation-1", Scope: "inputs", Action: action, Path: name, Revision: revision, ContentBase64: base64.StdEncoding.EncodeToString([]byte(content)), Destination: destination}
		sequence++
		body := testAuthorizedEditBody(t, value, grant, fmt.Sprintf("request-%d", sequence))
		request := authenticatedWorkspaceRequest(http.MethodPost, "/internal/v1/session-workspaces/file-edit")
		request.Body = io.NopCloser(bytes.NewReader(body))
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}
	created := call("create", "main.go", "", "initial", "")
	if created.Code != 200 {
		t.Fatal(created.Code, created.Body.String())
	}
	var result map[string]string
	_ = json.Unmarshal(created.Body.Bytes(), &result)
	read := httptest.NewRecorder()
	handler.ServeHTTP(read, authenticatedWorkspaceRequest(http.MethodGet, "/internal/v1/session-workspaces/file?workspaceId=workspace-1&conversationId=chat-conversation-1&scope=inputs&path=main.go&offset=0&limit=262144"))
	var snapshot sessionFileReadResponse
	_ = json.Unmarshal(read.Body.Bytes(), &snapshot)
	if snapshot.Revision == "" || snapshot.Revision != result["revision"] {
		t.Fatal("missing consistent revision")
	}
	saved := call("write", "main.go", snapshot.Revision, "edited", "")
	if saved.Code != 200 {
		t.Fatal(saved.Body.String())
	}
	if err := os.WriteFile(filepath.Join(base, "main.go"), []byte("agent change"), 0o640); err != nil {
		t.Fatal(err)
	}
	stale := call("write", "main.go", snapshot.Revision, "lost update", "")
	assertEditPhase(t, stale, "rejected", "file_changed")
	data, _ := os.ReadFile(filepath.Join(base, "main.go"))
	if string(data) != "agent change" {
		t.Fatal("external change overwritten")
	}
	for _, name := range []string{"../escape.go", ".git/config", ".fusion/session.json", "a/../../escape", "/tmp/file"} {
		if got := call("create", name, "", "bad", ""); got.Code != 400 {
			t.Fatalf("path %s status %d", name, got.Code)
		}
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(base, "link")); err != nil {
		t.Fatal(err)
	}
	if got := call("create", "link/escape", "", "bad", ""); got.Code != 400 {
		t.Fatal(got.Code)
	}
	assertEditPhase(t, call("create", "main.go", "", "overwrite", ""), "rejected", "destination_exists")
	if got := call("write", "main.go", contentRevision(data), strings.Repeat("x", maxSessionFileChunk+1), ""); got.Code != 400 {
		t.Fatal(got.Code)
	}
	if got := call("rename", "main.go", contentRevision(data), "", "renamed.go"); got.Code != 200 {
		t.Fatal(got.Body.String())
	}
	if got := call("delete", "renamed.go", contentRevision(data), "", ""); got.Code != 200 {
		t.Fatal(got.Body.String())
	}
	if _, err := os.Stat(filepath.Join(base, "renamed.go")); !os.IsNotExist(err) {
		t.Fatal("delete did not remove file")
	}
	if got := call("mkdir", "directory", "", "", ""); got.Code != 200 {
		t.Fatal(got.Body.String())
	}
	if err := os.WriteFile(filepath.Join(base, "directory", "keep"), []byte("keep"), 0o640); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(filepath.Join(base, "directory"))
	assertEditPhase(t, call("delete", "directory", directoryRevision(info), "", ""), "rejected", "directory_not_empty")
	request := authenticatedWorkspaceRequest(http.MethodPost, "/internal/v1/session-workspaces/file-edit")
	request.Header.Set("X-Forwarded-User", "another-user")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != 403 {
		t.Fatal(response.Code)
	}
}

func TestSessionFileUploadSupportsBinaryCreateOverwriteAndLimits(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	handler := newSessionWorkspaceHandler(root, "user-1")
	prepareSessionWorkspace(t, handler)
	attachTestEditor(t, root, handler)
	grant := testAcquireEdit(t, handler, "chat-conversation-1")
	sequence := 0
	base := filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "inputs")
	call := func(scope, name, revision string, content []byte) *httptest.ResponseRecorder {
		t.Helper()
		value := sessionFileEditRequest{WorkspaceID: "workspace-1", ConversationID: "chat-conversation-1", Scope: scope, Action: "upload", Path: name, Revision: revision, ContentBase64: base64.StdEncoding.EncodeToString(content)}
		sequence++
		body := testAuthorizedEditBody(t, value, grant, fmt.Sprintf("request-%d", sequence))
		request := authenticatedWorkspaceRequest(http.MethodPost, "/internal/v1/session-workspaces/file-edit")
		request.Body = io.NopCloser(bytes.NewReader(body))
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}
	initial := bytes.Repeat([]byte{0, 0xff, 0x01, 0x80}, maxSessionFileUpload/4)
	created := call("inputs", "binary.dat", "", initial)
	if created.Code != http.StatusOK {
		t.Fatalf("create status=%d body=%s", created.Code, created.Body.String())
	}
	var result map[string]string
	_ = json.Unmarshal(created.Body.Bytes(), &result)
	if result["revision"] != contentRevision(initial) {
		t.Fatalf("create revision=%q", result["revision"])
	}
	read := httptest.NewRecorder()
	handler.ServeHTTP(read, authenticatedWorkspaceRequest(http.MethodGet, "/internal/v1/session-workspaces/file?workspaceId=workspace-1&conversationId=chat-conversation-1&scope=inputs&path=binary.dat&offset=0&limit=1"))
	var snapshot sessionFileReadResponse
	_ = json.Unmarshal(read.Body.Bytes(), &snapshot)
	if read.Code != http.StatusOK || snapshot.Revision != result["revision"] || snapshot.EOF {
		t.Fatalf("chunk read status=%d revision=%q eof=%v", read.Code, snapshot.Revision, snapshot.EOF)
	}
	assertEditPhase(t, call("inputs", "binary.dat", "", []byte("collision")), "rejected", "destination_exists")
	replacement := []byte{0, 2, 0, 3}
	assertEditPhase(t, call("inputs", "binary.dat", "stale", replacement), "rejected", "file_changed")
	if got := call("inputs", "binary.dat", result["revision"], replacement); got.Code != http.StatusOK {
		t.Fatalf("overwrite status=%d body=%s", got.Code, got.Body.String())
	}
	stored, err := os.ReadFile(filepath.Join(base, "binary.dat"))
	if err != nil || !bytes.Equal(stored, replacement) {
		t.Fatalf("stored=%v err=%v", stored, err)
	}
	entries, err := os.ReadDir(base)
	if err != nil || len(entries) != 1 || entries[0].Name() != "binary.dat" {
		t.Fatalf("upload left staging entries: %v, %v", entries, err)
	}
	for _, scope := range []string{"project", "repositories", "unknown"} {
		if got := call(scope, "binary.dat", "", replacement); got.Code != http.StatusBadRequest {
			t.Fatalf("scope %q status=%d", scope, got.Code)
		}
	}
	if got := call("inputs", "too-large.dat", "", make([]byte, maxSessionFileUpload+1)); got.Code != http.StatusBadRequest {
		t.Fatalf("oversize status=%d", got.Code)
	}
	if got := call("inputs", "../escape", "", replacement); got.Code != http.StatusBadRequest {
		t.Fatalf("unsafe path status=%d", got.Code)
	}
	outside := t.TempDir()
	if err = os.Symlink(outside, filepath.Join(base, "link")); err != nil {
		t.Fatal(err)
	}
	if got := call("inputs", "link/escape", "", replacement); got.Code != http.StatusBadRequest {
		t.Fatalf("symlink status=%d", got.Code)
	}
}

type editStagingWithoutReopen struct{ editFileSystem }

func (editStagingWithoutReopen) Open(string) (*os.File, error) { return nil, fs.ErrPermission }

func TestEditStagingCleanupPreservesReplacement(t *testing.T) {
	directory := t.TempDir()
	root, err := safefs.Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	name, planned, original, err := prepareEditObject(editStagingWithoutReopen{root}, fileIntent{Action: "upload", Path: "file"}, []byte("original"), ".fusion-edit-before")
	if err != nil {
		t.Fatal(err)
	}
	if err := root.Rename(name, "retained"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, name), []byte("replacement"), 0o600); err != nil {
		t.Fatal(err)
	}
	replacement, err := inspectFile(root, name)
	if err != nil || replacement.Identity == planned.Identity || planned.Revision != contentRevision([]byte("original")) || planned.Size != 8 {
		t.Fatalf("planned evidence lost the original object: %v", err)
	}
	if err := cleanEditObject(root, name, original); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("replacement cleanup: %v", err)
	}
	content, err := root.ReadFile(name)
	if err != nil || string(content) != "replacement" {
		t.Fatalf("cleanup changed replacement: %q %v", content, err)
	}
}
