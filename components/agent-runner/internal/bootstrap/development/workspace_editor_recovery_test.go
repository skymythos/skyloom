package development

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/state"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/project"
	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

type recoveryFixture struct {
	root, resourceID, holder string
}

// 旧 consumed marker 与 starting 记录保留在磁盘上，但个人开发机重开后仍应能执行真实命令及编辑文件。
func TestDevelopmentEditorReopensWithoutSourceAndIgnoresLegacyWriterState(t *testing.T) {
	ctx := context.Background()
	fixture := createApplyingReceipt(t, ctx)
	for attempt := range 2 {
		editor, err := openDevelopmentEditor(ctx, fixture.root, 7)
		if err != nil {
			t.Fatal(err)
		}
		assertRecoveredUnknown(t, ctx, editor, fixture)
		marker := filepath.Join(fixture.root, fmt.Sprintf("command-%d", attempt))
		command := exec.Command("/bin/sh", "-c", ": > \"$1\"", "development-test", marker)
		if err = command.Run(); err != nil {
			t.Fatalf("ordinary development command failed: %v", err)
		}
		if _, err = os.Stat(marker); err != nil {
			t.Fatal(err)
		}
		assertRecoveredHTTPStillWorks(t, editor, fixture)
		if attempt == 0 {
			assertRecoveryLiveFileHTTP(t, editor, fixture)
		}
		closeDevelopmentEditor(editor)
	}
}

func TestDevelopmentToolPreparationInvokesNPMDirectly(t *testing.T) {
	root, home, bin := t.TempDir(), filepath.Join(t.TempDir(), "home"), filepath.Join(t.TempDir(), "bin")
	editor, err := project.OpenWorkspaceEditor(context.Background(), root, 7)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = editor.Close() }()
	if err = os.MkdirAll(bin, 0o750); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "npm-ran")
	if err = os.WriteFile(filepath.Join(bin, "npm"), []byte("#!/bin/sh\n: > \""+marker+"\"\nprintf '%s\\n' '/tmp/npm-prefix'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"PYTHONUSERBASE", "PNPM_HOME", "CARGO_HOME", "GOPATH", "GRADLE_USER_HOME", "XDG_CACHE_HOME", "PIP_CACHE_DIR", "NPM_CONFIG_CACHE", "NPM_CONFIG_USERCONFIG", "NPM_CONFIG_GLOBALCONFIG", "GOBIN"} {
		t.Setenv(name, "")
	}
	t.Setenv("PATH", bin)
	if err = prepareDevelopmentTools(context.Background(), home); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(marker); err != nil {
		t.Fatalf("npm was not invoked during development tool preparation: %v", err)
	}
}

