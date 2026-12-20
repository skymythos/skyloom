package project

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

func TestProjectSessionWorkspacesShareFilesAndKeepMetadataPrivate(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	project := filepath.Join(root, "projects", "workspace-1", "project-1")
	resolver := func(_ context.Context, workspaceID, _, projectID string) (string, error) {
		if workspaceID != "workspace-1" || (projectID != "" && projectID != "project-1") {
			return "", os.ErrNotExist
		}
		return project, nil
	}
	if err := os.MkdirAll(project, 0o750); err != nil {
		t.Fatal(err)
	}
	handler := NewProjectSessionWorkspaceHandler(root, "user-1", resolver)
	for _, conversationID := range []string{"conversation-a", "conversation-b"} {
		request := httptest.NewRequest(http.MethodPost, "/internal/v1/session-workspaces/prepare", jsonBody(`{"workspaceId":"workspace-1","conversationId":"`+conversationID+`","projectId":"project-1"}`))
		request.Header.Set("X-Forwarded-User", "user-1")
		request.Header.Set("X-Fusion-Runtime-Generation", "7")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("prepare %s: %d %s", conversationID, response.Code, response.Body.String())
		}
		var prepared sessionMetadata
		if json.Unmarshal(response.Body.Bytes(), &prepared) != nil || prepared.Path != project {
			t.Fatalf("prepare %s path=%q want %q", conversationID, prepared.Path, project)
		}
	}
	if err := os.WriteFile(filepath.Join(project, "inputs", "shared.md"), []byte("shared"), 0o600); err != nil {
		t.Fatal(err)
	}
	request := authenticatedWorkspaceRequest(http.MethodGet, "/internal/v1/session-workspaces/file?workspaceId=workspace-1&conversationId=conversation-b&scope=inputs&path=shared.md&offset=0&limit=16")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !bytes.Contains(response.Body.Bytes(), []byte("c2hhcmVk")) {
		t.Fatalf("shared file response: %d %s", response.Code, response.Body.String())
	}
	for _, conversationID := range []string{"conversation-a", "conversation-b"} {
		if _, err := os.Stat(filepath.Join(root, "sessions", "workspace-1", conversationID, ".fusion", "session.json")); err != nil {
			t.Fatalf("private metadata %s: %v", conversationID, err)
		}
	}
}

