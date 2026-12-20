package skillsync

import (
	"context"
	"errors"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
)

type syncReaderCredentials struct {
	baseURL  string
	denied   bool
	requests []gitconnector.ReadOnlySyncRequest
}

func (c *syncReaderCredentials) ResolveReadOnlySync(_ context.Context, request gitconnector.ReadOnlySyncRequest) (gitconnector.ResolvedSyncCredential, error) {
	c.requests = append(c.requests, request)
	if c.denied {
		return gitconnector.ResolvedSyncCredential{}, gitconnector.ErrForbidden
	}
	return gitconnector.ResolvedSyncCredential{Connector: gitconnector.Connector{BaseURL: c.baseURL, Provider: gitconnector.ProviderGitHub, Revision: 2}, CredentialRevision: 4, Secret: "test-only-token"}, nil
}

func gitHTTPFixture(t *testing.T) *httptest.Server {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("Git is required for the reader contract")
	}
	root, work := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "org"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "SKILL.md"), []byte("---\nname: reader-test\ndescription: Read-only test\nversion: 1.0.0\n---\n\nRead the repository.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-b", "main"}, {"add", "SKILL.md"}, {"-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "-m", "fixture"}, {"clone", "--bare", work, filepath.Join(root, "org", "skills.git")}} {
		cmd := exec.CommandContext(t.Context(), git, args...)
		cmd.Dir = work
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("Git fixture: %v %s", err, output)
		}
	}
	backend := &cgi.Handler{Path: git, Args: []string{"http-backend"}, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, token, ok := r.BasicAuth()
		if !ok {
			w.Header().Set("WWW-Authenticate", `Basic realm="readonly"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if user != "x-access-token" || token != "test-only-token" {
			t.Error("Git used an unexpected credential identity")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server
}

func TestGitCLIReaderFreezesAuthorizationAndReadsWithoutInheritedHelpers(t *testing.T) {
	server := gitHTTPFixture(t)
	credentials := &syncReaderCredentials{baseURL: server.URL}
	reader, err := NewGitCLIReader(credentials)
	if err != nil {
		t.Fatal(err)
	}
	request := GitReadRequest{SourceID: "source", GitServiceID: "git", Repository: "org/skills", Ref: "main", Credential: gitconnector.ReadOnlySyncRequest{Source: gitconnector.CredentialWorkspace, WorkspaceID: "a", ConnectorID: "git"}}
	grant, err := reader.Prepare(t.Context(), request)
	if err != nil || grant.Credential.CredentialRevision != 4 || grant.Credential.ConnectorRevision != 2 {
		t.Fatalf("grant %#v %v", grant, err)
	}
	if err := reader.Authorize(t.Context(), grant); err != nil {
		t.Fatal(err)
	}
	snapshot, err := reader.Read(t.Context(), grant)
	if err != nil || len(snapshot.Skills) != 1 || snapshot.Skills[0].Name != "reader-test" {
		t.Fatalf("read %#v %v", snapshot, err)
	}
	credentials.denied = true
	if _, err := reader.Read(t.Context(), grant); !errors.Is(err, gitconnector.ErrForbidden) {
		t.Fatal(err)
	}
	request.Ref = "--upload-pack=evil"
	if _, err := reader.Read(t.Context(), request); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := NewGitCLIReader(nil); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}

}
