package managed

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/workspacesync"
)

func TestSessionGitWorkspaceRestoresDeletionAndRecreation(t *testing.T) {
	t.Parallel()
	repo := localSnapshotGitRepo(t)
	writeSnapshotTestFile(t, repo, "nested/deleted.txt", "base")
	runSnapshotTestGit(t, repo, "add", ".")
	runSnapshotTestGit(t, repo, "commit", "-m", "baseline")
	root := cloneSnapshotTestRepo(t, repo)
	if err := os.Remove(filepath.Join(root, "nested/deleted.txt")); err != nil {
		t.Fatal(err)
	}
	client, target := localSnapshotEnvd(t)
	blobs := transcriptstore.NewMemoryBlobSink()
	o := &Orchestrator{cfg: Config{Blobs: blobs}}
	spec := RunSpec{Domain: DomainSession, Git: &GitSpec{RepositoryURL: repo, WorkspacePath: root},
		WorkspaceScope: &workspacesync.TenantScope{OrgID: "org", WorkspaceID: "ws", UserID: "session"}}
	rec := RunRecord{Domain: DomainSession, RunID: "session", WorkspaceID: "ws", Spec: spec, SandboxIncarnation: 1}
	rec.Result.BundleObjectKey = "test/bundle.git"
	if _, err := NewGitGovernor(client, target, blobs).UploadBundle(t.Context(), root, "HEAD", rec.Result.BundleObjectKey); err != nil {
		t.Fatal(err)
	}
	if err := o.flushWorkspaceToS3Err(t.Context(), client, target, &rec, spec); err != nil {
		t.Fatal(err)
	}
	first, err := o.workspaceBaseline(t.Context(), rec, spec)
	if err != nil || !strings.HasPrefix(first.CheckpointID, "cp-v3-") || len(first.Files) != 0 || !reflect.DeepEqual(first.DeletedPaths, []string{"nested/deleted.txt"}) {
		t.Fatalf("first snapshot: %+v, %v", first, err)
	}

	wake := cloneSnapshotTestRepo(t, repo)
	runSnapshotTestGit(t, wake, "commit", "--allow-empty", "-m", "different clone HEAD")
	if err := NewGitGovernor(client, target, blobs).RestoreBundle(t.Context(), wake, rec.Result.BundleObjectKey); err != nil {
		t.Fatal(err)
	}
	spec.Git.WorkspacePath = wake
	writeSnapshotTestFile(t, wake, "nested/untracked.txt", "keep")
	if err := o.restoreWorkspaceFromS3(t.Context(), client, target, rec, spec); err != nil {
		t.Fatal(err)
	}
	assertSnapshotTestFile(t, wake, "nested/deleted.txt", "")
	assertSnapshotTestFile(t, wake, "nested/untracked.txt", "keep")
	writeSnapshotTestFile(t, wake, "nested/deleted.txt", "recreated")
	rec.SandboxIncarnation++
	if err := o.flushWorkspaceToS3Err(t.Context(), client, target, &rec, spec); err != nil {
		t.Fatal(err)
	}
	next, err := o.workspaceBaseline(t.Context(), rec, spec)
	if err != nil || next.ParentID != first.CheckpointID || len(next.DeletedPaths) != 0 {
		t.Fatalf("successor snapshot: %+v, %v", next, err)
	}
	spec.Git.WorkspacePath = cloneSnapshotTestRepo(t, repo)
	if err := o.restoreWorkspaceFromS3(t.Context(), client, target, rec, spec); err != nil {
		t.Fatal(err)
	}
	assertSnapshotTestFile(t, spec.Git.WorkspacePath, "nested/deleted.txt", "recreated")
}

func TestWorkspaceDeletionRejectsUnverifiedTargets(t *testing.T) {
	t.Parallel()
	repo := localSnapshotGitRepo(t)
	writeSnapshotTestFile(t, repo, "a.txt", "base a")
	writeSnapshotTestFile(t, repo, "nested/b.txt", "base b")
	runSnapshotTestGit(t, repo, "add", ".")
	runSnapshotTestGit(t, repo, "commit", "-m", "baseline")
	client, target := localSnapshotEnvd(t)
	git := NewGitGovernor(client, target, nil)
	revision, _, err := readWorkspaceGitBaseline(t.Context(), git, repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"outside baseline", "HEAD differs", "dirty", "linked directory", "linked file"} {
		t.Run(name, func(t *testing.T) {
			root := cloneSnapshotTestRepo(t, repo)
			outside := t.TempDir()
			writeSnapshotTestFile(t, outside, "b.txt", "base b")
			manifest := workspacesync.CheckpointManifest{GitRevision: revision, DeletedPaths: []string{"a.txt", "nested/b.txt"}}
			switch name {
			case "outside baseline":
				manifest.DeletedPaths = append(manifest.DeletedPaths, "untracked.txt")
				writeSnapshotTestFile(t, root, "untracked.txt", "keep")
			case "HEAD differs":
				runSnapshotTestGit(t, root, "commit", "--allow-empty", "-m", "changed HEAD")
			case "dirty":
				writeSnapshotTestFile(t, root, "nested/b.txt", "keep local edit")
			case "linked directory":
				replaceSnapshotPathWithLink(t, filepath.Join(root, "nested"), outside)
			case "linked file":
				replaceSnapshotPathWithLink(t, filepath.Join(root, "nested/b.txt"), filepath.Join(outside, "b.txt"))
			}
			if err := restoreGitWorkspaceDeletions(t.Context(), client, target, root, manifest); err == nil {
				t.Fatal("accepted unverified deletion target")
			}
			assertSnapshotTestFile(t, root, "a.txt", "base a")
			assertSnapshotTestFile(t, outside, "b.txt", "base b")
			if name == "dirty" {
				assertSnapshotTestFile(t, root, "nested/b.txt", "keep local edit")
			}
		})
	}
}

