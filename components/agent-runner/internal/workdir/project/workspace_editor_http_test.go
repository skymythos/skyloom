package project

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

func editTestWorkspace(t *testing.T) (string, http.Handler, *WorkspaceEditor, workspaceedit.Control) {
	t.Helper()
	root := t.TempDir()
	handler := newSessionWorkspaceHandler(root, "user-1")
	prepareSessionWorkspace(t, handler)
	editor := attachTestEditor(t, root, handler)
	return root, handler, editor, testAcquireEdit(t, handler, "chat-conversation-1")
}

func submitTestEdit(t *testing.T, handler http.Handler, grant workspaceedit.Control, id, action, name, revision, content, destination string) *httptest.ResponseRecorder {
	t.Helper()
	value := sessionFileEditRequest{WorkspaceID: "workspace-1", ConversationID: "chat-conversation-1", Scope: "inputs", Action: action, Path: name, Revision: revision, ContentBase64: base64.StdEncoding.EncodeToString([]byte(content)), Destination: destination}
	raw := testAuthorizedEditBody(t, value, grant, id)
	request := authenticatedWorkspaceRequest(http.MethodPost, "/internal/v1/session-workspaces/file-edit")
	request.Body = ioNopBytes(raw)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestWorkspaceReceiptResponseLossReplayNeverRewritesDisk(t *testing.T) {
	t.Parallel()
	root, handler, _, grant := editTestWorkspace(t)
	first := submitTestEdit(t, handler, grant, "stable-create", "create", "stable.txt", "", "original", "")
	original := assertEditPhase(t, first, "completed", "")
	file := filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "inputs", "stable.txt")
	if err := os.WriteFile(file, []byte("later external value"), 0600); err != nil {
		t.Fatal(err)
	}
	replay := submitTestEdit(t, handler, grant, "stable-create", "create", "stable.txt", "", "original", "")
	recovered := assertEditPhase(t, replay, "completed", "")
	data, err := os.ReadFile(file)
	if err != nil || string(data) != "later external value" || original.Revision != recovered.Revision {
		t.Fatalf("replayed filesystem effect: %q %v", data, err)
	}
	conflict := submitTestEdit(t, handler, grant, "stable-create", "create", "stable.txt", "", "different", "")
	if conflict.Code != http.StatusConflict {
		t.Fatalf("same ID different digest accepted: %d %s", conflict.Code, conflict.Body.String())
	}
}

func TestWorkspaceControlDoesNotRequireExclusiveGrant(t *testing.T) {
	t.Parallel()
	_, handler, _, control := editTestWorkspace(t)
	for _, action := range []string{"acquire", "renew", "release"} {
		response, _ := testEditControl(t, handler, "chat-conversation-1", "client-1", action, control)
		if response.Code != http.StatusConflict || !bytes.Contains(response.Body.Bytes(), []byte("control_not_required")) {
			t.Fatalf("%s: %d %s", action, response.Code, response.Body.String())
		}
	}
	assertEditPhase(t, submitTestEdit(t, handler, control, "without-grant", "create", "ordinary", "", "value", ""), "completed", "")
}

func TestWorkspaceOwnerPreventsSecondAuthorityAndReopensDurableReceipt(t *testing.T) {
	root := t.TempDir()
	handler := newSessionWorkspaceHandler(root, "user-1")
	prepareSessionWorkspace(t, handler)
	editor, err := OpenWorkspaceEditor(t.Context(), root, 7)
	if err != nil {
		t.Fatal(err)
	}
	if second, openErr := OpenWorkspaceEditor(t.Context(), root, 7); openErr == nil {
		_ = second.Close()
		t.Fatal("second authority acquired owner")
	}
	handler.(*sessionWorkspaceHandler).editor = editor
	grant := testAcquireEdit(t, handler, "chat-conversation-1")
	assertEditPhase(t, submitTestEdit(t, handler, grant, "durable", "create", "receipt.txt", "", "durable", ""), "completed", "")
	if err = editor.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenWorkspaceEditor(t.Context(), root, 7)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	handler.(*sessionWorkspaceHandler).editor = reopened
	response := testEditHTTP(t, handler, http.MethodGet, "file-edit-status?workspaceId=workspace-1&conversationId=chat-conversation-1&clientId=client-1&scope=inputs&requestId=durable", nil)
	assertEditPhase(t, response, "completed", "")
	replay := submitTestEdit(t, handler, grant, "durable", "create", "receipt.txt", "", "durable", "")
	assertEditPhase(t, replay, "completed", "")
}

