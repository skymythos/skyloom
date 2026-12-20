package project

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func WithThreadWorkspaces(handler http.Handler, store ThreadStore, workspaces *ThreadWorkspace) http.Handler {
	h := handler.(*sessionWorkspaceHandler)
	h.threads, h.threadWorkspaces = store, workspaces
	return h
}

func (h *sessionWorkspaceHandler) threadWriteLease(w http.ResponseWriter, r *http.Request) (func(), bool) {
	if h.threads == nil || r.Method != http.MethodPost {
		return func() {}, true
	}
	content, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxSessionFileEditBody))
	if err != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return nil, false
	}
	r.Body = io.NopCloser(bytes.NewReader(content))
	var target sessionWorkspaceRequest
	if json.Unmarshal(content, &target) != nil || target.ConversationID == "" {
		return func() {}, true
	}
	h.threadWorkspaces.mu.RLock()
	thread, err := h.threads.Thread(r.Context(), target.WorkspaceID, target.ConversationID)
	if errors.Is(err, conversations.ErrNotFound) || err == nil && thread.Kind == "discussion" {
		return h.threadWorkspaces.mu.RUnlock, true
	}
	if err != nil || thread.State != api.ThreadActive || r.URL.Path == "/internal/v1/session-workspaces/clone" {
		h.threadWorkspaces.mu.RUnlock()
		http.Error(w, "thread workspace is read only", http.StatusConflict)
		return nil, false
	}
	return h.threadWorkspaces.mu.RUnlock, true
}

func threadDirectory(ctx context.Context, store ConversationProjects, root, workspace, conversation string) (string, bool, error) {
	threads, ok := store.(ThreadStore)
	if !ok {
		return "", false, nil
	}
	thread, err := threads.Thread(ctx, workspace, conversation)
	if errors.Is(err, conversations.ErrNotFound) || err == nil && thread.Kind == "discussion" {
		return "", false, nil
	}
	if err != nil {
		return "", true, err
	}
	workspaces := NewThreadWorkspace(root)
	if err = workspaces.validate(thread); err != nil {
		return "", true, err
	}
	directory := thread.RootPath
	if directory != workspaces.threadRoot(thread) && directory != workspaces.archiveRoot(thread) {
		return "", true, conversations.ErrConflict
	}
	if err = rejectSymbolicLinks(workspaces.root, directory); err != nil {
		return "", true, err
	}
	return directory, true, nil
}

func writableThreadDirectory(ctx context.Context, store ConversationProjects, root, workspace, conversation string) (string, bool, error) {
	threads, ok := store.(ThreadStore)
	if !ok {
		return "", false, nil
	}
	thread, err := threads.Thread(ctx, workspace, conversation)
	if errors.Is(err, conversations.ErrNotFound) || err == nil && thread.Kind == "discussion" {
		return "", false, nil
	}
	if err != nil {
		return "", true, err
	}
	if thread.State != api.ThreadActive {
		return "", true, conversations.ErrConflict
	}
	return threadDirectory(ctx, store, root, workspace, conversation)
}

func ThreadAccessGuard(store ThreadStore) func(context.Context, string, string) error {
	return func(ctx context.Context, workspace, conversation string) error {
		thread, err := store.Thread(ctx, workspace, conversation)
		if errors.Is(err, conversations.ErrNotFound) || err == nil && thread.Kind == "discussion" {
			return nil
		}
		if err != nil {
			return err
		}
		if thread.State != api.ThreadActive {
			return conversations.ErrConflict
		}
		return nil
	}
}

func ThreadScopeResolver(store ConversationProjects, root string) func(context.Context, string, string) (string, error) {
	return func(ctx context.Context, workspace, conversation string) (string, error) {
		directory, _, err := writableThreadDirectory(ctx, store, root, workspace, conversation)
		return directory, err
	}
}

func ThreadExecutionRootResolver(store ConversationProjects, root string) ProjectDirectoryResolver {
	projects := ProjectDirectoryResolverForStore(store, root)
	return func(ctx context.Context, workspace, conversation, project string) (string, error) {
		if directory, found, err := writableThreadDirectory(ctx, store, root, workspace, conversation); found {
			return directory, err
		}
		return projects(ctx, workspace, conversation, project)
	}
}

func (h *sessionWorkspaceHandler) registeredThread(r *http.Request) (api.Thread, bool, error) {
	if h.threads == nil || r.URL.Query().Get("conversationId") == "" {
		return api.Thread{}, false, nil
	}
	thread, err := h.threads.Thread(r.Context(), r.URL.Query().Get("workspaceId"), r.URL.Query().Get("conversationId"))
	if err == nil {
		if err = verifyProjectFileScope(r.Context(), thread.WorkspaceID, thread.ProjectID, thread.ID); err != nil {
			return thread, true, err
		}
	}
	if errors.Is(err, conversations.ErrNotFound) || err == nil && thread.Kind == "discussion" {
		return api.Thread{}, false, nil
	}
	return thread, true, err
}

func (h *sessionWorkspaceHandler) openThreadArchiveFiles(ctx context.Context, workspace, conversation, content string) (*os.Root, bool, error) {
	if h.threads == nil {
		return nil, false, nil
	}
	thread, err := h.threads.Thread(ctx, workspace, conversation)
	if errors.Is(err, conversations.ErrNotFound) || err == nil && thread.Kind == "discussion" {
		return nil, false, nil
	}
	if err != nil {
		return nil, true, err
	}
	if content != h.threadWorkspaces.archiveRoot(thread) {
		return nil, false, nil
	}
	if _, err = h.threadWorkspaces.readManifest(thread); err != nil {
		return nil, true, err
	}
	state, err := h.threadWorkspaces.openState(thread, false)
	if err != nil {
		return nil, true, err
	}
	defer func() { _ = state.Close() }()
	identity := []byte(thread.ID + "\n" + thread.Name)
	complete, err := threadArchiveComplete(state, identity)
	if err != nil {
		return nil, true, err
	}
	if !complete {
		return nil, true, os.ErrNotExist
	}
	files, err := state.OpenRoot("archive/files")
	return files, true, err
}

func (h *sessionWorkspaceHandler) threadArchiveAvailable(thread api.Thread) bool {
	return thread.RootPath == h.threadWorkspaces.archiveRoot(thread)
}

func (h *sessionWorkspaceHandler) readThreadArchive(thread api.Thread, repo api.ThreadRepository) (threadRepositoryArchive, error) {
	if !h.threadArchiveAvailable(thread) {
		return threadRepositoryArchive{}, os.ErrNotExist
	}
	return h.threadWorkspaces.readRepositoryArchive(thread, threadRepositoryKey(repo))
}

func (w *ThreadWorkspace) registeredReader(ctx context.Context, thread api.Thread, repo api.ThreadRepository) (*trustedRepositoryReader, error) {
	if err := w.validateRepositories(thread); err != nil {
		return nil, err
	}
	if err := w.verifyRegistered(ctx, thread, repo); err != nil {
		return nil, err
	}
	return newTrustedRepositoryReader(ctx, repo.WorktreePath, w.root)
}
