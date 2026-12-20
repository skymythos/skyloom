package development

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	projectworkdir "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/project"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store/memstore"
)

type downloadImportFixture struct {
	store   *agentconversation.Store
	handler http.Handler
	thread  api.Thread
}

func importJSON(t *testing.T, value any) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func newDownloadImportFixture(t *testing.T) downloadImportFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store, err := agentconversation.Open(filepath.Join(root, "db"), "owner")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	backend, err := projectmemory.NewStoreBackend(memstore.New(), func(_ context.Context, _ string, op func() error) error { return op() })
	if err != nil {
		t.Fatal(err)
	}
	store.SetProjectMemoryBackend(backend)
	store.SetProjectRootResolver(projectworkdir.DevelopmentProjectRootResolver(root))
	editor, err := projectworkdir.OpenWorkspaceEditor(t.Context(), root, 7)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = editor.Close() })
	mux := http.NewServeMux()
	configureProjectWorkspaceFiles(mux, store, root, "owner", editor, nil)
	createDownloadThread(t, store, mux)
	thread, err := store.Thread(t.Context(), "workspace", "thread")
	if err != nil || thread.State != api.ThreadActive {
		t.Fatalf("active Thread: %+v %v", thread, err)
	}
	return downloadImportFixture{store: store, handler: mux, thread: thread}
}

func createDownloadThread(t *testing.T, store *agentconversation.Store, handler http.Handler) {
	t.Helper()
	project := api.Project{ID: "project", WorkspaceID: "workspace", UserID: "owner", Name: "下载项目", Kind: "project"}
	_, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.create", WorkspaceID: "workspace", ProjectID: "project", IdempotencyKey: "project-create", Value: importJSON(t, project)})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	parent := api.Conversation{ID: "parent", UserID: "owner", WorkspaceID: "workspace", ProjectID: "project", Type: "agent_session", Title: "下载", RuntimeID: "codex", ActionMode: "automatic", ActionModeRevision: 1, EnvironmentGeneration: 7, CreatedAt: now, UpdatedAt: now}
	if _, err = store.Prepare(t.Context(), parent); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/internal/v1/session-workspaces/prepare", bytes.NewReader(importJSON(t, map[string]string{"workspaceId": "workspace", "conversationId": "parent"})))
	request.Header.Set("X-Forwarded-User", "owner")
	request.Header.Set("X-Fusion-Runtime-Generation", "7")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("prepare project files: %d %s", response.Code, response.Body.String())
	}
	_, err = store.ThreadOperation(t.Context(), api.Request{Operation: "project.thread.create", WorkspaceID: "workspace", ProjectID: "project", ConversationID: "thread", IdempotencyKey: "thread-create", Value: importJSON(t, api.ThreadCreate{ParentConversationID: "parent", Title: "下载测试", Objective: "验证产物导入", Repositories: []string{}})})
	if err != nil {
		t.Fatal(err)
	}
}