func TestWorkspaceSixActionsCommitDurableCompletedReceipts(t *testing.T) {
	t.Parallel()
	root, handler, _, grant := editTestWorkspace(t)
	created := assertEditPhase(t, submitTestEdit(t, handler, grant, "create", "create", "file", "", "one", ""), "completed", "")
	changed := assertEditPhase(t, submitTestEdit(t, handler, grant, "write", "write", "file", created.Revision, "two", ""), "completed", "")
	assertEditPhase(t, submitTestEdit(t, handler, grant, "mkdir", "mkdir", "folder", "", "", ""), "completed", "")
	renamed := assertEditPhase(t, submitTestEdit(t, handler, grant, "rename", "rename", "file", changed.Revision, "", "folder/moved"), "completed", "")
	if renamed.Path != "folder/moved" {
		t.Fatal(renamed)
	}
	binary := string([]byte{0, 255, 2})
	assertEditPhase(t, submitTestEdit(t, handler, grant, "upload", "upload", "binary", "", binary, ""), "completed", "")
	assertEditPhase(t, submitTestEdit(t, handler, grant, "delete", "delete", "folder/moved", renamed.Revision, "", ""), "completed", "")
	base := filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "inputs")
	info, err := os.Stat(filepath.Join(base, "folder"))
	if err != nil {
		t.Fatal(err)
	}
	assertEditPhase(t, submitTestEdit(t, handler, grant, "delete-empty-directory", "delete", "folder", directoryRevision(info), "", ""), "completed", "")
	data, err := os.ReadFile(filepath.Join(base, "binary"))
	if err != nil || string(data) != binary {
		t.Fatalf("binary upload: %v %v", data, err)
	}
	if _, err = os.Stat(filepath.Join(base, "folder")); !os.IsNotExist(err) {
		t.Fatal("empty directory not deleted")
	}
}

func TestWorkspaceArtifactUploadWritesOnlyArtifactsAndChecksRevision(t *testing.T) {
	t.Parallel()
	root, handler, _, grant := editTestWorkspace(t)
	binary := []byte{0, 0xff, 0x7f, 0x01}
	upload := func(id, revision string, content []byte) *httptest.ResponseRecorder {
		t.Helper()
		value := sessionFileEditRequest{
			WorkspaceID: "workspace-1", ConversationID: "chat-conversation-1", Scope: "artifacts",
			Action: "upload", Path: "result.bin", Revision: revision,
			ContentBase64: base64.StdEncoding.EncodeToString(content),
		}
		request := authenticatedWorkspaceRequest(http.MethodPost, "/internal/v1/session-workspaces/file-edit")
		request.Body = ioNopBytes(testAuthorizedEditBody(t, value, grant, id))
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}

	created := assertEditPhase(t, upload("artifact-create", "", binary), "completed", "")
	artifact := filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "artifacts", "result.bin")
	input := filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "inputs", "result.bin")
	data, err := os.ReadFile(artifact)
	if err != nil || !bytes.Equal(data, binary) || created.Revision != contentRevision(binary) {
		t.Fatalf("artifact upload data=%v revision=%q err=%v", data, created.Revision, err)
	}
	if _, err := os.Stat(input); !os.IsNotExist(err) {
		t.Fatalf("artifact upload modified inputs: %v", err)
	}

	assertEditPhase(t, upload("artifact-stale", "wrong-revision", []byte("replacement")), "rejected", "file_changed")
	data, err = os.ReadFile(artifact)
	if err != nil || !bytes.Equal(data, binary) {
		t.Fatalf("stale upload changed artifact: %v %v", data, err)
	}
}

