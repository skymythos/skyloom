package githubwiki

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
)

func TestReaderRejectsPartialOversizedOrEmptyContent(t *testing.T) {
	fixture := newWikiFixture(t, map[string][]byte{"Home.md": []byte("Home"), "Guide.md": []byte("Guide")})
	for name, options := range map[string]Options{
		"document count": {MaxDocuments: 1}, "single file": {MaxFileBytes: 1},
		"total text": {MaxTotalBytes: 8}, "repository disk": {MaxRepositoryBytes: 1},
	} {
		t.Run(name, func(t *testing.T) {
			reader, request := preparedReader(t, fixture, options)
			snapshot, err := reader.Read(t.Context(), request)
			if !errors.Is(err, ErrLimit) || snapshot.Commit != "" || len(snapshot.Documents) != 0 {
				t.Fatalf("limit returned partial success: %#v %v", snapshot, err)
			}
		})
	}
	for name, files := range map[string]map[string][]byte{
		"uninitialized": {}, "only assets": {"image.png": {1, 2}}, "invalid text": {"Home.md": {0xff, 0xfe}},
	} {
		t.Run(name, func(t *testing.T) {
			empty := newWikiFixture(t, files)
			reader, request := preparedReader(t, empty, Options{})
			snapshot, err := reader.Read(t.Context(), request)
			if err == nil || snapshot.Commit != "" || len(snapshot.Documents) != 0 {
				t.Fatalf("unusable Wiki returned success: %#v %v", snapshot, err)
			}
		})
	}
}

func TestReaderRefusesSymlinksAndRemoteAuthenticationFailures(t *testing.T) {
	fixture := newWikiFixture(t, map[string][]byte{"Home.md": []byte("Home")})
	if err := os.Symlink("/outside-wiki.md", filepath.Join(fixture.work, "Link.md")); err != nil {
		t.Fatal(err)
	}
	fixtureGit(t, fixture.work, "add", ".")
	fixtureGit(t, fixture.work, "commit", "--quiet", "-m", "symlink fixture")
	fixtureGit(t, fixture.work, "push", "--quiet", filepath.Join(fixture.root, "org", "handbook.wiki.git"), "wiki-live")
	reader, request := preparedReader(t, fixture, Options{})
	if _, err := reader.Read(t.Context(), request); !errors.Is(err, ErrContent) {
		t.Fatalf("symlink accepted: %v", err)
	}
	fixture.setHook(func(w http.ResponseWriter, _ *http.Request) bool { w.WriteHeader(http.StatusUnauthorized); return true })
	if snapshot, err := reader.Read(t.Context(), request); !errors.Is(err, ErrUnavailable) || snapshot.Commit != "" || strings.Contains(err.Error(), testToken) {
		t.Fatalf("remote authorization failure returned success or secret: %#v %v", snapshot, err)
	}
}

func TestAuthorizationOnlyUsesCurrentPersonalGitHubCredential(t *testing.T) {
	fixture := newWikiFixture(t, map[string][]byte{"Home.md": []byte("Home")})
	reader, request := preparedReader(t, fixture, Options{})
	fixture.credentials.change(func(value *gitconnector.ResolvedSyncCredential) { value.CredentialRevision++ })
	if err := reader.Authorize(t.Context(), request); !errors.Is(err, gitconnector.ErrRevisionConflict) {
		t.Fatalf("historical credential accepted: %v", err)
	}
	fixture.credentials.change(func(value *gitconnector.ResolvedSyncCredential) {
		value.CredentialRevision--
		value.Connector.Revision++
	})
	if err := reader.Authorize(t.Context(), request); !errors.Is(err, gitconnector.ErrRevisionConflict) {
		t.Fatalf("changed connector accepted: %v", err)
	}
	fixture.credentials.mu.Lock()
	for _, call := range fixture.credentials.requests {
		if call.CredentialRevision != 0 || call.ConnectorRevision != 0 {
			t.Errorf("resolved historical instead of current authorization: %#v", call)
		}
	}
	fixture.credentials.err = gitconnector.ErrForbidden
	fixture.credentials.mu.Unlock()
	if err := reader.Authorize(t.Context(), request); !errors.Is(err, gitconnector.ErrForbidden) {
		t.Fatalf("membership revocation lost: %v", err)
	}
}

