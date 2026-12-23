package kubeworkload

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRepositoryCloneScriptChecksOutNamedBranch(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "fusion-harness")
	build := exec.CommandContext(t.Context(), "go", "build", "-p", "2", "-o", binary, "./cmd/fusion-harness")
	build.Dir = "../../../../agent-runner"
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build repository preparer: %v: %s", err, output)
	}
	source := filepath.Join(t.TempDir(), "origin")
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-b", "feature/config", source)
	if err := os.WriteFile(filepath.Join(source, "README"), []byte("base"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("-C", source, "add", ".")
	git("-C", source, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-m", "base")
	revision := git("-C", source, "rev-parse", "HEAD")
	git("-C", source, "tag", "only-tag")
	for _, tc := range []struct {
		name, branch, revision string
		wantError              bool
	}{
		{"branch", "feature/config", revision, false},
		{"missing", "missing", revision, true},
		{"tag", "only-tag", revision, true},
		{"drift", "feature/config", strings.Repeat("a", 40), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			repo := filepath.Join(root, "repository")
			container := repositoryCloneContainer("fixture", Task{RepositoryURL: "file://" + source, BaseBranch: tc.branch, BaseRevision: tc.revision}, "unused")
			script := container["command"].([]string)[2]
			// 仅替换容器挂载路径与正式二进制位置，执行生产监督入口和真实 Git。
			script = strings.NewReplacer("/workspace/repository", repo, "/tmp/fusion-askpass", filepath.Join(root, "askpass"), "/app/fusion-harness", binary).Replace(script)
			cmd := exec.Command("sh", "-ec", script)
			cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
			for _, raw := range container["env"].([]any) {
				env := raw.(map[string]any)
				cmd.Env = append(cmd.Env, env["name"].(string)+"="+env["value"].(string))
			}
			out, err := cmd.CombinedOutput()
			if (err != nil) != tc.wantError {
				t.Fatalf("clone error=%v wantError=%v: %s", err, tc.wantError, out)
			}
			if tc.wantError {
				return
			}
			if got := git("-C", repo, "symbolic-ref", "--short", "HEAD"); got != tc.branch {
				t.Fatalf("branch=%q want=%q", got, tc.branch)
			}
			if got := git("-C", repo, "rev-parse", "@{upstream}"); got != revision {
				t.Fatalf("upstream=%q want=%q", got, revision)
			}
		})
	}
}
