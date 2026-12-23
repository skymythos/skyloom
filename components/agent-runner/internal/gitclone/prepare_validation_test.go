package gitclone

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	clonebudget "github.com/SkyMythos-ai/fusion-harness/contracts/repositoryclone/v1"
)

func TestPrepareRejectsInvalidInputsBeforeCreatingDirectory(t *testing.T) {
	cases := []struct {
		name   string
		change func(*Options)
	}{
		{"malformed URL", func(o *Options) { o.URL = "https://%invalid/repo" }},
		{"missing authority", func(o *Options) { o.URL = "https:///repo" }},
		{"relative file URL", func(o *Options) { o.URL = "file:relative" }},
		{"unsupported transport", func(o *Options) { o.URL = "ext::fixture" }},
		{"query credential", func(o *Options) { o.URL += "?token=fixture-secret" }},
		{"fragment", func(o *Options) { o.URL += "#fragment" }},
		{"HTTP credential", func(o *Options) { o.URL = "https://user:fixture-secret@git.example/repo" }},
		{"SSH password", func(o *Options) { o.URL = "ssh://git:fixture-secret@git.example/repo" }},
		{"relative target", func(o *Options) { o.Directory = "relative-checkout" }},
		{"root target", func(o *Options) { o.Directory = string(filepath.Separator) }},
		{"option branch", func(o *Options) { o.Branch = "--upload-pack=fixture" }},
		{"short revision", func(o *Options) { o.Revision = "abcdef" }},
		{"zero budget", func(o *Options) { o.Budget.Total = 0 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			target := filepath.Join(t.TempDir(), "checkout")
			o := Options{Directory: target, URL: "https://git.example/repo", Branch: "main", Budget: clonebudget.DefaultBudget()}
			tc.change(&o)
			err := Prepare(t.Context(), o)
			if err == nil || strings.Contains(err.Error(), "fixture-secret") {
				t.Fatalf("invalid input accepted or credential exposed: %v", err)
			}
			if _, err := os.Lstat(target); !os.IsNotExist(err) {
				t.Fatalf("invalid input created a checkout: %v", err)
			}
		})
	}
}

func TestPrepareAlreadyCancelledDoesNotCreateDirectory(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	target := filepath.Join(t.TempDir(), "checkout")
	err := Prepare(ctx, Options{Directory: target, URL: "https://git.example/repo", Branch: "main", Budget: clonebudget.DefaultBudget()})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled prepare: %v", err)
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatalf("cancelled prepare created a checkout: %v", err)
	}
}

func TestPrepareProtectsFilesAndSymlinkTargets(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "existing")
	if err := os.WriteFile(file, []byte("preserve"), 0o600); err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(root, "original")
	if err := os.Mkdir(directory, 0o750); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(directory, link); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{file, link} {
		err := Prepare(t.Context(), Options{Directory: target, URL: "https://git.example/repo", Branch: "main", Budget: clonebudget.DefaultBudget()})
		if err == nil {
			t.Fatalf("unsafe target accepted: %s", target)
		}
	}
	if content, err := os.ReadFile(file); err != nil || string(content) != "preserve" {
		t.Fatalf("existing file changed: %q %v", content, err)
	}
	if entries, err := os.ReadDir(directory); err != nil || len(entries) != 0 {
		t.Fatalf("symlink target changed: %v %v", entries, err)
	}
}

func TestPrepareRetryKeepsTotalDeadlineAndSafeOutput(t *testing.T) {
	requested := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		select {
		case requested <- struct{}{}:
		default:
		}
		http.Error(w, "fixture-secret", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	var output bytes.Buffer
	target := filepath.Join(t.TempDir(), "checkout")
	started := time.Now()
	err := Prepare(t.Context(), Options{Directory: target, URL: server.URL + "/repo.git", Branch: "main",
		Budget: clonebudget.Budget{Total: time.Second}, Output: &output})
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(started) > 5*time.Second {
		t.Fatalf("retry escaped total deadline: %v", err)
	}
	select {
	case <-requested:
	default:
		t.Fatal("Git did not attempt the remote request")
	}
	if !strings.Contains(output.String(), "repository fetch\n") || strings.Contains(output.String(), "fixture-secret") || strings.Contains(output.String(), server.URL) {
		t.Fatalf("unexpected repository progress: %q", output.String())
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatalf("failed retry left a checkout: %v", err)
	}
}
