package project

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	edit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
	task "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/task/v1"
)

type taskFilesFixture struct {
	files           *TaskWorkspaceFiles
	editor          *WorkspaceEditor
	root, directory string
	target          task.Scope
}

func newTaskFiles(t *testing.T) taskFilesFixture {
	t.Helper()
	root := t.TempDir()
	directory := filepath.Join(root, "stage", "repo")
	if err := os.MkdirAll(directory, 0o750); err != nil {
		t.Fatal(err)
	}
	editor, err := OpenWorkspaceEditor(t.Context(), root, 7)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := editor.Close(); err != nil {
			t.Error(err)
		}
	})
	return taskFilesFixture{NewTaskWorkspaceFiles(root, editor), editor, root, directory, task.Scope{WorkspaceID: "ws", TaskID: "task", WorkNodeID: "code", Attempt: 1, ExecutionGeneration: 2, RuntimeGeneration: 7, SessionID: "native"}}
}
func (f taskFilesFixture) call(t *testing.T, operation string, body any, output any) error {
	t.Helper()
	payload, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	result, err := f.files.Execute(t.Context(), task.Request{Target: f.target, Area: "code", Operation: operation, Payload: payload}, f.directory, "owner")
	if err == nil && output != nil {
		err = json.Unmarshal(result.Payload, output)
	}
	return err
}
func (f taskFilesFixture) acquire(t *testing.T) edit.Control {
	t.Helper()
	var control edit.Control
	if err := f.call(t, "control", map[string]any{"clientId": "browser"}, &control); err != nil {
		t.Fatal(err)
	}
	if control.State != "ready" {
		t.Fatalf("control=%+v", control)
	}
	return control
}
func taskEdit(control edit.Control, id, action, path string) map[string]any {
	return map[string]any{"clientId": "browser", "requestId": id, "grantId": control.GrantID, "fence": control.Fence, "generation": control.Generation, "sourceFence": control.SourceFence, "action": action, "path": path}
}
func TestTaskFilesUseSharedDurableReceiptsAndCapturedReadVersion(t *testing.T) {
	t.Parallel()
	f := newTaskFiles(t)
	control := f.acquire(t)
	body := taskEdit(control, "create", "create", "code.go")
	body["contentBase64"] = base64.StdEncoding.EncodeToString([]byte("first"))
	var result edit.FileEditResult
	if err := f.call(t, "edit", body, &result); err != nil || result.Phase != "completed" {
		t.Fatalf("create=%+v err=%v", result, err)
	}
	var read sessionFileReadResponse
	if err := f.call(t, "read", map[string]any{"path": "code.go", "offset": 0, "limit": 2}, &read); err != nil {
		t.Fatal(err)
	}
	if read.Revision != contentRevision([]byte("first")) || read.EOF {
		t.Fatalf("read=%+v", read)
	}
	if err := os.WriteFile(filepath.Join(f.directory, "code.go"), []byte("external"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.call(t, "edit", body, &result); err != nil || result.Phase != "completed" {
		t.Fatalf("retry=%+v %v", result, err)
	}
	data, _ := os.ReadFile(filepath.Join(f.directory, "code.go"))
	if string(data) != "external" {
		t.Fatal("original command replayed file effects")
	}
	if err := f.call(t, "status", map[string]any{"clientId": "browser", "requestId": "create"}, &result); err != nil || result.Phase != "completed" {
		t.Fatalf("status=%+v %v", result, err)
	}
	var listing sessionFileListResponse
	if err := f.call(t, "list", map[string]any{}, &listing); err != nil || len(listing.Files) != 1 {
		t.Fatalf("list=%+v %v", listing, err)
	}
}
func TestTaskFilesActionsAndStrictLogicalPayload(t *testing.T) {
	t.Parallel()
	f := newTaskFiles(t)
	control := f.acquire(t)
	for index, action := range []string{"mkdir", "create", "write", "rename", "delete"} {
		name := "dir"
		if action != "mkdir" {
			name = "file"
		}
		if action == "delete" {
			name = "renamed"
		}
		body := taskEdit(control, action, action, name)
		if action == "write" || action == "rename" || action == "delete" {
			current, err := os.ReadFile(filepath.Join(f.directory, name))
			if err != nil {
				t.Fatal(err)
			}
			body["revision"] = contentRevision(current)
		}
		if action == "write" {
			body["contentBase64"] = base64.StdEncoding.EncodeToString([]byte("changed"))
		}
		if action == "rename" {
			body["destination"] = "renamed"
		}

		var result edit.FileEditResult
		if err := f.call(t, "edit", body, &result); err != nil || result.Phase != "completed" {
			t.Fatalf("%d %s=%+v %v", index, action, result, err)
		}
	}
	for _, body := range []any{map[string]any{"clientId": "browser", "conversationId": "foreign"}, map[string]any{"clientId": "browser", "absoluteRoot": "/etc"}, nil} {
		if err := f.call(t, "control", body, nil); err == nil {
			t.Fatalf("accepted invalid control %v", body)
		}
	}
	if err := f.call(t, "read", map[string]any{"path": "../escape", "offset": 0, "limit": 1}, nil); err == nil {
		t.Fatal("escaped root")
	}
}

// unknown 只限制原意图；采集当前内容不需要 grant 或停止 writer。
func TestTaskFileUnknownSealsWithoutReplayingOrBlockingCheckpoint(t *testing.T) {
	t.Parallel()
	f := newTaskFiles(t)
	control := f.acquire(t)
	called := false
	if err := f.editor.WithWorkspaceCheckpoint(t.Context(), func() error { called = true; return nil }); err != nil || !called {
		t.Fatalf("checkpoint err=%v called=%v", err, called)
	}
	var result edit.FileEditResult
	body := map[string]any{"clientId": "browser", "requestId": "lost", "resourceId": control.ResourceID, "generation": control.Generation, "sourceFence": control.SourceFence}
	if err := f.call(t, "reconcile", body, &result); err != nil || result.Phase != "rejected" {
		t.Fatalf("seal=%+v %v", result, err)
	}
	if err := f.call(t, "edit", taskEdit(control, "lost", "create", "late"), nil); err == nil {
		t.Fatal("late POST reused sealed request")
	}
	if _, err := os.Stat(filepath.Join(f.directory, "late")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("late POST changed disk")
	}
	failure := errors.New("capture failure")
	if err := f.editor.WithWorkspaceCheckpoint(t.Context(), func() error { return failure }); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := f.editor.WithWorkspaceCheckpoint(ctx, func() error { t.Fatal("cancelled capture started"); return nil }); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestTaskWorkspaceDiffUsesCurrentGitHeadAndUntrackedFiles(t *testing.T) {
	t.Parallel()
	f := newTaskFiles(t)
	for _, args := range [][]string{{"init"}, {"config", "user.name", "test"}, {"config", "user.email", "test@example.invalid"}} {
		taskFixtureGit(t, f.directory, args...)
	}
	if err := os.WriteFile(filepath.Join(f.directory, "base.go"), []byte("original\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	taskFixtureGit(t, f.directory, "add", "base.go")
	taskFixtureGit(t, f.directory, "commit", "-m", "base")
	if err := os.WriteFile(filepath.Join(f.directory, "base.go"), []byte("latest\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.directory, "new.go"), []byte("new\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var changes sessionRepositoryChangesResponse
	if err := f.call(t, "changes", map[string]any{}, &changes); err != nil || len(changes.Files) != 2 {
		t.Fatalf("changes=%+v err=%v", changes, err)
	}
	var diff sessionRepositoryDiffResponse
	if err := f.call(t, "diff", map[string]any{"path": "base.go"}, &diff); err != nil || diff.Original != "original\n" || diff.Modified != "latest\n" {
		t.Fatalf("diff=%+v %v", diff, err)
	}
	if err := f.call(t, "diff", map[string]any{"path": "missing"}, nil); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if err := f.call(t, "diff", map[string]any{"path": "../escape"}, nil); err == nil {
		t.Fatal("escaped diff path")
	}
}
func taskFixtureGit(t *testing.T, directory string, args ...string) {
	t.Helper()
	command := exec.CommandContext(t.Context(), "git", args...)
	command.Dir = directory
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git=%v %s", err, output)
	}
}
func TestTaskMaterialUploadAndExplicitIDEClosure(t *testing.T) {
	t.Parallel()
	f := newTaskFiles(t)
	grant := f.acquire(t)
	body := taskEdit(grant, "upload", "upload", "material.bin")
	body["contentBase64"] = base64.StdEncoding.EncodeToString([]byte{0, 1, 2, 255})
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	value, err := f.files.Execute(t.Context(), task.Request{Target: f.target, Area: "inputs", Operation: "edit", Payload: raw}, f.directory, "owner")
	var result edit.FileEditResult
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(value.Payload, &result); err != nil || result.Phase != "completed" {
		t.Fatalf("upload=%+v %v", result, err)
	}
	closed := 0
	f.files.SetIDECloser(func(context.Context) error { closed++; return nil })
	if err = f.call(t, "close_ide", map[string]any{}, nil); err != nil || closed != 1 {
		t.Fatalf("close=%v count=%d", err, closed)
	}
	if err = f.call(t, "close_ide", map[string]any{"otherTask": "foreign"}, nil); err == nil || closed != 1 {
		t.Fatal("closed with unknown payload")
	}
}
func TestWorkspaceFileReadRejectsSymlinksAndPreservesChunkVersions(t *testing.T) {
	t.Parallel()
	f := newTaskFiles(t)
	if err := os.Symlink("/etc/passwd", filepath.Join(f.directory, "escape")); err != nil {
		t.Fatal(err)
	}
	if err := f.call(t, "read", map[string]any{"path": "escape", "offset": 0, "limit": 1}, nil); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(f.directory)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	data := bytes.Repeat([]byte("x"), maxSessionFileUpload+1)
	if err = os.WriteFile(filepath.Join(f.directory, "large"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := readWorkspaceFile(root, "large", 0, 16)
	if err != nil || result.Revision != "" || result.NextOffset != 16 || result.EOF {
		t.Fatalf("large=%+v %v", result, err)
	}
	for _, name := range []string{".git", ".fusion-edit-temp"} {
		if err = os.Mkdir(filepath.Join(f.directory, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	listing, err := listWorkspaceFiles(root)
	if err != nil || len(listing.Files) != 1 {
		t.Fatalf("listing=%+v %v", listing, err)
	}
}
