package githubwiki

import (
	"context"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
)

const testToken = "wiki-test-token-not-a-real-credential"

type fixtureCredentials struct {
	mu       sync.Mutex
	value    gitconnector.ResolvedSyncCredential
	err      error
	requests []gitconnector.ReadOnlySyncRequest
}

func (c *fixtureCredentials) ResolveReadOnlySync(_ context.Context, request gitconnector.ReadOnlySyncRequest) (gitconnector.ResolvedSyncCredential, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.requests = append(c.requests, request)
	return c.value, c.err
}

func (c *fixtureCredentials) change(change func(*gitconnector.ResolvedSyncCredential)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	change(&c.value)
}

type wikiFixture struct {
	server      *httptest.Server
	credentials *fixtureCredentials
	root, work  string
	mu          sync.Mutex
	requests    []string
	hook        func(http.ResponseWriter, *http.Request) bool
}

// newWikiFixture 通过真实 Git smart HTTP 承载独立 Wiki 仓库，主仓库并不存在。
// Wiki 默认分支刻意命名为 wiki-live，用来识别错误地假定 main/master 的实现。
func newWikiFixture(t *testing.T, files map[string][]byte) *wikiFixture {
	t.Helper()
	fixture := &wikiFixture{root: t.TempDir(), work: t.TempDir()}
	initializeFixture(t, fixture, files)
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	backend := &cgi.Handler{Path: git, Args: []string{"http-backend"}, Env: []string{"GIT_PROJECT_ROOT=" + fixture.root, "GIT_HTTP_EXPORT_ALL=1"}}
	fixture.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		username, token, ok := r.BasicAuth()
		if !ok || username != "x-access-token" || token != testToken {
			w.Header().Set("WWW-Authenticate", `Basic realm="Wiki fixture"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fixture.mu.Lock()
		fixture.requests = append(fixture.requests, r.URL.Path)
		hook := fixture.hook
		fixture.mu.Unlock()
		if hook != nil && hook(w, r) {
			return
		}
		http.StripPrefix("/enterprise", backend).ServeHTTP(w, r)
	}))
	t.Cleanup(fixture.server.Close)
	fixture.credentials = &fixtureCredentials{value: gitconnector.ResolvedSyncCredential{
		Connector:          gitconnector.Connector{ID: "github", Provider: gitconnector.ProviderGitHub, BaseURL: fixture.server.URL + "/enterprise", Enabled: true, Revision: 2},
		CredentialRevision: 4, Secret: testToken,
	}}
	return fixture
}

func initializeFixture(t *testing.T, fixture *wikiFixture, files map[string][]byte) {
	t.Helper()
	fixtureGit(t, fixture.work, "init", "--quiet", "--initial-branch=wiki-live")
	for filename, content := range files {
		file := filepath.Join(fixture.work, filepath.FromSlash(filename))
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if len(files) > 0 {
		fixtureGit(t, fixture.work, "add", ".")
		fixtureGit(t, fixture.work, "commit", "--quiet", "-m", "Wiki fixture")
	}
	if err := os.MkdirAll(filepath.Join(fixture.root, "org"), 0o700); err != nil {
		t.Fatal(err)
	}
	fixtureGit(t, fixture.work, "clone", "--quiet", "--bare", fixture.work, filepath.Join(fixture.root, "org", "handbook.wiki.git"))
}

func fixtureGit(t *testing.T, directory string, arguments ...string) string {
	t.Helper()
	args := []string{"-c", "core.hooksPath=/dev/null", "-c", "user.name=Wiki Fixture", "-c", "user.email=wiki@example.test"}
	command := exec.CommandContext(t.Context(), "git", append(args, arguments...)...)
	command.Dir = directory
	command.Env = newGitSession(directory, "").environment
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("fixture Git %v: %v\n%s", arguments, err, output)
	}
	return string(output)
}

func wikiRequest() Request {
	return Request{Repository: "org/handbook", Credential: gitconnector.ReadOnlySyncRequest{
		Source: gitconnector.CredentialUser, UserID: "alice", WorkspaceID: "workspace", ConnectorID: "github",
	}}
}

func preparedReader(t *testing.T, fixture *wikiFixture, options Options) (*Reader, Request) {
	t.Helper()
	reader, err := NewReader(fixture.credentials, options)
	if err != nil {
		t.Fatal(err)
	}
	request, err := reader.Prepare(t.Context(), wikiRequest())
	if err != nil {
		t.Fatal(err)
	}
	return reader, request
}

func (f *wikiFixture) setHook(hook func(http.ResponseWriter, *http.Request) bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hook = hook
}

func findDocument(t *testing.T, snapshot Snapshot, filename string) Document {
	t.Helper()
	for _, document := range snapshot.Documents {
		if document.Path == filename {
			return document
		}
	}
	t.Fatalf("document %q missing from %#v", filename, snapshot.Documents)
	return Document{}
}
