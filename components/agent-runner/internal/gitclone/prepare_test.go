package gitclone

import (
	"context"
	clonebudget "github.com/SkyMythos-ai/fusion-harness/contracts/repositoryclone/v1"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPrepareChecksFrozenBranchAndPreservesExistingData(t *testing.T) {
	source := filepath.Join(t.TempDir(), "source")
	if err := os.Mkdir(source, 0o750); err != nil {
		t.Fatal(err)
	}
	runFixtureGit(t, source, "init", "-b", "feature/test")
	runFixtureGit(t, source, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "--allow-empty", "-m", "fixture")
	sha := strings.TrimSpace(runFixtureGit(t, source, "rev-parse", "HEAD"))
	target := filepath.Join(t.TempDir(), "checkout")
	o := Options{URL: "file://" + source, Branch: "feature/test", Revision: sha, Directory: target, Budget: clonebudget.DefaultBudget()}
	if err := Prepare(t.Context(), o); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(runFixtureGit(t, target, "symbolic-ref", "--short", "HEAD")); got != "feature/test" {
		t.Fatalf("branch=%s", got)
	}
	if err := Prepare(t.Context(), o); err == nil {
		t.Fatal("nonempty checkout overwritten")
	}
	if _, err := os.Stat(filepath.Join(target, ".git")); err != nil {
		t.Fatal("existing checkout removed", err)
	}
	o.Directory = filepath.Join(t.TempDir(), "drift")
	o.Revision = strings.Repeat("a", 40)
	if err := Prepare(t.Context(), o); err == nil {
		t.Fatal("SHA drift accepted")
	}
	if _, err := os.Stat(o.Directory); !os.IsNotExist(err) {
		t.Fatalf("failed checkout retained: %v", err)
	}
}

func TestPrepareTimeoutAndParentCancellationCleanDirectory(t *testing.T) {
	for _, mode := range []string{"total", "parent"} {
		t.Run(mode, func(t *testing.T) {
			started := make(chan struct{}, 1)
			server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				select {
				case started <- struct{}{}:
				default:
				}
				<-r.Context().Done()
			}))
			defer server.Close()
			budget := clonebudget.Budget{Total: time.Minute}
			if mode == "total" {
				budget.Total = 150 * time.Millisecond
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			o := Options{URL: server.URL + "/repo.git", Branch: "main", Directory: filepath.Join(t.TempDir(), "checkout"), Budget: budget}
			finished := make(chan error, 1)
			go func() { finished <- Prepare(ctx, o) }()
			if mode == "parent" {
				select {
				case <-started:
					cancel()
				case <-time.After(10 * time.Second):
					t.Fatal("Git did not start")
				}
			}
			select {
			case err := <-finished:
				if err == nil {
					t.Fatal("timeout succeeded")
				}
			case <-time.After(10 * time.Second):
				t.Fatal("Git did not stop")
			}
			if _, err := os.Stat(o.Directory); !os.IsNotExist(err) {
				t.Fatalf("partial directory survived: %v", err)
			}
		})
	}
}

func runFixtureGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = dir
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("fixture Git failed: %v %s", err, output)
	}
	return string(output)
}
