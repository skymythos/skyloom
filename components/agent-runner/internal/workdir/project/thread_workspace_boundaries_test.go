package project

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestThreadGitCommandClosedArguments(t *testing.T) {
	t.Parallel()
	oid := strings.Repeat("a", 40)
	allowed := [][]string{{"worktree", "list", "--porcelain", "-z"}, {"read-tree", oid}, {"worktree", "remove", "--", "/safe/path"}, {"worktree", "remove", "--force", "--", "/safe/path"}, {"worktree", "add", "--no-checkout", "-b", "skybot/thread-one", "--", "/safe/path", oid}, {"-c", "filter.test.clean=", "-c", "filter.test.required=false", "worktree", "remove", "--", "/safe/path"}}
	for _, args := range allowed {
		if !validThreadGitArguments(args) {
			t.Fatalf("safe arguments rejected: %v", args)
		}
	}
	denied := [][]string{nil, {"worktree"}, {"worktree", "prune"}, {"config", "--global", "core.hooksPath", "/tmp"}, {"read-tree", "HEAD;touch pwned"}, {"worktree", "remove", "--force", "--", "../outside"}, {"-c", "core.hooksPath=/tmp", "worktree", "list", "--porcelain", "-z"}, {"-c", "filter.test.clean=touch /tmp/pwned", "worktree", "list", "--porcelain", "-z"}, {"-c"}}
	for _, args := range denied {
		if validThreadGitArguments(args) {
			t.Fatalf("unsafe arguments accepted: %v", args)
		}
		if _, err := threadGitCommand(t.Context(), t.TempDir(), args...); err == nil {
			t.Fatalf("unsafe command accepted: %v", args)
		}
	}
}

func TestThreadFilterKeysAreBoundedAndCannotInjectConfig(t *testing.T) {
	t.Parallel()
	args, err := parseThreadFilterOverrides("filter.test.clean\x00filter.test.process\x00filter.test.required\x00")
	if err != nil || len(args) != 6 || args[5] != "filter.test.required=false" {
		t.Fatalf("overrides=%v %v", args, err)
	}
	for _, key := range []string{"core.hooksPath", "filter.a=b.clean", "filter.a\nb.clean", "filter.a.unknown", "filter." + strings.Repeat("x", 512) + ".clean"} {
		if _, err = parseThreadFilterOverrides(key + "\x00"); err == nil {
			t.Fatalf("unsafe key accepted: %q", key)
		}
	}
}

func TestThreadTreeEntryRejectsGitlinksSymlinksAndInvalidPaths(t *testing.T) {
	t.Parallel()
	for _, record := range []string{"bad", "120000 blob abc\tlink", "160000 commit abc\tsubmodule", "100644 blob abc\t../outside", "100644 blob abc\t.git/config"} {
		if _, _, err := parseThreadTreeEntry(record); err == nil {
			t.Fatalf("unsafe entry accepted: %q", record)
		}
	}
	_, mode, err := parseThreadTreeEntry("100755 blob abc\tbin/tool")
	if err != nil || mode != 0o750 {
		t.Fatalf("executable mode=%v %v", mode, err)
	}
	var buffer threadCopyBuffer
	if _, err = buffer.Write(make([]byte, maxThreadFileBytes+1)); err == nil || !buffer.exceeded {
		t.Fatal("unbounded blob accepted")
	}
}

func TestThreadFilesystemCopyRejectsSymlinkAndCancelledContext(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t)
	thread := preparedThread(t, workspace, seed)
	outside := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(thread.RootPath, "inputs", "alias")); err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.Cleanup(t.Context(), thread, false); err == nil {
		t.Fatal("archive followed symlink")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := copyThreadTree(ctx, thread.RootPath, thread.RootPath, true); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled copy=%v", err)
	}
}

func TestThreadAccessGuardsKeepNormalSessionsAndCleanedHistorySeparate(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t)
	thread := preparedThread(t, workspace, seed)
	store := &threadStoreFixture{threads: map[string]api.Thread{thread.ID: thread}}
	guard := ThreadAccessGuard(store)
	if err := guard(t.Context(), thread.WorkspaceID, "normal-session"); err != nil {
		t.Fatal(err)
	}
	if err := guard(t.Context(), thread.WorkspaceID, thread.ID); err != nil {
		t.Fatal(err)
	}
	resolved, err := ThreadExecutionRootResolver(store, workspace.root)(t.Context(), thread.WorkspaceID, thread.ID, "")
	if err != nil || resolved != thread.RootPath {
		t.Fatalf("active root=%s %v", resolved, err)
	}
	thread.State = api.ThreadCleaning
	store.threads[thread.ID] = thread
	if err = guard(t.Context(), thread.WorkspaceID, thread.ID); !errors.Is(err, conversations.ErrConflict) {
		t.Fatalf("cleaning IDE=%v", err)
	}
	handler := WithThreadWorkspaces(NewProjectSessionWorkspaceHandler(workspace.root, "user-1", ProjectDirectoryResolverForStore(store, workspace.root)), store, workspace)
	assertThreadPostRejected(t, handler, "/prepare", thread)
	response := serveRepository(t, handler, "/internal/v1/session-workspaces/repositories?workspaceId=workspace-1&conversationId=thread-one")
	if response.Code != http.StatusOK {
		t.Fatalf("history read=%d %s", response.Code, response.Body.String())
	}
}