func TestProjectScopeSharesRootFilesAndPreservesCASAcrossConversations(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	project := filepath.Join(root, "projects", "workspace-1", "project-1")
	resolver := func(_ context.Context, workspaceID, _, projectID string) (string, error) {
		if workspaceID != "workspace-1" || (projectID != "" && projectID != "project-1") {
			return "", os.ErrNotExist
		}
		return project, nil
	}
	if err := os.MkdirAll(project, 0o750); err != nil {
		t.Fatal(err)
	}
	handler := NewProjectSessionWorkspaceHandler(root, "user-1", resolver)
	for _, conversationID := range []string{"conversation-a", "conversation-b"} {
		request := httptest.NewRequest(http.MethodPost, "/internal/v1/session-workspaces/prepare", jsonBody(`{"workspaceId":"workspace-1","conversationId":"`+conversationID+`","projectId":"project-1"}`))
		request.Header.Set("X-Forwarded-User", "user-1")
		request.Header.Set("X-Fusion-Runtime-Generation", "7")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("prepare %s: %d", conversationID, response.Code)
		}
	}
	if err := os.WriteFile(filepath.Join(project, "README.md"), []byte("before"), 0o600); err != nil {
		t.Fatal(err)
	}
	list := authenticatedWorkspaceRequest(http.MethodGet, "/internal/v1/session-workspaces/files?workspaceId=workspace-1&conversationId=conversation-b&scope=project")
	listed := httptest.NewRecorder()
	handler.ServeHTTP(listed, list)
	if listed.Code != http.StatusOK || !bytes.Contains(listed.Body.Bytes(), []byte("README.md")) {
		t.Fatalf("project root list: %d %s", listed.Code, listed.Body.String())
	}
	attachTestEditor(t, root, handler)
	grant := testAcquireEdit(t, handler, "conversation-a")
	query := testEditHTTP(t, handler, http.MethodGet, "edit-control?workspaceId=workspace-1&conversationId=conversation-b&clientId=client-1", nil)
	var alias workspaceedit.Control
	if err := json.Unmarshal(query.Body.Bytes(), &alias); err != nil || alias.ResourceID != grant.ResourceID {
		t.Fatalf("physical root split across conversations: %v %s", err, query.Body.String())
	}
	conflict, _ := testEditControl(t, handler, "conversation-b", "other-client", "acquire", workspaceedit.Control{})
	if conflict.Code != http.StatusConflict {
		t.Fatal("same project acquired a second independent control")
	}

	sequence := 0
	write := func(conversationID, revision, content string) *httptest.ResponseRecorder {
		sequence++
		body := testAuthorizedEditBody(t, sessionFileEditRequest{WorkspaceID: "workspace-1", ConversationID: conversationID, Scope: "project", Action: "write", Path: "README.md", Revision: revision, ContentBase64: base64.StdEncoding.EncodeToString([]byte(content))}, grant, fmt.Sprintf("project-request-%d", sequence))
		request := authenticatedWorkspaceRequest(http.MethodPost, "/internal/v1/session-workspaces/file-edit")
		request.Body = io.NopCloser(bytes.NewReader(body))
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}
	previous := contentRevision([]byte("before"))
	if response := write("conversation-a", previous, "after"); response.Code != http.StatusOK {
		t.Fatalf("project root write: %d %s", response.Code, response.Body.String())
	}
	assertEditPhase(t, write("conversation-b", previous, "stale"), "rejected", "file_changed")
	read := authenticatedWorkspaceRequest(http.MethodGet, "/internal/v1/session-workspaces/file?workspaceId=workspace-1&conversationId=conversation-b&scope=project&path=README.md&offset=0&limit=16")
	readResult := httptest.NewRecorder()
	handler.ServeHTTP(readResult, read)
	if readResult.Code != http.StatusOK || !bytes.Contains(readResult.Body.Bytes(), []byte("YWZ0ZXI=")) {
		t.Fatalf("cross-conversation root read: %d %s", readResult.Code, readResult.Body.String())
	}
}

func TestSessionWorkspacePrepareCreatesStableLayout(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	handler := newSessionWorkspaceHandler(root, "user-1")
	request := httptest.NewRequest(http.MethodPost, "/internal/v1/session-workspaces/prepare", jsonBody(`{"workspaceId":"workspace-1","conversationId":"chat-conversation-1"}`))
	request.Header.Set("X-Forwarded-User", "user-1")
	request.Header.Set("X-Fusion-Runtime-Generation", "7")
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("prepare status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	base := filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1")
	for _, relative := range []string{"inputs", "repositories", "artifacts", ".fusion"} {
		if info, err := os.Stat(filepath.Join(base, relative)); err != nil || !info.IsDir() {
			t.Fatalf("expected directory %q: %v", relative, err)
		}
	}
	var metadata sessionMetadata
	payload, err := os.ReadFile(filepath.Join(base, ".fusion", "session.json"))
	if err != nil || json.Unmarshal(payload, &metadata) != nil {
		t.Fatalf("read metadata: %v, payload=%s", err, payload)
	}
	if metadata.SchemaVersion != 1 || metadata.WorkspaceID != "workspace-1" || metadata.ConversationID != "chat-conversation-1" {
		t.Fatalf("metadata = %#v", metadata)
	}
}

func TestSessionWorkspaceRejectsUntrustedIdentityAndInvalidIdentifiers(t *testing.T) {
	t.Parallel()
	handler := newSessionWorkspaceHandler(t.TempDir(), "user-1")
	for name, testCase := range map[string][2]string{
		"wrong user":   {"user-2", `{"workspaceId":"workspace-1","conversationId":"chat-conversation-1"}`},
		"path segment": {"user-1", `{"workspaceId":"../outside","conversationId":"chat-conversation-1"}`},
	} {
		t.Run(name, func(t *testing.T) {
			forwardedUser, body := testCase[0], testCase[1]
			request := httptest.NewRequest(http.MethodPost, "/internal/v1/session-workspaces/prepare", jsonBody(body))
			request.Header.Set("X-Forwarded-User", forwardedUser)
			request.Header.Set("X-Fusion-Runtime-Generation", "7")
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			if recorder.Code != http.StatusForbidden && recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
			}
		})
	}
}

