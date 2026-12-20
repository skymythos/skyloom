package sandboxprovider

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const specialAskpassDirectory = "helper space ' ; exit 31; #\n$dollar"

func TestGitPublicationCredentialHelperUsesPrivateScriptAndCleansAfterPushFailure(t *testing.T) {
	t.Setenv("FUSION_PUBLISH_TOKEN", "parent-credential")
	t.Setenv("GIT_ASKPASS", "/inherited/helper-must-not-run")
	t.Setenv("GIT_TERMINAL_PROMPT", "1")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	provider, sandbox, repository := askpassPublicationFixture(t)
	observed := make(chan askpassObservation, 1)
	server := httptest.NewTLSServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		username, password, ok := request.BasicAuth()
		if !ok {
			response.Header().Set("WWW-Authenticate", `Basic realm="publication-test"`)
			response.WriteHeader(http.StatusUnauthorized)
			return
		}
		observation := inspectAskpassFiles(provider.tasks[sandbox.TaskID].baseDir)
		observation.username, observation.password = username, password
		select {
		case observed <- observation:
		default:
		}
		response.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(server.Close)
	runGit(t, repository, "remote", "add", "origin", server.URL+"/owner/repository.git")
	runGit(t, repository, "config", "http.sslVerify", "false")
	runGit(t, repository, "config", "credential.helper", "!printf inherited > .git/inherited-helper-used")
	_, err := provider.Publish(t.Context(), sandbox, PublishRequest{TaskID: sandbox.TaskID, BaseBranch: "main", Token: "request-credential", Provider: "github"})
	if err == nil || !strings.Contains(err.Error(), "push Git task branch") {
		t.Fatalf("expected controlled push rejection, got %v", err)
	}
	select {
	case result := <-observed:
		if result.err != nil || result.username != "x-access-token" || result.password != "request-credential" {
			t.Fatalf("Git did not use the request-scoped shell helper: %+v", result)
		}
	default:
		t.Fatalf("Git never reached Basic authentication through credential helper: %v", err)
	}
	if current := inspectAskpassFiles(provider.tasks[sandbox.TaskID].baseDir); current.count != 0 {
		t.Fatalf("helper survived failed publication: %+v", current)
	}
	if _, err := os.Stat(filepath.Join(repository, ".git", "inherited-helper-used")); !os.IsNotExist(err) {
		t.Fatalf("publication invoked an inherited credential helper: %v", err)
	}
	if os.Getenv("FUSION_PUBLISH_TOKEN") != "parent-credential" || os.Getenv("GIT_ASKPASS") != "/inherited/helper-must-not-run" || os.Getenv("GIT_TERMINAL_PROMPT") != "1" {
		t.Fatal("publication changed the parent credential environment")
	}
}

func TestGitCredentialHelperDoesNotPersistApprovedCredentials(t *testing.T) {
	provider := NewGitWorktree(GitWorktreeConfig{})
	directory := t.TempDir()
	path, err := provider.prepareGitCredentialHelper(t.Context(), directory)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(path) })
	storePath := filepath.Join(directory, "credentials-store")
	command := provider.gitCommand(t.Context(), "-c", "credential.helper=store --file="+storePath, "-c", "credential.helper=", "-c", "credential.helper="+gitCredentialHelperCommand(path), "credential", "approve")
	command.Stdin = strings.NewReader("protocol=https\nhost=publication.example.invalid\nusername=x-access-token\npassword=request-credential\n\n")
	command.Env = append(withoutInheritedProxy(os.Environ()), "GIT_ASKPASS=", "SSH_ASKPASS=", "GIT_TERMINAL_PROMPT=0", "FUSION_PUBLISH_TOKEN=request-credential")
	if output, err := command.CombinedOutput(); err != nil || len(output) != 0 {
		t.Fatalf("credential approve=%q err=%v", output, err)
	}
	if _, err := os.Stat(storePath); !os.IsNotExist(err) {
		t.Fatalf("request credential reached inherited persistent store: %v", err)
	}
	if current := inspectAskpassFiles(directory); current.err != nil || current.count != 1 {
		t.Fatalf("credential was persisted in helper: %+v", current)
	}
}

type askpassObservation struct {
	username, password string
	count              int
	err                error
}

