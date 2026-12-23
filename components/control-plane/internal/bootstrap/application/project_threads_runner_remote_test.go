package application

import (
	"context"
	"net/http/cgi"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// fixtureGitRemote 通过真实 git-http-backend 暴露本地裸仓库，让夹具走正式
// clone、绑定和 Thread 同步路径，不接触外部 Git 服务。
type fixtureGitRemote struct {
	urlPrefix string
}

func newFixtureGitRemote(t *testing.T) *fixtureGitRemote {
	t.Helper()
	root := filepath.Join(t.TempDir(), "git-remote")
	repositories := filepath.Join(root, "repositories")
	if err := os.MkdirAll(repositories, 0o750); err != nil {
		t.Fatal(err)
	}
	remote := &fixtureGitRemote{}
	handler := &cgi.Handler{
		Path: filepath.Join(fixtureGitExecPath(t), "git-http-backend"),
		Env:  []string{"GIT_PROJECT_ROOT=" + repositories, "GIT_HTTP_EXPORT_ALL=1"},
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	remote.urlPrefix = server.URL
	for _, name := range []string{"fusion-console", "agent-runner"} {
		remote.createRepository(t, root, repositories, name)
	}
	return remote
}

func fixtureGitExecPath(t *testing.T) string {
	t.Helper()
	output, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Fatalf("fixture git exec path: %v", err)
	}
	return strings.TrimSpace(string(output))
}

func (r *fixtureGitRemote) repositoryURL(name string) string {
	return r.urlPrefix + "/" + name + ".git"
}

func (r *fixtureGitRemote) createRepository(t *testing.T, root, repositories, name string) {
	t.Helper()
	work := filepath.Join(root, name+"-work")
	fixtureGit(t, root, "init", "--initial-branch=main", work)
	if err := os.WriteFile(filepath.Join(work, "hello.txt"), []byte("original\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fixtureGit(t, work, "add", "hello.txt")
	fixtureGit(t, work, "-c", "user.name=ThreadFixture", "-c", "user.email=thread@example.invalid", "commit", "-m", "initial")
	fixtureGit(t, root, "clone", "--bare", work, filepath.Join(repositories, name+".git"))
	fixtureGit(t, filepath.Join(repositories, name+".git"), "symbolic-ref", "HEAD", "refs/heads/main")
}

func fixtureGit(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.CommandContext(t.Context(), "git", append([]string{"-C", directory}, args...)...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("fixture git %v: %v\n%s", args, err, output)
	}
	return string(output)
}

type fixtureRepositoryCredentials struct{}

func (fixtureRepositoryCredentials) ResolveRepositoryBinding(_ context.Context, _ identity.Principal, input api.RepositoryBinding) (api.RepositoryBinding, error) {
	parsed, err := url.Parse(input.RepositoryURL)
	if err != nil || parsed.Path == "" {
		return api.RepositoryBinding{}, workspaceagent.ErrInvalid
	}
	name := strings.TrimSuffix(path.Base(parsed.Path), ".git")
	return api.RepositoryBinding{ConnectorID: input.ConnectorID, RepositoryURL: input.RepositoryURL, Provider: "fixture", FullName: "fixture/" + name}, nil
}

func (fixtureRepositoryCredentials) ResolveRepositoryCloneCredential(context.Context, string, string, string) (conversationworkspace.RepositoryCloneCredential, error) {
	return conversationworkspace.RepositoryCloneCredential{}, nil
}

type fixtureClonePrincipals struct {
	owner identity.Principal
}

func (p fixtureClonePrincipals) ResolveActivePrincipal(context.Context, string) (identity.Principal, error) {
	return p.owner, nil
}

var _ workspaceagent.RepositoryClonePrincipalResolver = fixtureClonePrincipals{}
