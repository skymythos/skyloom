package project

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func syncedThreadFixture(t *testing.T, branch string) (*ThreadWorkspace, api.Thread, http.Handler, sessionCloneRequest) {
	t.Helper()
	workspace, thread := threadWorkspaceFixture(t, "repo-a")
	source := filepath.Join(thread.Context.Project.RootPath, "repositories", "repo-a")
	upstream := t.TempDir()
	runGit(t, upstream, "clone", source, "working")
	working := filepath.Join(upstream, "working")
	runGit(t, working, "branch", "-M", branch)
	writeRepoFile(t, working, "remote.txt", "latest upstream\n")
	runGit(t, working, "add", ".")
	runGitEnv(t, working, []string{"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.invalid", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.invalid"}, "commit", "-m", "remote update")
	runGit(t, upstream, "clone", "--bare", working, "remote.git")
	runGit(t, filepath.Join(upstream, "remote.git"), "update-server-info")
	server := httptest.NewServer(http.FileServer(http.Dir(upstream)))
	t.Cleanup(server.Close)
	remote := server.URL + "/remote.git"
	thread.Context.Project.Repositories = []api.RepositoryBinding{{Directory: "repo-a", RepositoryURL: remote}}
	handler := NewProjectSessionWorkspaceHandler(workspace.root, "user-1", func(context.Context, string, string, string) (string, error) {
		return thread.Context.Project.RootPath, nil
	})
	value := sessionCloneRequest{WorkspaceID: thread.WorkspaceID, ProjectID: thread.ProjectID, Directory: "repo-a", URL: remote}
	return workspace, thread, handler, value
}

func syncThreadRepository(t *testing.T, handler http.Handler, value sessionCloneRequest, status int) repositorySyncResult {
	t.Helper()
	body, _ := json.Marshal(value)
	request := authenticatedWorkspaceRequest(http.MethodPost, "/internal/v1/session-workspaces/repository-sync")
	request.Body = io.NopCloser(jsonBody(string(body)))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != status {
		t.Fatalf("sync=%d %s", recorder.Code, recorder.Body.String())
	}
	var result repositorySyncResult
	if status == http.StatusOK && json.Unmarshal(recorder.Body.Bytes(), &result) != nil {
		t.Fatal("invalid sync response")
	}
	return result
}

func TestThreadWorktreeUsesFreshRemoteBaseAndPreservesLocalChanges(t *testing.T) {
	t.Parallel()
	workspace, seed, handler, value := syncedThreadFixture(t, "main")
	source := filepath.Join(seed.Context.Project.RootPath, "repositories", "repo-a")
	writeRepoFile(t, source, "hello.txt", "local work must remain\n")
	result := syncThreadRepository(t, handler, value, http.StatusOK)
	thread := preparedThread(t, workspace, seed)
	repo := thread.Repositories[0]
	if repo.Head != result.Head || repo.BaseBranch != "main" || repo.RemoteURL != value.URL || repo.Branch != "skybot/"+thread.Name {
		t.Fatalf("repository=%+v result=%+v", repo, result)
	}
	content, err := os.ReadFile(filepath.Join(repo.WorktreePath, "remote.txt"))
	if err != nil || string(content) != "latest upstream\n" {
		t.Fatalf("remote content=%q err=%v", content, err)
	}
	content, err = os.ReadFile(filepath.Join(source, "hello.txt"))
	if err != nil || string(content) != "local work must remain\n" {
		t.Fatalf("local content=%q err=%v", content, err)
	}
	writeRepoFile(t, repo.WorktreePath, "hello.txt", "thread changes\n")
	restored := preparedThread(t, NewThreadWorkspace(workspace.root), thread)
	if restored.Repositories[0].Head != result.Head {
		t.Fatal("resume changed frozen base")
	}
	content, _ = os.ReadFile(filepath.Join(repo.WorktreePath, "hello.txt"))
	if string(content) != "thread changes\n" {
		t.Fatal("resume overwrote changes")
	}
}

func TestThreadRemoteBaseSelection(t *testing.T) {
	t.Parallel()
	for _, branch := range []string{"master", "release/next"} {
		t.Run(branch, func(t *testing.T) {
			workspace, seed, handler, value := syncedThreadFixture(t, branch)
			if branch != "master" {
				seed.Context.Project.Instructions = "主分支: " + branch
				value.Branch = branch
			}
			// 陈旧 origin/main 不能覆盖本次远端实际选择的 master 或显式主分支。
			source := filepath.Join(seed.Context.Project.RootPath, "repositories", "repo-a")
			runGit(t, source, "update-ref", "refs/remotes/origin/main", "HEAD")
			result := syncThreadRepository(t, handler, value, http.StatusOK)
			thread := preparedThread(t, workspace, seed)
			if result.Branch != branch || thread.Repositories[0].BaseBranch != branch || thread.Repositories[0].Head != result.Head {
				t.Fatalf("wrong baseline: %+v %+v", result, thread.Repositories)
			}
		})
	}
}

func TestThreadRemoteSyncFailureCannotFallBackToLocalHead(t *testing.T) {
	t.Parallel()
	workspace, seed, handler, value := syncedThreadFixture(t, "main")
	value.Branch = "missing"
	syncThreadRepository(t, handler, value, http.StatusConflict)
	if _, err := workspace.Prepare(t.Context(), seed); err == nil {
		t.Fatal("unsynchronized remote accepted local HEAD")
	}
	if _, err := os.Stat(workspace.threadRoot(seed)); !os.IsNotExist(err) {
		t.Fatal("failed sync created worktree")
	}
}

func TestRepositorySyncValidatesIdentityAndDoesNotPersistCredentials(t *testing.T) {
	t.Parallel()
	workspace, seed, handler, value := syncedThreadFixture(t, "main")
	value.Username, value.Token = "oauth2", "private-sync-token"
	syncThreadRepository(t, handler, value, http.StatusOK)
	for _, name := range []string{filepath.Join(seed.Context.Project.RootPath, "repositories", "repo-a", ".git", "config"), filepath.Join(workspace.root, repositorySyncPath(value.WorkspaceID, value.ProjectID, value.Directory))} {
		content, err := os.ReadFile(name)
		if err != nil || strings.Contains(string(content), value.Token) {
			t.Fatalf("credential persistence %s: %v", name, err)
		}
	}
	value.ConversationID = "unrelated"
	syncThreadRepository(t, handler, value, http.StatusBadRequest)
	value.ConversationID, value.Directory = "", "../foreign"
	syncThreadRepository(t, handler, value, http.StatusBadRequest)
}

func TestThreadRemoteBaseRejectsChangedSyncState(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"missing", "malformed", "symlink", "remote", "path", "branch", "head", "project base", "changed ref"} {
		t.Run(change, func(t *testing.T) {
			workspace, seed, handler, value := syncedThreadFixture(t, "main")
			syncThreadRepository(t, handler, value, http.StatusOK)
			name := filepath.Join(workspace.root, repositorySyncPath(value.WorkspaceID, value.ProjectID, value.Directory))
			content, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			var record repositorySyncRecord
			if err = json.Unmarshal(content, &record); err != nil {
				t.Fatal(err)
			}
			switch change {
			case "missing", "symlink":
				err = os.Remove(name)
				if err == nil && change == "symlink" {
					err = os.Symlink(filepath.Join(workspace.root, "foreign.json"), name)
				}
			case "malformed":
				err = os.WriteFile(name, []byte("{"), 0o600)
			case "project base":
				seed.Context.Project.Instructions = "主分支: release/next"
			case "changed ref":
				runGit(t, filepath.Join(seed.Context.Project.RootPath, "repositories", "repo-a"), "update-ref", "refs/remotes/origin/main", "HEAD")
			default:
				switch change {
				case "remote":
					record.RemoteURL += "/foreign"
				case "path":
					record.Path = "repositories/foreign"
				case "branch":
					record.Branch = "../main"
				case "head":
					record.Head = "invalid"
				}
				content, err = json.Marshal(record)
				if err == nil {
					err = os.WriteFile(name, content, 0o600)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err = workspace.Prepare(t.Context(), seed); err == nil {
				t.Fatal("changed sync state was accepted as a fresh remote baseline")
			}
			if _, err = os.Stat(workspace.threadRoot(seed)); !os.IsNotExist(err) {
				t.Fatal("rejected baseline created a worktree")
			}
		})
	}
}

func TestRepositorySyncImportDisablesRepositoryHooks(t *testing.T) {
	t.Parallel()
	workspace, seed, handler, value := syncedThreadFixture(t, "main")
	source := filepath.Join(seed.Context.Project.RootPath, "repositories", "repo-a")
	marker := filepath.Join(workspace.root, "hook-executed")
	hook := filepath.Join(source, ".git", "hooks", "reference-transaction")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\ntouch '"+marker+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	syncThreadRepository(t, handler, value, http.StatusOK)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("sync executed an untrusted Git hook")
	}
	command := exec.Command("git", "-C", source, "status", "--porcelain")
	if output, err := command.Output(); err != nil || len(output) != 0 {
		t.Fatalf("source checkout changed: %q %v", output, err)
	}
}