func TestWorkspaceFileAPIMutexDoesNotTurnQueryIntoLease(t *testing.T) {
	t.Parallel()
	_, handler, editor, _ := editTestWorkspace(t)
	editor.mu.Lock()
	response := testEditHTTP(t, handler, http.MethodGet, "edit-control?workspaceId=workspace-1&conversationId=chat-conversation-1&clientId=client-1", nil)
	editor.mu.Unlock()
	if response.Code != http.StatusOK || !bytes.Contains(response.Body.Bytes(), []byte(`"state":"ready"`)) {
		t.Fatal(response.Body.String())
	}
}

func TestWorkspaceEditRejectsUnboundProjectScope(t *testing.T) {
	t.Parallel()
	root, handler, _, grant := editTestWorkspace(t)
	value := sessionFileEditRequest{WorkspaceID: "workspace-1", ConversationID: "chat-conversation-1", Scope: "project", Action: "create", Path: "outside-product-scopes", ContentBase64: base64.StdEncoding.EncodeToString([]byte("unexpected"))}
	raw := testAuthorizedEditBody(t, value, grant, "unbound-project")
	request := authenticatedWorkspaceRequest(http.MethodPost, "/internal/v1/session-workspaces/file-edit")
	request.Body = ioNopBytes(raw)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("unbound project edit admitted: %d %s", response.Code, response.Body.String())
	}
	if _, err := os.Stat(filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "outside-product-scopes")); !os.IsNotExist(err) {
		t.Fatal("unbound project scope modified session root")
	}
}

func TestWorkspaceTextWriteCannotReplaceOversizedSource(t *testing.T) {
	t.Parallel()
	root, handler, _, grant := editTestWorkspace(t)
	file := filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "inputs", "large")
	content := bytes.Repeat([]byte("a"), maxSessionFileChunk+1)
	if err := os.WriteFile(file, content, 0600); err != nil {
		t.Fatal(err)
	}
	response := submitTestEdit(t, handler, grant, "large-text", "write", "large", contentRevision(content), "replacement", "")
	assertEditPhase(t, response, "rejected", "invalid")
	current, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(current, content) {
		t.Fatalf("oversized source was truncated: %v", err)
	}
}

func TestWorkspaceForgedGenerationSourceAndGrantNeverMutateFile(t *testing.T) {
	t.Parallel()
	root, handler, _, grant := editTestWorkspace(t)
	value := sessionFileEditRequest{WorkspaceID: "workspace-1", ConversationID: "chat-conversation-1", Scope: "inputs", Action: "create", Path: "forged", ContentBase64: base64.StdEncoding.EncodeToString([]byte("unexpected"))}
	for _, field := range []string{"generation", "sourceFence"} {
		raw := testAuthorizedEditBody(t, value, grant, "forged-"+field)
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatal(err)
		}
		if field == "generation" || field == "fence" {
			body[field] = 999
		} else {
			body[field] = "forged"
		}
		response := testEditHTTP(t, handler, http.MethodPost, "file-edit", body)
		if response.Code != http.StatusConflict {
			t.Fatalf("forged %s admitted: %d %s", field, response.Code, response.Body.String())
		}
	}
	if _, err := os.Stat(filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "inputs", "forged")); !os.IsNotExist(err) {
		t.Fatal("forged edit wrote a file")
	}
}

func TestControlledHandlerEditsWithoutIsolationAdmission(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	reader := newSessionWorkspaceHandler(root, "user-1")
	prepareSessionWorkspace(t, reader)
	editor, err := OpenWorkspaceEditor(t.Context(), root, 7)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = editor.Close() }()
	handler := NewControlledProjectSessionWorkspaceHandler(root, "user-1", nil, editor, nil)
	query := testEditHTTP(t, handler, http.MethodGet, "edit-control?workspaceId=workspace-1&conversationId=chat-conversation-1&clientId=client-1", nil)
	var control workspaceedit.Control
	if query.Code != http.StatusOK || json.Unmarshal(query.Body.Bytes(), &control) != nil || control.State != "ready" {
		t.Fatalf("file API required writer isolation: %d %s", query.Code, query.Body.String())
	}
	response, _ := testEditControl(t, handler, "chat-conversation-1", "client-1", "acquire", workspaceedit.Control{})
	if response.Code < 400 {
		t.Fatal("unsupported isolation acquired control")
	}
}