func createApplyingReceipt(t *testing.T, ctx context.Context) recoveryFixture {
	t.Helper()
	root := filepath.Join(t.TempDir(), "project")
	if err := os.MkdirAll(root, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(canonical)
	if err != nil {
		t.Fatal(err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatal("filesystem identity is unavailable")
	}
	resourceID := digest(canonical)
	identity := fmt.Sprintf("%d:%d:%d", stat.Dev, stat.Ino, info.Mode().Type())
	sourceFence := digest(fmt.Sprintf("%s:%s:%d", resourceID, identity, 7))
	resource := state.WorkspaceResource{ID: resourceID, Path: canonical, Identity: identity, SourceFence: sourceFence, Generation: 7, ProjectBound: true}
	first, err := project.OpenWorkspaceEditor(ctx, canonical, 7)
	if err != nil {
		t.Fatal(err)
	}
	holder := digest("user-1\x00client-1")
	persistApplyingReceipt(t, ctx, first, resource, holder)
	if err = first.Store().ConsumeWorkspaceSource(ctx, "legacy-consumed-source"); err != nil {
		t.Fatal(err)
	}
	if err = first.Close(); err != nil {
		t.Fatal(err)
	}
	legacy, err := sql.Open("sqlite", filepath.Join(canonical, ".fusion", "workspace-edit-state", "execution.db"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = legacy.Exec(`CREATE TABLE workspace_writers (id TEXT PRIMARY KEY, document BLOB NOT NULL); INSERT INTO workspace_writers VALUES ('legacy-writer', '{"phase":"starting"}')`)
	if err != nil {
		t.Fatal(err)
	}
	if err = legacy.Close(); err != nil {
		t.Fatal(err)
	}
	return recoveryFixture{root: canonical, resourceID: resourceID, holder: holder}
}

func persistApplyingReceipt(t *testing.T, ctx context.Context, editor *project.WorkspaceEditor, resource state.WorkspaceResource, holder string) {
	t.Helper()
	if err := editor.Store().RegisterWorkspaceResource(ctx, resource); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	intent, _ := json.Marshal(map[string]string{"scope": "project", "action": "write", "path": "README.md", "revision": digest("original"), "contentHash": digest("planned")})
	before := json.RawMessage(`{"source":{"exists":true,"revision":"` + digest("original") + `"}}`)
	receipt := state.WorkspaceFileReceipt{
		ResourceID: resource.ID, RequestID: "request-unknown", Digest: digest(string(intent)), HolderID: holder,
		Generation: 7, Intent: intent, Before: before,
		Result: workspaceedit.FileEditResult{ResourceID: resource.ID, RequestID: "request-unknown", Path: "README.md", Phase: workspaceedit.PhaseReserved, UpdatedAt: now},
	}
	receipt, created, err := editor.Store().ReserveWorkspaceFile(ctx, receipt, "", resource.SourceFence, now)
	if err != nil || !created {
		t.Fatalf("reserve receipt created=%t err=%v", created, err)
	}
	receipt.Phase = workspaceedit.PhaseApplying
	if err = editor.Store().AdvanceWorkspaceFile(ctx, receipt, workspaceedit.PhaseReserved, now.Add(time.Millisecond)); err != nil {
		t.Fatal(err)
	}
}

func assertRecoveredUnknown(t *testing.T, ctx context.Context, editor *project.WorkspaceEditor, fixture recoveryFixture) {
	t.Helper()
	receipt, err := editor.Store().QueryWorkspaceFile(ctx, fixture.resourceID, "request-unknown", fixture.holder)
	if err != nil || receipt.Phase != workspaceedit.PhaseUnknown || !receipt.WasUnknown {
		t.Fatalf("recovered receipt=%#v err=%v", receipt, err)
	}
}

func assertRecoveredHTTPStillWorks(t *testing.T, editor *project.WorkspaceEditor, fixture recoveryFixture) {
	t.Helper()
	resolver := func(context.Context, string, string, string) (string, error) { return fixture.root, nil }
	handler := project.NewControlledProjectSessionWorkspaceHandler(fixture.root, "user-1", resolver, editor, nil)
	status := recoveryRequest(http.MethodGet, "/internal/v1/session-workspaces/file-edit-status?workspaceId=workspace-1&conversationId=conversation-1&clientId=client-1&scope=project&requestId=request-unknown")
	statusResponse := httptest.NewRecorder()
	handler.ServeHTTP(statusResponse, status)
	var result workspaceedit.FileEditResult
	if statusResponse.Code != http.StatusOK || json.Unmarshal(statusResponse.Body.Bytes(), &result) != nil || result.Phase != workspaceedit.PhaseUnknown || result.RequestID != "request-unknown" {
		t.Fatalf("status query=%d %s result=%#v", statusResponse.Code, statusResponse.Body.String(), result)
	}
	read := recoveryRequest(http.MethodGet, "/internal/v1/session-workspaces/file?workspaceId=workspace-1&conversationId=conversation-1&scope=project&path=README.md&offset=0&limit=64")
	readResponse := httptest.NewRecorder()
	handler.ServeHTTP(readResponse, read)
	var body struct {
		ContentBase64 string `json:"contentBase64"`
	}
	if readResponse.Code != http.StatusOK || json.Unmarshal(readResponse.Body.Bytes(), &body) != nil {
		t.Fatalf("read after recovery=%d %s", readResponse.Code, readResponse.Body.String())
	}
	content, err := base64.StdEncoding.DecodeString(body.ContentBase64)
	if err != nil || string(content) != "original" || !strings.Contains(readResponse.Body.String(), "README.md") {
		t.Fatalf("read returned content=%q err=%v body=%s", content, err, readResponse.Body.String())
	}
}

func recoveryRequest(method, target string) *http.Request {
	request := httptest.NewRequest(method, target, nil)
	request.Header.Set("X-Forwarded-User", "user-1")
	request.Header.Set("X-Fusion-Runtime-Generation", "7")
	return request
}

func digest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

// 真实 HTTP 监听使用生产文件 handler，证明直接执行模式仍可获取版本元数据并编辑业务文件。
func assertRecoveryLiveFileHTTP(t *testing.T, editor *project.WorkspaceEditor, fixture recoveryFixture) {
	t.Helper()
	resolver := func(context.Context, string, string, string) (string, error) { return fixture.root, nil }
	server := httptest.NewServer(project.NewControlledProjectSessionWorkspaceHandler(fixture.root, "user-1", resolver, editor, nil))
	defer server.Close()
	status, body := recoveryLiveRequest(t, server, http.MethodGet, "edit-control?workspaceId=workspace-1&conversationId=conversation-1&clientId=client-1", nil)
	var control workspaceedit.Control
	if status != http.StatusOK || json.Unmarshal(body, &control) != nil || control.State != "ready" || control.GrantID != "" {
		t.Fatalf("file control %d %s", status, body)
	}
	value := workspaceedit.FileEditRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", ClientID: "client-1", RequestID: "startup-edit", Scope: "project", Action: "create", Path: "startup.txt", ContentBase64: base64.StdEncoding.EncodeToString([]byte("available")), Generation: control.Generation, SourceFence: control.SourceFence}
	status, body = recoveryLiveRequest(t, server, http.MethodPost, "file-edit", value)
	var result workspaceedit.FileEditResult
	if status != http.StatusOK || json.Unmarshal(body, &result) != nil || result.Phase != workspaceedit.PhaseCompleted {
		t.Fatalf("file write %d %s", status, body)
	}
	status, body = recoveryLiveRequest(t, server, http.MethodGet, "file?workspaceId=workspace-1&conversationId=conversation-1&scope=project&path=startup.txt&offset=0&limit=64", nil)
	if status != http.StatusOK || !bytes.Contains(body, []byte(base64.StdEncoding.EncodeToString([]byte("available")))) {
		t.Fatalf("file read %d %s", status, body)
	}
}

func recoveryLiveRequest(t *testing.T, server *httptest.Server, method, route string, value any) (int, []byte) {
	t.Helper()
	var body []byte
	var err error
	if value != nil {
		body, err = json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
	}
	request, err := http.NewRequestWithContext(t.Context(), method, server.URL+"/internal/v1/session-workspaces/"+route, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("X-Forwarded-User", "user-1")
	request.Header.Set("X-Fusion-Runtime-Generation", "7")
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	content, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, content
}