func TestPrepareRejectsInvalidIdentityAndRepositoryWithoutFallback(t *testing.T) {
	fixture := newWikiFixture(t, map[string][]byte{"Home.md": []byte("Home")})
	reader, _ := preparedReader(t, fixture, Options{})
	for _, repository := range []string{"", "https://evil.example/repo", "../repo", "owner/..", "owner/repo/extra", "owner/repo?token=other", "--upload-pack=evil"} {
		request := wikiRequest()
		request.Repository = repository
		if _, err := reader.Prepare(t.Context(), request); !errors.Is(err, ErrInvalid) {
			t.Fatalf("repository %q accepted: %v", repository, err)
		}
	}
	for _, source := range []gitconnector.CredentialSource{gitconnector.CredentialAnonymous, gitconnector.CredentialWorkspace, ""} {
		request := wikiRequest()
		request.Credential.Source = source
		if _, err := reader.Prepare(t.Context(), request); !errors.Is(err, ErrInvalid) {
			t.Fatalf("credential fallback %q accepted: %v", source, err)
		}
	}
	if _, err := reader.Read(t.Context(), wikiRequest()); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unprepared read accepted: %v", err)
	}
	fixture.credentials.change(func(value *gitconnector.ResolvedSyncCredential) {
		value.Connector.Provider = gitconnector.ProviderGitLab
	})
	if _, err := reader.Prepare(t.Context(), wikiRequest()); !errors.Is(err, ErrInvalid) {
		t.Fatalf("GitLab presented as GitHub Wiki: %v", err)
	}
}

func TestConstructorBudgetsAndCanceledCalls(t *testing.T) {
	if _, err := NewReader(nil, Options{}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	for _, options := range []Options{{MaxDocuments: -1}, {MaxDocuments: 10001}, {MaxFileBytes: -1}, {MaxFileBytes: 65 << 20}, {MaxTotalBytes: -1}, {MaxTotalBytes: 257 << 20}, {MaxRepositoryBytes: -1}, {MaxRepositoryBytes: 2 << 30}, {Timeout: -time.Second}, {Timeout: 11 * time.Minute}} {
		if _, err := NewReader(&fixtureCredentials{}, options); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid options %#v: %v", options, err)
		}
	}
	reader, err := NewReader(&fixtureCredentials{}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := reader.Prepare(ctx, wikiRequest()); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled authorization: %v", err)
	}
}

func TestDocumentFormatAndTreeBoundaries(t *testing.T) {
	for _, extension := range []string{"markdown", "mdown", "mkdn", "md", "textile", "rdoc", "org", "creole", "mediawiki", "wiki", "rst", "asciidoc", "adoc", "asc", "pod", "txt"} {
		if title, media := documentFormat("日本語." + extension); title != "日本語" || media == "" {
			t.Fatalf("supported markup %s rejected: %s %s", extension, title, media)
		}
	}
	for _, filename := range []string{"_Sidebar.md", "_Footer.markdown", "photo.png", "program.sh"} {
		if _, media := documentFormat(filename); media != "" {
			t.Fatalf("non-document accepted: %s", filename)
		}
	}
	for _, entry := range []string{"garbage", "120000 blob " + strings.Repeat("a", 40) + " 2\tLink.md", "160000 commit " + strings.Repeat("a", 40) + " -\tmodule", "100644 blob x 2\tHome.md", "100644 blob " + strings.Repeat("a", 40) + " -2\tHome.md", "100644 blob " + strings.Repeat("a", 40) + " 2\t../escape.md"} {
		if _, err := parseTreeFile([]byte(entry)); !errors.Is(err, ErrContent) {
			t.Fatalf("malformed tree accepted: %s %v", entry, err)
		}
	}
	reader, _ := NewReader(&fixtureCredentials{}, Options{})
	if _, err := reader.documentFiles(bytes.Repeat([]byte{0}, treeEntryLimit+2)); !errors.Is(err, ErrLimit) {
		t.Fatalf("unbounded tree accepted: %v", err)
	}
}

