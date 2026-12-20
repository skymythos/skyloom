package project

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	recordstest "github.com/SkyMythos-ai/fusion-harness/libraries/testkit/records"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type observedPurgeWorkspace struct {
	*ProjectPurger
	reserving chan struct{}
}

func (p observedPurgeWorkspace) ReservePurge(ctx context.Context, workspace, project string) (func(), error) {
	close(p.reserving)
	return p.ProjectPurger.ReservePurge(ctx, workspace, project)
}

func (p observedPurgeWorkspace) ForceReservePurge(ctx context.Context, workspace, project string) (func(), error) {
	close(p.reserving)
	return p.ProjectPurger.ForceReservePurge(ctx, workspace, project)
}

func projectPurgeAdmissionFixture(t *testing.T) (*conversations.Store, api.Project, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := conversations.Open(filepath.Join(root, "db"), "owner")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	memory, err := recordstest.New(recordstest.Config{Root: filepath.Join(root, "memory")})
	if err != nil {
		t.Fatal(err)
	}
	s.SetProjectMemoryBackend(memory)
	s.SetProjectRootResolver(DevelopmentProjectRootResolver(root))
	raw, err := s.ProjectOperation(t.Context(), api.Request{Operation: "project.create", WorkspaceID: "workspace", ProjectID: "project", IdempotencyKey: "create", Value: json.RawMessage(`{"id":"project","workspaceId":"workspace","userId":"owner","name":"project","kind":"project"}`)})
	if err != nil {
		t.Fatal(err)
	}
	p := raw.(api.Project)
	if _, err = s.Prepare(t.Context(), api.Conversation{ID: "main", UserID: "owner", WorkspaceID: "workspace", ProjectID: p.ID, Type: "agent_session", RuntimeID: "pi", ActionMode: "automatic", ActionModeRevision: 1, EnvironmentGeneration: 1}); err != nil {
		t.Fatal(err)
	}
	raw, err = s.ProjectOperation(t.Context(), api.Request{Operation: "project.get", WorkspaceID: p.WorkspaceID, ProjectID: p.ID})
	if err != nil {
		t.Fatal(err)
	}
	p = raw.(api.Project)
	raw, err = s.ProjectOperation(t.Context(), api.Request{Operation: "project.delete", WorkspaceID: p.WorkspaceID, ProjectID: p.ID, ExpectedRevision: p.Revision, IdempotencyKey: "archive"})
	if err != nil {
		t.Fatal(err)
	}
	return s, raw.(api.Project), root
}