func localSnapshotGitRepo(t *testing.T) string {
	t.Helper()
	for _, command := range []string{"git", "python3"} {
		if _, err := exec.LookPath(command); err != nil {
			t.Skipf("workspace snapshot test needs %s: %v", command, err)
		}
	}
	root := snapshotTestTempDir(t)
	runSnapshotTestGit(t, root, "init", "-q")
	return root
}

func runSnapshotTestGit(t *testing.T, root string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-c", "user.name=Snapshot Test", "-c", "user.email=snapshot@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %s %v", args, out, err)
	}
}

func cloneSnapshotTestRepo(t *testing.T, repo string) string {
	t.Helper()
	root := filepath.Join(snapshotTestTempDir(t), "checkout")
	runSnapshotTestGit(t, repo, "clone", "-q", repo, root)
	return root
}

func snapshotTestTempDir(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func writeSnapshotTestFile(t *testing.T, root, rel, contents string) {
	t.Helper()
	name := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

func assertSnapshotTestFile(t *testing.T, root, rel, want string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, rel))
	if want == "" && errors.Is(err, os.ErrNotExist) {
		return
	}
	if want == "" || err != nil || string(data) != want {
		t.Fatalf("read %s = %q, %v, want %q", rel, data, err, want)
	}
}

func replaceSnapshotPathWithLink(t *testing.T, name, destination string) {
	t.Helper()
	if err := os.Rename(name, name+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(destination, name); err != nil {
		t.Fatal(err)
	}
}

func localSnapshotEnvd(t *testing.T) (*e2bclient.Client, e2bclient.EnvdTarget) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/process.Process/Start":
			runSnapshotTestProcess(w, r)
		case "/files":
			writeSnapshotTestUpload(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	client, err := e2bclient.NewClient(e2bclient.Config{APIURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	return client, e2bclient.EnvdTarget{DirectURL: server.URL}
}

func runSnapshotTestProcess(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	var request e2bclient.StartProcessRequest
	if err != nil || len(body) < 5 || json.Unmarshal(body[5:], &request) != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	p := request.Process
	cmd := exec.CommandContext(r.Context(), p.Cmd, p.Args...)
	cmd.Dir, cmd.Env = p.Cwd, append(os.Environ(), "COPYFILE_DISABLE=1")
	for name, value := range p.Envs {
		cmd.Env = append(cmd.Env, name+"="+value)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.Output()
	code := 0
	if err != nil {
		code = 1
	}
	w.Header().Set("Content-Type", "application/connect+json")
	writeConnectEvent(w, map[string]any{"event": map[string]any{"data": map[string]any{"stdout": stdout, "stderr": stderr.Bytes()}}})
	writeConnectEvent(w, map[string]any{"event": map[string]any{"end": map[string]any{"exitCode": code, "exited": true}}})
	writeConnectRawFrame(w, 0x02, []byte(`{}`))
}

func writeSnapshotTestUpload(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("path")
	if r.Method == http.MethodGet {
		body, err := os.ReadFile(name)
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		_, _ = w.Write(body)
		return
	}
	reader, err := r.MultipartReader()
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	part, err := reader.NextPart()
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	body, err := io.ReadAll(part)
	if err != nil || os.WriteFile(name, body, 0o600) != nil {
		http.Error(w, fmt.Sprintf("bad upload digest %x", sha256.Sum256(body)), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func TestWorkspaceLegacyRootAndCheckoutConversion(t *testing.T) {
	spec := RunSpec{Domain: DomainSession, Git: &GitSpec{RepositoryURL: "repo"}, Nodes: []NodeSpec{{WorkDir: "/workspace"}}}
	if root := workspaceRootForSpec(spec); root != "/workspace" {
		t.Fatal(root)
	}
	repo := localSnapshotGitRepo(t)
	writeSnapshotTestFile(t, repo, ".gitattributes", "*.txt text eol=crlf\n")
	writeSnapshotTestFile(t, repo, "line.txt", "hello\n")
	runSnapshotTestGit(t, repo, "add", ".")
	runSnapshotTestGit(t, repo, "commit", "-m", "normalized")
	root := cloneSnapshotTestRepo(t, repo)
	assertSnapshotTestFile(t, root, "line.txt", "hello\r\n")
	if err := os.Remove(filepath.Join(root, "line.txt")); err != nil {
		t.Fatal(err)
	}
	client, target := localSnapshotEnvd(t)
	blobs := transcriptstore.NewMemoryBlobSink()
	o := &Orchestrator{cfg: Config{Blobs: blobs}}
	spec.Git.WorkspacePath = root
	spec.WorkspaceScope = &workspacesync.TenantScope{OrgID: "org", WorkspaceID: "ws", UserID: "session"}
	rec := RunRecord{Domain: DomainSession, RunID: "session", WorkspaceID: "ws", Spec: spec, SandboxIncarnation: 1}
	err := o.flushWorkspaceToS3Err(t.Context(), client, target, &rec, spec)
	if err == nil || !strings.Contains(err.Error(), "checkout bytes") || rec.Result.CheckpointID != "" {
		t.Fatalf("published unverified snapshot: %v %q", err, rec.Result.CheckpointID)
	}
}