func TestBrowserDownloadImportCommitsArtifactsAndReplaysWithoutWriting(t *testing.T) {
	t.Parallel()
	f := newDownloadImportFixture(t)
	importer := browserPreviewDownloadImporter(f.handler, "owner", 7)
	content := []byte{0, 0xff, 0x80, 1}
	name := "browser-guid-result.bin"
	if err := importer(t.Context(), "workspace", "thread", name, "guid", content); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(f.thread.RootPath, "artifacts", name)
	if data, err := os.ReadFile(file); err != nil || !bytes.Equal(data, content) {
		t.Fatalf("binary artifact: %v %v", data, err)
	}
	if err := os.WriteFile(file, []byte("external edit"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := importer(t.Context(), "workspace", "thread", name, "guid", content); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "external edit" {
		t.Fatalf("replay overwrote external edit: %q %v", data, err)
	}
	if err := importer(t.Context(), "workspace", "thread", name, "guid", []byte("changed intent")); err == nil {
		t.Fatal("same GUID accepted changed content")
	}
	if _, err := os.Stat(filepath.Join(f.thread.RootPath, "inputs", name)); !os.IsNotExist(err) {
		t.Fatal("import wrote inputs")
	}
}

func TestBrowserDownloadImportRejectsThreadCleanupBetweenQueryAndCommit(t *testing.T) {
	t.Parallel()
	f := newDownloadImportFixture(t)
	var cleaned api.Thread
	interleaved := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.handler.ServeHTTP(w, r)
		if !strings.HasSuffix(r.URL.Path, "/edit-control") {
			return
		}
		value, err := f.store.ThreadOperation(r.Context(), api.Request{Operation: "project.thread.cleanup", WorkspaceID: "workspace", ProjectID: "project", ConversationID: "thread", IdempotencyKey: "cleanup", Value: importJSON(t, api.ThreadCleanup{ExpectedRevision: f.thread.Revision})})
		if err != nil {
			t.Fatal(err)
		}
		cleaned = value.(api.Thread)
	})
	importer := browserPreviewDownloadImporter(interleaved, "owner", 7)
	if err := importer(t.Context(), "workspace", "thread", "browser-late.txt", "late", []byte("late")); err == nil {
		t.Fatal("cleanup allowed late download import")
	}
	if cleaned.State != api.ThreadCleaned {
		t.Fatal("real Thread cleanup did not complete")
	}
	for _, root := range []string{f.thread.RootPath, cleaned.RootPath} {
		if _, err := os.Stat(filepath.Join(root, "artifacts", "browser-late.txt")); !os.IsNotExist(err) {
			t.Fatal("late import changed active or archived artifacts")
		}
	}
}

func TestBrowserDownloadImportRejectsChangedSourceFence(t *testing.T) {
	t.Parallel()
	f := newDownloadImportFixture(t)
	original := f.thread.RootPath + "-original"
	interleaved := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.handler.ServeHTTP(w, r)
		if !strings.HasSuffix(r.URL.Path, "/edit-control") {
			return
		}
		if err := os.Rename(f.thread.RootPath, original); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(f.thread.RootPath, "artifacts"), 0o700); err != nil {
			t.Fatal(err)
		}
	})
	if err := browserPreviewDownloadImporter(interleaved, "owner", 7)(t.Context(), "workspace", "thread", "browser-new.txt", "new", []byte("new")); err == nil {
		t.Fatal("changed physical source accepted")
	}
	for _, root := range []string{f.thread.RootPath, original} {
		if _, err := os.Stat(filepath.Join(root, "artifacts", "browser-new.txt")); !os.IsNotExist(err) {
			t.Fatal("source fence rejection wrote a file")
		}
	}
}

func TestBrowserDownloadImportRejectsBudgetCancellationAndUnprovenResults(t *testing.T) {
	calls := 0
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++ })
	importer := browserPreviewDownloadImporter(handler, "owner", 7)
	if err := importer(t.Context(), "workspace", "thread", "browser-large", "large", make([]byte, browserDownloadImportLimit+1)); err == nil || !strings.Contains(err.Error(), "8 MiB") || calls != 0 {
		t.Fatalf("budget: %v, calls=%d", err, calls)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := importer(ctx, "workspace", "thread", "browser-canceled", "canceled", nil); !errors.Is(err, context.Canceled) || calls != 0 {
		t.Fatalf("cancellation: %v, calls=%d", err, calls)
	}
	for _, phase := range []string{workspaceedit.PhaseUnknown, workspaceedit.PhaseRejected, workspaceedit.PhaseApplying} {
		t.Run(phase, func(t *testing.T) {
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("X-Forwarded-User") != "owner" || r.Header.Get("X-Fusion-Runtime-Generation") != "7" {
					t.Fatal("untrusted identity forwarded")
				}
				if r.Method == http.MethodGet {
					_ = json.NewEncoder(w).Encode(workspaceedit.Control{State: "ready", Generation: 7, SourceFence: "source"})
					return
				}
				_ = json.NewEncoder(w).Encode(workspaceedit.FileEditResult{RequestID: "guid", Path: "browser-result", Phase: phase})
			})
			if err := browserPreviewDownloadImporter(handler, "owner", 7)(t.Context(), "workspace", "thread", "browser-result", "guid", nil); err == nil {
				t.Fatal("unproven import reported success")
			}
		})
	}
}
