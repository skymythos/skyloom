package browserpreview

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func TestFilePreviewPreservesResourcesAndRejectsPrivateOrSymlinkPaths(t *testing.T) {
	directory := t.TempDir()
	for name, content := range map[string]string{"index.html": "<img src=assets/pixel.svg>", "assets/pixel.svg": "svg-pixel", "nested/index.html": "nested", ".env": "secret", ".git/config": "git-secret"} {
		file := filepath.Join(directory, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(directory, "escape")); err != nil {
		t.Fatal(err)
	}
	resolver := func(_ context.Context, w, c, scope string) (*os.Root, error) {
		if w != "w" || c != "c" || scope != "artifacts" {
			t.Fatal("wrong binding")
		}
		return os.OpenRoot(directory)
	}
	files := &fileServers{resolve: resolver, servers: map[string]*http.Server{}, urls: map[string]string{}}
	defer files.close()
	command := runnerv1.BrowserPreviewCommand{WorkspaceID: "w", ConversationID: "c", Scope: "artifacts", Path: "index.html"}
	address, err := files.open(context.Background(), command)
	if err != nil {
		t.Fatal(err)
	}
	again, err := files.open(context.Background(), command)
	if err != nil || again != address {
		t.Fatal(again, err)
	}
	base := address[:len(address)-len("index.html")]
	for name, want := range map[string]int{"index.html": 200, "assets/pixel.svg": 200, "nested/": 200, "missing": 404, ".env": 404, ".git/config": 404, "escape/secret": 404, "%2e%2e/secret": 404, "nested/%2e%2e/.env": 404} {
		response, err := http.Get(base + name)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(response.Body)
		_ = response.Body.Close()
		if response.StatusCode != want {
			t.Fatalf("%s: %d %s", name, response.StatusCode, body)
		}
	}
	request, _ := http.NewRequest("POST", address, nil)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != 405 {
		t.Fatal(response.StatusCode)
	}
}

func TestFileServiceCannotPublishAfterClose(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	root := t.TempDir()
	files := &fileServers{resolve: func(context.Context, string, string, string) (*os.Root, error) {
		close(entered)
		<-release
		return os.OpenRoot(root)
	}, servers: map[string]*http.Server{}, urls: map[string]string{}}
	done := make(chan error, 1)
	go func() {
		_, err := files.open(context.Background(), runnerv1.BrowserPreviewCommand{WorkspaceID: "w", ConversationID: "c", Scope: "artifacts", Path: "a.html"})
		done <- err
	}()
	<-entered
	files.close()
	close(release)
	if err := <-done; !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if len(files.servers) != 0 {
		t.Fatal("server published after close")
	}
}

func TestStaticPreviewRevalidatesBindingAndNeverListsDirectories(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "nested", "index.html"), []byte("<title>nested</title>"), 0o600); err != nil {
		t.Fatal(err)
	}
	var authorized atomic.Bool
	authorized.Store(true)
	resolver := func(context.Context, string, string, string) (*os.Root, error) {
		if !authorized.Load() {
			return nil, errors.New("conversation removed")
		}
		return os.OpenRoot(root)
	}
	files := &fileServers{resolve: resolver, servers: map[string]*http.Server{}, urls: map[string]string{}}
	defer files.close()
	address, err := files.open(t.Context(), runnerv1.BrowserPreviewCommand{WorkspaceID: "w", ConversationID: "c", Scope: "artifacts", Path: "nested/index.html"})
	if err != nil {
		t.Fatal(err)
	}
	base := strings.TrimSuffix(address, "nested/index.html")
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Get(base + "nested")
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusTemporaryRedirect || response.Header.Get("Location") != "nested/" {
		t.Fatal(response.StatusCode, response.Header)
	}
	response, err = client.Get(base + "empty/")
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusNotFound {
		t.Fatal("directory contents became visible", response.StatusCode)
	}
	authorized.Store(false)
	response, err = client.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusNotFound {
		t.Fatal("old static URL outlived its authoritative conversation binding", response.StatusCode)
	}
}
