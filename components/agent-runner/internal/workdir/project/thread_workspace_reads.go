package project

import (
	"context"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"net/http"
)

func (h *sessionWorkspaceHandler) serveThreadRepository(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	path := r.URL.Path
	if path != "/internal/v1/session-workspaces/repositories" && path != "/internal/v1/session-workspaces/repository-changes" && path != "/internal/v1/session-workspaces/repository-diff" {
		return false
	}
	thread, found, err := h.registeredThread(r)
	if !found {
		return false
	}
	if err != nil {
		writeRepositoryRequestError(w, err)
		return true
	}
	if path == "/internal/v1/session-workspaces/repositories" {
		h.listThreadRepositories(w, r, thread)
		return true
	}
	h.readThreadRepository(w, r, thread, path == "/internal/v1/session-workspaces/repository-diff")
	return true
}

func (h *sessionWorkspaceHandler) listThreadRepositories(w http.ResponseWriter, r *http.Request, thread api.Thread) {
	values := make([]sessionRepository, 0, len(thread.Repositories))
	for _, repo := range thread.Repositories {
		key := threadRepositoryKey(repo)
		value := sessionRepository{Path: key, Name: repo.Name, Branch: "skybot/" + thread.Name, Head: repo.Head}
		if !h.threadArchiveAvailable(thread) {
			reader, err := h.threadWorkspaces.registeredReader(r.Context(), thread, repo)
			if err != nil {
				writeRepositoryRequestError(w, err)
				return
			}
			value = describeTrustedRepository(r.Context(), reader, key)
			_ = reader.Close()
		}
		values = append(values, value)
	}
	writeSessionJSON(w, http.StatusOK, sessionRepositoriesResponse{Repositories: values})
}

func (h *sessionWorkspaceHandler) readThreadRepository(w http.ResponseWriter, r *http.Request, thread api.Thread, diff bool) {
	name := r.URL.Query().Get("repository")
	for _, repo := range thread.Repositories {
		if threadRepositoryKey(repo) != name {
			continue
		}
		filePath := ""
		if diff {
			filePath = r.URL.Query().Get("path")
		}
		archive, err := h.threadRepositoryData(r.Context(), thread, repo, filePath)
		if err != nil {
			writeRepositoryRequestError(w, err)
			return
		}
		if !diff {
			writeSessionJSON(w, http.StatusOK, archive.Changes)
			return
		}
		value, ok := archive.Diffs[r.URL.Query().Get("path")]
		if !ok {
			http.Error(w, "repository change not found", http.StatusNotFound)
			return
		}
		writeSessionJSON(w, http.StatusOK, value)
		return
	}
	writeRepositoryRequestError(w, errRepositoryNotFound)
}

func (h *sessionWorkspaceHandler) threadRepositoryData(ctx context.Context, thread api.Thread, repo api.ThreadRepository, requestedPath string) (threadRepositoryArchive, error) {
	if h.threadArchiveAvailable(thread) {
		return h.readThreadArchive(thread, repo)
	}
	reader, err := h.threadWorkspaces.registeredReader(ctx, thread, repo)
	if err != nil {
		return threadRepositoryArchive{}, err
	}
	defer func() { _ = reader.Close() }()
	files, truncated, err := readTrustedRepositoryChanges(ctx, reader, repo.Head)
	if err != nil {
		return threadRepositoryArchive{}, err
	}
	value := threadRepositoryArchive{Changes: sessionRepositoryChangesResponse{Repository: describeTrustedRepository(ctx, reader, threadRepositoryKey(repo)), Files: files, Truncated: truncated}, Diffs: map[string]sessionRepositoryDiffResponse{}}
	for _, file := range files {
		if file.Path != requestedPath {
			continue
		}
		diff, err := readTrustedRepositoryDiff(ctx, reader, repo.Head, file)
		if err != nil {
			return value, err
		}
		value.Diffs[file.Path] = diff
	}
	return value, nil
}