func TestGitTransportAndOutputDoNotExposeCredentials(t *testing.T) {
	for _, base := range []string{"ssh://git@host", "https://token@host", "https://host?query", "https://host#fragment", "file:///tmp/wiki", "https://host?"} {
		if _, _, err := wikiRemote(base, "org/repo"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("unsafe remote %s: %v", base, err)
		}
	}
	remote, web, err := wikiRemote("https://github.example/root/", "org/repo")
	if err != nil || remote != "https://github.example/root/org/repo.wiki.git" || web != "https://github.example/root/org/repo/wiki" {
		t.Fatalf("enterprise URL: %s %s %v", remote, web, err)
	}
	encoded := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + testToken))
	if value := redact(testToken+" "+encoded, testToken); strings.Contains(value, testToken) || strings.Contains(value, encoded) {
		t.Fatalf("credential in diagnostic: %s", value)
	}
	buffer := limitedOutput{limit: 3}
	count, err := buffer.Write([]byte("abcdef"))
	if count != 6 || err != nil || !buffer.exceeded || buffer.buffer.String() != "abc" {
		t.Fatalf("unbounded output: %#v %d %v", buffer, count, err)
	}
	if count, err := buffer.Write([]byte("more")); count != 4 || err != nil || buffer.buffer.String() != "abc" {
		t.Fatalf("output did not continue draining: %d %v", count, err)
	}
}

func TestGitCommandErrorIsRedactedAndOutputLimited(t *testing.T) {
	directory := t.TempDir()
	script := "#!/bin/sh\nprintf '%s' \"$FUSION_GIT_SYNC_TOKEN\" >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(directory, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", directory+string(os.PathListSeparator)+os.Getenv("PATH"))
	session := newGitSession(directory, testToken)
	if _, err := session.run(t.Context(), 3, readHead, ""); !errors.Is(err, ErrUnavailable) || strings.Contains(err.Error(), testToken) {
		t.Fatalf("command diagnostic leaked: %v", err)
	}
	if err := os.WriteFile(filepath.Join(directory, "git"), []byte("#!/bin/sh\nprintf 'abcdef'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := session.run(t.Context(), 3, readHead, ""); !errors.Is(err, ErrLimit) {
		t.Fatalf("oversized command accepted: %v", err)
	}
	if _, err := session.run(t.Context(), 8, readHead, ""); err != nil {
		t.Fatalf("bounded successful command failed: %v", err)
	}
}

func TestGitOperationsRejectUnvalidatedArguments(t *testing.T) {
	session := newGitSession(t.TempDir(), testToken)
	for _, input := range []struct {
		operation gitOperation
		target    string
	}{
		{operation: "push"}, {operation: cloneWiki, target: "https://example.test/repo.git"},
		{operation: cloneWiki, target: "ssh://git@example.test/repo.wiki.git"},
		{operation: readBlob, target: "--filters"}, {operation: readHead, target: "other-ref"},
	} {
		if _, err := session.run(t.Context(), 100, input.operation, input.target); !errors.Is(err, ErrInvalid) {
			t.Fatalf("unvalidated Git operation accepted: %#v %v", input, err)
		}
	}
	if result := documentURL("https://example.test/org/repo/wiki", "nested/中文.md"); result != "https://example.test/org/repo/wiki/nested/%E4%B8%AD%E6%96%87" {
		t.Fatalf("nested document address lost its path: %s", result)
	}
}

func TestTruncatedDiagnosticCannotExposeCredentialFragments(t *testing.T) {
	buffer := limitedOutput{limit: 4}
	_, _ = buffer.Write([]byte(testToken))
	if value := diagnosticMessage(buffer, testToken); value != "remote diagnostic exceeded limit" {
		t.Fatalf("partial credential remained in truncated diagnostic: %q", value)
	}
	fixture := newWikiFixture(t, map[string][]byte{"Home.md": []byte("Home")})
	reader, _ := preparedReader(t, fixture, Options{})
	for _, secret := range []string{"", "token\npassword=other", "token\x00suffix", strings.Repeat("a", 4097)} {
		fixture.credentials.change(func(value *gitconnector.ResolvedSyncCredential) { value.Secret = secret })
		if _, err := reader.Prepare(t.Context(), wikiRequest()); !errors.Is(err, gitconnector.ErrSecretUnavailable) {
			t.Fatalf("invalid credential helper value accepted: %v", err)
		}
	}
}