func inspectAskpassFiles(directory string) askpassObservation {
	files, err := filepath.Glob(filepath.Join(directory, ".git-publication-credentials-*"))
	result := askpassObservation{count: len(files), err: err}
	for _, path := range files {
		info, statErr := os.Stat(path)
		contents, readErr := os.ReadFile(path)
		result.err = errors.Join(result.err, statErr, readErr)
		if statErr == nil && info.Mode().Perm() != 0o600 {
			result.err = errors.Join(result.err, errors.New("helper is not private and non-executable"))
		}
		if strings.Contains(string(contents), "request-credential") || strings.Contains(string(contents), "parent-credential") {
			result.err = errors.Join(result.err, errors.New("credential was written to helper"))
		}
	}
	if len(files) == 0 {
		result.err = errors.Join(result.err, errors.New("no active publication helper"))
	}
	return result
}

func askpassPublicationFixture(t *testing.T) (*GitWorktree, Sandbox, string) {
	t.Helper()
	repository := filepath.Join(t.TempDir(), "repository")
	runGit(t, "", "init", "-b", "main", repository)
	path := filepath.Join(repository, "result.txt")
	if err := os.WriteFile(path, []byte("base"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repository, "add", "result.txt")
	runGit(t, repository, "-c", "user.name=Fusion Test", "-c", "user.email=fusion@example.invalid", "commit", "-m", "base")
	base := strings.TrimSpace(runGit(t, repository, "rev-parse", "HEAD"))
	runGit(t, repository, "checkout", "-b", "fusion/task-askpass")
	if err := os.WriteFile(path, []byte("delivery"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repository, "-c", "user.name=Fusion Test", "-c", "user.email=fusion@example.invalid", "commit", "-am", "delivery")
	return preparedAskpassProvider(t, repository, base)
}

func preparedAskpassProvider(t *testing.T, repository, base string) (*GitWorktree, Sandbox, string) {
	t.Helper()
	directory := filepath.Join(t.TempDir(), specialAskpassDirectory)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	provider := NewGitWorktree(GitWorktreeConfig{})
	provider.tasks["task-askpass"] = gitTask{baseDir: directory, repository: repository, branch: "fusion/task-askpass", baseRevision: base}
	return provider, Sandbox{TaskID: "task-askpass"}, repository
}

func TestGitCredentialHelperConcurrentHelpersHaveIndependentLifetimes(t *testing.T) {
	provider := NewGitWorktree(GitWorktreeConfig{})
	directory := filepath.Join(t.TempDir(), specialAskpassDirectory)
	if err := os.Mkdir(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	type result struct {
		path string
		err  error
	}
	ready := make(chan result, 2)
	for range 2 {
		go func() {
			path, err := provider.prepareGitCredentialHelper(t.Context(), directory)
			ready <- result{path, err}
		}()
	}
	first, second := <-ready, <-ready
	if first.err != nil || second.err != nil || first.path == second.path {
		t.Fatalf("helpers were not independently created: %+v %+v", first, second)
	}
	t.Cleanup(func() {
		_ = os.Remove(first.path)
		_ = os.Remove(second.path)
	})
	if err := os.Remove(first.path); err != nil {
		t.Fatal(err)
	}
	command := provider.gitCommand(t.Context(), "-c", "credential.helper=", "-c", "credential.helper="+gitCredentialHelperCommand(second.path), "-c", "core.askpass=", "credential", "fill")
	command.Stdin = strings.NewReader("protocol=https\nhost=publication.example.invalid\n\n")
	command.Env = append(withoutInheritedProxy(os.Environ()), "GIT_ASKPASS=", "SSH_ASKPASS=", "GIT_TERMINAL_PROMPT=0", "FUSION_PUBLISH_TOKEN=second-credential")
	output, err := command.CombinedOutput()
	if err != nil || !strings.Contains(string(output), "username=x-access-token\n") || !strings.Contains(string(output), "password=second-credential\n") {
		t.Fatalf("second helper failed after first cleanup: %v: %s", err, output)
	}
	if current := inspectAskpassFiles(directory); current.err != nil || current.count != 1 {
		t.Fatalf("remaining helper=%+v", current)
	}
}

func TestGitCredentialHelperPreparationFailureLeavesNoHelper(t *testing.T) {
	provider := NewGitWorktree(GitWorktreeConfig{})
	directory := t.TempDir()
	if path, err := provider.prepareGitCredentialHelper(t.Context(), filepath.Join(directory, "missing")); err == nil || path != "" {
		t.Fatalf("prepare=%q err=%v", path, err)
	}
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != 0 {
		t.Fatalf("unexpected preparation residue=%v err=%v", entries, err)
	}
}