func TestProjectPurgeDrainsDirectoryPreparationBeforeCapturingIdentity(t *testing.T) {
	t.Parallel()
	s, p, root := projectPurgeAdmissionFixture(t)
	gate := &ProjectPurgeGate{}
	resolved, canceled, createDirectory := make(chan struct{}), make(chan struct{}), make(chan struct{})
	releasePreparation := sync.OnceFunc(func() { close(createDirectory) })
	defer releasePreparation()
	resolve := ProjectDirectoryResolverForStore(s, root)
	handler := gate.Handler(NewProjectSessionWorkspaceHandler(root, "owner", func(ctx context.Context, workspace, conversation, project string) (string, error) {
		directory, err := resolve(ctx, workspace, conversation, project)
		close(resolved)
		select {
		case <-createDirectory:
		case <-ctx.Done():
			close(canceled)
			// 已经开始的目录操作仍可能在取消后收尾；删除必须等待它退出。
			<-createDirectory
		}
		return directory, err
	}), s)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	request := httptest.NewRequest("POST", "/internal/v1/session-workspaces/prepare", strings.NewReader(`{"workspaceId":"workspace","conversationId":"main","projectId":"project"}`)).WithContext(ctx)
	request.Header.Set("X-Forwarded-User", "owner")
	request.Header.Set("X-Fusion-Runtime-Generation", "1")
	response := httptest.NewRecorder()
	prepared := make(chan struct{})
	go func() { defer close(prepared); handler.ServeHTTP(response, request) }()
	select {
	case <-resolved:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	purger := &ProjectPurger{Root: root, Gate: gate, Quiesce: func(context.Context, conversations.ProjectPurgePlan) (func(), error) { return func() {}, nil }, PurgeNative: func(context.Context, string, string) error { return nil }, PurgeIDE: func(context.Context, string, string) error { return nil }}
	observed := observedPurgeWorkspace{ProjectPurger: purger, reserving: make(chan struct{})}
	s.SetProjectPurgeWorkspace(observed)
	purged := make(chan error, 1)
	go func() {
		raw, err := s.ProjectOperation(ctx, api.Request{Operation: "project.purge", WorkspaceID: p.WorkspaceID, ProjectID: p.ID, ExpectedRevision: p.Revision, IdempotencyKey: "purge", Value: json.RawMessage(`{"confirmName":"project"}`)})
		if err == nil && !raw.(api.ProjectPurgeResult).Purged {
			err = errors.New("purge not completed")
		}
		purged <- err
	}()
	select {
	case <-observed.reserving:
		assertPurgePreparationCanceled(t, ctx, canceled)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	// 排空文件准入时仍允许该请求查询 SQLite，锁顺序不能倒置。
	if _, err := s.Binding(ctx, p.WorkspaceID, "main"); err != nil {
		t.Fatal(err)
	}
	assertOtherProjectThreadPreparation(t, ctx, s, gate, root)
	releasePreparation()
	assertPreparedWorkspacePurged(t, ctx, prepared, purged, response, root)
}

func assertPurgePreparationCanceled(t *testing.T, ctx context.Context, canceled <-chan struct{}) {
	t.Helper()
	select {
	case <-canceled:
	case <-ctx.Done():
		t.Fatal("forced purge did not cancel directory preparation:", ctx.Err())
	}
}

func assertOtherProjectThreadPreparation(t *testing.T, ctx context.Context, s *conversations.Store, gate *ProjectPurgeGate, root string) {
	t.Helper()
	if _, err := s.ProjectOperation(ctx, api.Request{Operation: "project.create", WorkspaceID: "workspace", ProjectID: "other", IdempotencyKey: "create-other", Value: json.RawMessage(`{"id":"other","workspaceId":"workspace","userId":"owner","name":"other","kind":"project"}`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Prepare(ctx, api.Conversation{ID: "other-thread", UserID: "owner", WorkspaceID: "workspace", ProjectID: "other", ProjectRole: "discussion", Type: "agent_session", RuntimeID: "pi", ActionMode: "automatic", ActionModeRevision: 1, EnvironmentGeneration: 1}); err != nil {
		t.Fatal(err)
	}
	handler := gate.Handler(NewProjectSessionWorkspaceHandler(root, "owner", ProjectDirectoryResolverForStore(s, root)), s)
	request := httptest.NewRequest("POST", "/internal/v1/session-workspaces/prepare", strings.NewReader(`{"workspaceId":"workspace","conversationId":"other-thread"}`)).WithContext(ctx)
	request.Header.Set("X-Forwarded-User", "owner")
	request.Header.Set("X-Fusion-Runtime-Generation", "1")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != 200 {
		t.Fatalf("unrelated project's Thread blocked by pending purge: %d %s", response.Code, response.Body.String())
	}
}

func assertPreparedWorkspacePurged(t *testing.T, ctx context.Context, prepared <-chan struct{}, purged <-chan error, response *httptest.ResponseRecorder, root string) {
	t.Helper()
	select {
	case <-prepared:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if response.Code != 200 {
		t.Fatalf("prepare: %d %s", response.Code, response.Body.String())
	}
	select {
	case err := <-purged:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	for _, path := range []string{filepath.Join(root, "projects", "workspace", "project"), filepath.Join(root, "sessions", "workspace", "main")} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("prepared directory remains %s: %v", path, err)
		}
	}
}