func jsonBody(value string) *bytes.Buffer { return bytes.NewBufferString(value) }

func TestSessionWorkspaceListsOnlySelectedBusinessRoot(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	handler := newSessionWorkspaceHandler(root, "user-1")
	prepareSessionWorkspace(t, handler)
	base := filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1")
	if err := os.MkdirAll(filepath.Join(base, "inputs", "brief"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "inputs", "brief", "prd.md"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "artifacts", "secret.txt"), []byte("hidden"), 0o600); err != nil {
		t.Fatal(err)
	}

	request := authenticatedWorkspaceRequest(http.MethodGet, "/internal/v1/session-workspaces/files?workspaceId=workspace-1&conversationId=chat-conversation-1&scope=inputs")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("list status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var response sessionFileListResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Files) != 2 || response.Files[0].Path != "brief" || response.Files[1].Path != "brief/prd.md" {
		t.Fatalf("files = %#v", response.Files)
	}
}

func TestSessionWorkspaceReadIsChunkedAndCannotEscapeRoot(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	handler := newSessionWorkspaceHandler(root, "user-1")
	prepareSessionWorkspace(t, handler)
	base := filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "inputs")
	if err := os.WriteFile(filepath.Join(base, "brief.md"), []byte("abcdef"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(root, "outside.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(base, "escape.txt")); err != nil {
		t.Fatal(err)
	}

	request := authenticatedWorkspaceRequest(http.MethodGet, "/internal/v1/session-workspaces/file?workspaceId=workspace-1&conversationId=chat-conversation-1&scope=inputs&path=brief.md&offset=2&limit=3")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("read status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var response sessionFileReadResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	content, err := base64.StdEncoding.DecodeString(response.ContentBase64)
	if err != nil || string(content) != "cde" || response.NextOffset != 5 || response.EOF {
		t.Fatalf("response = %#v, content=%q, err=%v", response, content, err)
	}

	for _, path := range []string{"../outside.txt", "escape.txt"} {
		request = authenticatedWorkspaceRequest(http.MethodGet, "/internal/v1/session-workspaces/file?workspaceId=workspace-1&conversationId=chat-conversation-1&scope=inputs&path="+path+"&offset=0&limit=16")
		recorder = httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusBadRequest && recorder.Code != http.StatusNotFound {
			t.Fatalf("path %q status = %d, body = %s", path, recorder.Code, recorder.Body.String())
		}
	}
	if err := os.RemoveAll(base); err != nil {
		t.Fatal(err)
	}
	outsideDirectory := t.TempDir()
	if err := os.WriteFile(filepath.Join(outsideDirectory, "secret.txt"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideDirectory, base); err != nil {
		t.Fatal(err)
	}
	request = authenticatedWorkspaceRequest(http.MethodGet, "/internal/v1/session-workspaces/files?workspaceId=workspace-1&conversationId=chat-conversation-1&scope=inputs")
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code == http.StatusOK {
		t.Fatalf("scope symlink escaped workspace: %s", recorder.Body.String())
	}
}

func prepareSessionWorkspace(t *testing.T, handler http.Handler) {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/internal/v1/session-workspaces/prepare", jsonBody(`{"workspaceId":"workspace-1","conversationId":"chat-conversation-1"}`))
	request.Header.Set("X-Forwarded-User", "user-1")
	request.Header.Set("X-Fusion-Runtime-Generation", "7")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("prepare status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
}

func authenticatedWorkspaceRequest(method, target string) *http.Request {
	request := httptest.NewRequest(method, target, nil)
	request.Header.Set("X-Forwarded-User", "user-1")
	request.Header.Set("X-Fusion-Runtime-Generation", "7")
	return request
}

func TestPrepareCopiesForkedNonProjectInputsAndArtifactsWithoutOverwriting(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	handler := newSessionWorkspaceHandler(root, "user-1")

	prepareReq := httptest.NewRequest(http.MethodPost, "/internal/v1/session-workspaces/prepare", jsonBody(`{"workspaceId":"workspace-1","conversationId":"conv-src"}`))
	prepareReq.Header.Set("X-Forwarded-User", "user-1")
	prepareReq.Header.Set("X-Fusion-Runtime-Generation", "7")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, prepareReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("prepare source: %d %s", rec.Code, rec.Body.String())
	}

	srcInputs := filepath.Join(root, "sessions", "workspace-1", "conv-src", "inputs")
	srcArtifacts := filepath.Join(root, "sessions", "workspace-1", "conv-src", "artifacts")
	if err := os.MkdirAll(filepath.Join(srcInputs, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcInputs, "report.txt"), []byte("hello-report"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcInputs, "sub", "data.csv"), []byte("a,b\n1,2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcArtifacts, "out.md"), []byte("artifact-body"), 0o600); err != nil {
		t.Fatal(err)
	}

	forkReq := httptest.NewRequest(http.MethodPost, "/internal/v1/session-workspaces/prepare", jsonBody(`{"workspaceId":"workspace-1","conversationId":"conv-dst","sourceConversationId":"conv-src"}`))
	forkReq.Header.Set("X-Forwarded-User", "user-1")
	forkReq.Header.Set("X-Fusion-Runtime-Generation", "7")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, forkReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("prepare fork: %d %s", rec.Code, rec.Body.String())
	}

	for _, check := range []struct {
		scope, path, want string
	}{
		{"inputs", "report.txt", "hello-report"},
		{"inputs", "sub/data.csv", "a,b\n1,2\n"},
		{"artifacts", "out.md", "artifact-body"},
	} {
		req := authenticatedWorkspaceRequest(http.MethodGet, fmt.Sprintf("/internal/v1/session-workspaces/file?workspaceId=workspace-1&conversationId=conv-dst&scope=%s&path=%s&offset=0&limit=64", check.scope, check.path))
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("read copied %s/%s: %d %s", check.scope, check.path, rec.Code, rec.Body.String())
		}
		var out sessionFileReadResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		raw, err := base64.StdEncoding.DecodeString(out.ContentBase64)
		if err != nil || string(raw) != check.want {
			t.Fatalf("copied %s/%s = %q, want %q", check.scope, check.path, raw, check.want)
		}
	}

	// 目标已存在同名文件时幂等重试不得覆盖
	dstReport := filepath.Join(root, "sessions", "workspace-1", "conv-dst", "inputs", "report.txt")
	if err := os.WriteFile(dstReport, []byte("child-edited"), 0o600); err != nil {
		t.Fatal(err)
	}
	repeatReq := httptest.NewRequest(http.MethodPost, "/internal/v1/session-workspaces/prepare", jsonBody(`{"workspaceId":"workspace-1","conversationId":"conv-dst","sourceConversationId":"conv-src"}`))
	repeatReq.Header.Set("X-Forwarded-User", "user-1")
	repeatReq.Header.Set("X-Fusion-Runtime-Generation", "7")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, repeatReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("repeat prepare fork: %d %s", rec.Code, rec.Body.String())
	}
	if got, err := os.ReadFile(dstReport); err != nil || string(got) != "child-edited" {
		t.Fatalf("existing file overwritten: %q, %v", got, err)
	}

	// 源会话目录不存在时不得报错
	missingSrcReq := httptest.NewRequest(http.MethodPost, "/internal/v1/session-workspaces/prepare", jsonBody(`{"workspaceId":"workspace-1","conversationId":"conv-dst-2","sourceConversationId":"conv-never-prepared"}`))
	missingSrcReq.Header.Set("X-Forwarded-User", "user-1")
	missingSrcReq.Header.Set("X-Fusion-Runtime-Generation", "7")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, missingSrcReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("missing source prepare fork: %d %s", rec.Code, rec.Body.String())
	}
}
