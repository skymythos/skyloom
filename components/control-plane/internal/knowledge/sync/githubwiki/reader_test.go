package githubwiki

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
)

func TestReaderUsesWikiDefaultHEADAndPreservesMarkup(t *testing.T) {
	fixture := newWikiFixture(t, map[string][]byte{
		"Home.md": []byte("# Wiki live\n"), "Guide.textile": []byte("h1. Textile 原文\n"),
		"nested/中文.md": []byte("# 中文正文\n"), "_Sidebar.md": []byte("layout"), "_Footer.md": []byte("layout"), "images/logo.png": {0x89, 'P', 'N', 'G'},
	})
	reader, request := preparedReader(t, fixture, Options{})
	if request.Credential.ConnectorRevision != 2 || request.Credential.CredentialRevision != 4 {
		t.Fatalf("authorization was not frozen: %#v", request)
	}
	snapshot, err := reader.Read(t.Context(), request)
	if err != nil || len(snapshot.Documents) != 3 || snapshot.CommittedAt.IsZero() || !objectIDPattern.MatchString(snapshot.Commit) {
		t.Fatalf("snapshot %#v: %v", snapshot, err)
	}
	home := findDocument(t, snapshot, "Home.md")
	if home.Title != "Home" || home.MediaType != "text/markdown" || string(home.Content) != "# Wiki live\n" || home.CanonicalURL != fixture.server.URL+"/enterprise/org/handbook/wiki/Home" || !objectIDPattern.MatchString(home.Revision) {
		t.Fatalf("home %#v", home)
	}
	textile := findDocument(t, snapshot, "Guide.textile")
	if textile.MediaType != "text/plain" || string(textile.Content) != "h1. Textile 原文\n" {
		t.Fatalf("Textile must remain plain source: %#v", textile)
	}
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	for _, requestPath := range fixture.requests {
		if !strings.HasPrefix(requestPath, "/enterprise/org/handbook.wiki.git/") {
			t.Fatalf("read outside the independent Wiki: %s", requestPath)
		}
	}
}

func TestReaderBlobRevisionDoesNotChangeWhenAnotherPageChanges(t *testing.T) {
	fixture := newWikiFixture(t, map[string][]byte{"Home.md": []byte("Home"), "Guide.md": []byte("Guide")})
	reader, request := preparedReader(t, fixture, Options{})
	first, err := reader.Read(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fixture.work, "Guide.md"), []byte("Guide changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	fixtureGit(t, fixture.work, "add", ".")
	fixtureGit(t, fixture.work, "commit", "--quiet", "-m", "update guide")
	fixtureGit(t, fixture.work, "push", "--quiet", filepath.Join(fixture.root, "org", "handbook.wiki.git"), "wiki-live")
	second, err := reader.Read(t.Context(), request)
	if err != nil || first.Commit == second.Commit || findDocument(t, first, "Home.md").Revision != findDocument(t, second, "Home.md").Revision || findDocument(t, first, "Guide.md").Revision == findDocument(t, second, "Guide.md").Revision {
		t.Fatalf("incorrect immutable blob identities: %v", err)
	}
}

// 远端仍允许旧 token fetch 时，运行中个人凭据旋转也必须阻止返回可导入快照。
func TestReaderRechecksCurrentAuthorizationAfterFetch(t *testing.T) {
	fixture := newWikiFixture(t, map[string][]byte{"Home.md": []byte("Home")})
	reader, request := preparedReader(t, fixture, Options{})
	var rotate sync.Once
	fixture.setHook(func(http.ResponseWriter, *http.Request) bool {
		rotate.Do(func() {
			fixture.credentials.change(func(value *gitconnector.ResolvedSyncCredential) { value.CredentialRevision++ })
		})
		return false
	})
	snapshot, err := reader.Read(t.Context(), request)
	if !errors.Is(err, gitconnector.ErrRevisionConflict) || snapshot.Commit != "" || len(snapshot.Documents) != 0 {
		t.Fatalf("late authorization accepted: %#v %v", snapshot, err)
	}
}

func TestReaderCancellationStopsGitHTTPChildrenAndCleansDirectory(t *testing.T) {
	fixture := newWikiFixture(t, map[string][]byte{"Home.md": []byte("Home")})
	reader, request := preparedReader(t, fixture, Options{})
	temporary := t.TempDir()
	t.Setenv("TMPDIR", temporary)
	started, disconnected := make(chan struct{}), make(chan struct{})
	fixture.setHook(func(_ http.ResponseWriter, request *http.Request) bool {
		close(started)
		<-request.Context().Done()
		close(disconnected)
		return true
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan error, 1)
	go func() { _, err := reader.Read(ctx, request); result <- err }()
	awaitSignal(t, started)
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Git remained blocked after context cancellation")
	}
	awaitSignal(t, disconnected)
	assertEmptyDirectory(t, temporary)
}

func TestReaderIgnoresInheritedGitHelpersAndDoesNotPersistSecret(t *testing.T) {
	fixture := newWikiFixture(t, map[string][]byte{"Home.md": []byte("Home")})
	reader, request := preparedReader(t, fixture, Options{})
	temporary := t.TempDir()
	marker := filepath.Join(t.TempDir(), "inherited-helper-ran")
	t.Setenv("TMPDIR", temporary)
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "credential.helper")
	t.Setenv("GIT_CONFIG_VALUE_0", "!touch "+marker)
	fixture.setHook(func(http.ResponseWriter, *http.Request) bool {
		assertNoStoredSecret(t, temporary)
		return false
	})
	if _, err := reader.Read(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("inherited helper was used: %v", err)
	}
	assertEmptyDirectory(t, temporary)
}

func awaitSignal(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(5 * time.Second):
		t.Fatal("expected Git HTTP checkpoint was not reached")
	}
}

func assertEmptyDirectory(t *testing.T, directory string) {
	t.Helper()
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != 0 {
		t.Fatalf("temporary Wiki data retained: %v %v", entries, err)
	}
}

func assertNoStoredSecret(t *testing.T, directory string) {
	t.Helper()
	err := filepath.WalkDir(directory, func(filename string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := os.ReadFile(filename)
		if strings.Contains(string(content), testToken) {
			t.Errorf("credential stored in %s", filename)
		}
		return err
	})
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Errorf("inspect temporary files: %v", err)
	}
}
