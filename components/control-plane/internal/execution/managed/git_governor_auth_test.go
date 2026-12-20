package managed

import (
	"encoding/base64"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestTaskGitHTTPClonesWithRepositoryScopedAuthorization(t *testing.T) {
	root := t.TempDir()
	runGit := func(dir string, envs map[string]string, args ...string) (string, error) {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		for k, v := range envs {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	git := func(dir string, envs map[string]string, args ...string) string {
		t.Helper()
		out, err := runGit(dir, envs, args...)
		if err != nil {
			t.Fatalf("git %s: %v: %s", args[0], err, out)
		}
		return out
	}
	git(root, nil, "init", "-b", "main", "source")
	src := filepath.Join(root, "source")
	git(src, nil, "-c", "user.name=test", "-c", "user.email=test@example.test", "commit", "--allow-empty", "-m", "fixture")
	head := git(src, nil, "rev-parse", "HEAD")
	git(root, nil, "clone", "--bare", src, "project.git")
	backend := &cgi.Handler{Path: filepath.Join(git(root, nil, "--exec-path"), "git-http-backend"), Root: "/", Dir: root,
		Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}}
	var leaked atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/project.git/") && r.Header.Get("Authorization") != "" {
			leaked.Store(true)
		}
		if user, password, ok := r.BasicAuth(); !ok || user != "x-access-token" || password != "owner-token" {
			w.Header().Set("WWW-Authenticate", `Basic realm="private fixture"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	defer server.Close()
	repo := server.URL + "/project.git"
	header := "Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:owner-token"))
	env := buildGitAuthEnv(GitSpec{RepositoryURL: repo, AuthHeader: header})
	git(root, env, "clone", "--branch", "main", repo, "checkout")
	if got := git(filepath.Join(root, "checkout"), nil, "rev-parse", "HEAD"); got != head {
		t.Fatalf("checkout = %s, want %s", got, head)
	}
	if _, err := runGit(root, env, "ls-remote", server.URL+"/other.git"); err == nil || leaked.Load() {
		t.Fatal("a different repository must not receive the Task credential")
	}
}