func TestWorkspaceInternalTemporaryObjectsStayOutsideBusinessFileAPI(t *testing.T) {
	t.Parallel()
	root, handler, _, grant := editTestWorkspace(t)
	base := filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "inputs")
	temporary := ".fusion-edit-retained-after-crash"
	for _, name := range []string{temporary, ".user-hidden"} {
		if err := os.WriteFile(filepath.Join(base, name), []byte("retained"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	listed := testEditHTTP(t, handler, http.MethodGet, "files?workspaceId=workspace-1&conversationId=chat-conversation-1&scope=inputs", nil)
	if listed.Code != http.StatusOK || bytes.Contains(listed.Body.Bytes(), []byte(temporary)) || !bytes.Contains(listed.Body.Bytes(), []byte(".user-hidden")) {
		t.Fatalf("internal temporary file exposed or ordinary dotfile hidden: %d %s", listed.Code, listed.Body.String())
	}
	read := testEditHTTP(t, handler, http.MethodGet, "file?workspaceId=workspace-1&conversationId=chat-conversation-1&scope=inputs&path="+temporary+"&offset=0&limit=32", nil)
	if read.Code != http.StatusBadRequest && read.Code != http.StatusNotFound {
		t.Fatalf("temporary read exposed: %d %s", read.Code, read.Body.String())
	}
	changed := submitTestEdit(t, handler, grant, "reserved-temp", "write", temporary, contentRevision([]byte("retained")), "corrupted", "")
	if changed.Code != http.StatusBadRequest {
		t.Fatalf("temporary edit admitted: %d %s", changed.Code, changed.Body.String())
	}
	data, err := os.ReadFile(filepath.Join(base, temporary))
	if err != nil || string(data) != "retained" {
		t.Fatalf("temporary identity/evidence corrupted: %q %v", data, err)
	}
}

func TestRebindEphemeralWorkspaceResourcesUnblocksSessionUploadAndPreservesRuntimeCheck(t *testing.T) {
	t.Parallel()
	root, handler, editor, _ := editTestWorkspace(t)
	// 先模拟上次容器启动时记录下的虚拟 inode，使其与当前目录身份不一致。
	if err := editor.Store().RebindEphemeralWorkspaceResources(t.Context(), func(string) (string, bool) {
		return "54:34:2147483648", true
	}, workspaceSourceFence); err != nil {
		t.Fatal(err)
	}
	stale := testEditHTTP(t, handler, http.MethodGet, "edit-control?workspaceId=workspace-1&conversationId=chat-conversation-1&clientId=client-1", nil)
	if stale.Code != http.StatusConflict || !bytes.Contains(stale.Body.Bytes(), []byte("source_changed")) {
		t.Fatalf("expected source_changed before rebind: %d %s", stale.Code, stale.Body.String())
	}
	if err := rebindEphemeralWorkspaceResources(t.Context(), editor.Store(), root); err != nil {
		t.Fatal(err)
	}
	refreshed := testAcquireEdit(t, handler, "chat-conversation-1")
	uploaded := submitTestEdit(t, handler, refreshed, "rebound-upload", "upload", "note.bin", "", "hello-gvisor", "")
	assertEditPhase(t, uploaded, "completed", "")
	got, err := os.ReadFile(filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "inputs", "note.bin"))
	if err != nil || string(got) != "hello-gvisor" {
		t.Fatalf("uploaded file mismatch: %q err=%v", got, err)
	}
	// 运行期内若目录被替换为新目录（inode 改变），仍必须拦截为 source_changed。
	sessionDir := filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1")
	if err := os.RemoveAll(sessionDir); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(sessionDir, "inputs"), 0o750); err != nil {
		t.Fatal(err)
	}
	replaced := testEditHTTP(t, handler, http.MethodGet, "edit-control?workspaceId=workspace-1&conversationId=chat-conversation-1&clientId=client-1", nil)
	if replaced.Code != http.StatusConflict || !bytes.Contains(replaced.Body.Bytes(), []byte("source_changed")) {
		t.Fatalf("runtime directory replacement not rejected: %d %s", replaced.Code, replaced.Body.String())
	}
}
