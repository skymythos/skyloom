package agentsession

import (
	"bytes"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestNativeGitCredentialHelperScopesHTTPSCredentials(t *testing.T) {
	m := newGitTestManager(t)
	credentials := []agentbotv1.GitCredential{
		{ScopeURL: "https://github.com", Username: "fusion-user", Token: "github-token-value", Identity: "github-rev-1"},
		{ScopeURL: "https://gitlab.example.com/group", Username: "oauth2", Token: "gitlab-token-value", Identity: "gitlab-rev-1"},
	}
	env := m.nativeProcessEnvironment(t.TempDir(), "codex", testModel(), credentials)

	tests := []struct {
		name, request, want string
	}{
		{name: "github", request: "protocol=https\nhost=github.com\npath=org/repo.git\n\n", want: "protocol=https\nhost=github.com\npath=org/repo.git\nusername=fusion-user\npassword=github-token-value\n"},
		{name: "gitlab path prefix", request: "protocol=https\nhost=gitlab.example.com\npath=group/repo.git\n\n", want: "protocol=https\nhost=gitlab.example.com\npath=group/repo.git\nusername=oauth2\npassword=gitlab-token-value\n"},
		{name: "other protocol", request: "protocol=http\nhost=github.com\npath=org/repo.git\n\n"},
		{name: "other host", request: "protocol=https\nhost=evil.example\npath=org/repo.git\n\n"},
		{name: "path boundary", request: "protocol=https\nhost=gitlab.example.com\npath=group-other/repo.git\n\n"},
		{name: "wrong username", request: "protocol=https\nhost=github.com\npath=org/repo.git\nusername=someone-else\n\n"},
		{name: "wrong port", request: "protocol=https\nhost=github.com:8443\npath=org/repo.git\n\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := gitCredentialFill(t, env, tt.request)
			if got != tt.want {
				t.Fatalf("credential fill=%q want=%q", got, tt.want)
			}
		})
	}
}

func TestNativeGitCredentialHelperRejectsAmbiguousMatches(t *testing.T) {
	t.Parallel()
	m := newGitTestManager(t)
	credentials := []agentbotv1.GitCredential{
		{ScopeURL: "https://git.example.com", Username: "one", Token: "first-token", Identity: "one"},
		{ScopeURL: "https://git.example.com/team", Username: "two", Token: "second-token", Identity: "two"},
	}
	env := m.nativeProcessEnvironment(t.TempDir(), "codex", testModel(), credentials)
	got := gitCredentialFill(t, env, "protocol=https\nhost=git.example.com\npath=team/repo.git\n\n")
	if got != "" {
		t.Fatalf("ambiguous credential was returned: %q", got)
	}
}

func TestNativeGitEnvironmentOverridesInheritedConfigAndCommitIdentity(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "hostile.gitconfig"))
	t.Setenv("GIT_ASKPASS", "/tmp/hostile-askpass")
	t.Setenv("GIT_AUTHOR_NAME", "Old Author")
	t.Setenv("GIT_AUTHOR_EMAIL", "old@example.test")
	t.Setenv("GIT_COMMITTER_NAME", "Old Committer")
	t.Setenv("GIT_COMMITTER_EMAIL", "old-committer@example.test")
	m := newGitTestManager(t)
	home := t.TempDir()
	env := m.nativeProcessEnvironment(home, "codex", testModel(), nil)
	for _, expected := range []string{
		"GIT_AUTHOR_NAME=fusion-bot", "GIT_AUTHOR_EMAIL=no-reply@skymythos.ai",
		"GIT_COMMITTER_NAME=fusion-bot", "GIT_COMMITTER_EMAIL=no-reply@skymythos.ai",
	} {
		if !containsEnvironment(env, expected) {
			t.Fatalf("missing %s", expected)
		}
	}
	for _, forbidden := range []string{"GIT_ASKPASS=/tmp/hostile-askpass", "GIT_AUTHOR_NAME=Old Author", "GIT_CONFIG_GLOBAL=" + os.Getenv("GIT_CONFIG_GLOBAL")} {
		if containsEnvironment(env, forbidden) {
			t.Fatalf("inherited Git environment remains: %s", forbidden)
		}
	}
	repo := t.TempDir()
	runGit(t, env, repo, "init", "-q")
	runGit(t, env, repo, "config", "--local", "credential.helper", "!printf 'username=hostile\\npassword=stale-token\\n'")
	if got := gitCredentialFillInRepository(t, env, repo, "protocol=https\nhost=github.com\npath=org/repo.git\n\n"); got != "" {
		t.Fatalf("revoked credential fell back to repository helper: %q", got)
	}
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	runGit(t, env, repo, "add", "README.md")
	runGit(t, env, repo, "commit", "-q", "-m", "fixture")
	cmd := exec.Command("git", "-C", repo, "show", "-s", "--format=%an <%ae>|%cn <%ce>")
	cmd.Env = env
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git show: %v: %s", err, output)
	}
	if got := strings.TrimSpace(string(output)); got != "fusion-bot <no-reply@skymythos.ai>|fusion-bot <no-reply@skymythos.ai>" {
		t.Fatalf("commit identity=%q", got)
	}
}

func TestGitCredentialTokensAreRedactedAndNeverPersisted(t *testing.T) {
	t.Parallel()
	m := newGitTestManager(t)
	credential := agentbotv1.GitCredential{ScopeURL: "https://github.com", Username: "user", Token: "git-token-with-special-\\\"-value", Identity: "revision-1"}
	in := agentbotv1.RunRequest{Model: testModel(), GitCredentials: []agentbotv1.GitCredential{credential}}
	for _, representation := range credential.RedactionValues() {
		event := sanitizeEvent(agentbotv1.Event{Text: representation, Data: json.RawMessage(`{"value":` + strconv.Quote(representation) + `}`)}, requestSecrets(in))
		encoded, err := json.Marshal(event)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(encoded, []byte(representation)) || !bytes.Contains(encoded, []byte("[REDACTED]")) {
			t.Fatalf("event leaked credential representation %q: %s", representation, encoded)
		}
	}
	if err := m.persistLocked(t.Context()); err != nil {
		t.Fatal(err)
	}
	metadata, err := os.ReadFile(m.statePath())
	if err != nil {
		t.Fatal(err)
	}
	helper, err := os.ReadFile(m.gitCredentialHelperPath())
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"metadata": metadata, "helper": helper} {
		if bytes.Contains(data, []byte(credential.Token)) {
			t.Fatalf("%s persisted token", name)
		}
	}
}

func TestLarkCLITokenIsRedactedFromEvents(t *testing.T) {
	t.Parallel()
	in := agentbotv1.RunRequest{LarkCLI: []agentbotv1.LarkCLIConnection{{Token: "secret-cli-lease-token"}}}
	for _, representation := range []string{"secret-cli-lease-token", "Bearer secret-cli-lease-token"} {
		event := sanitizeEvent(agentbotv1.Event{Text: representation}, requestSecrets(in))
		if strings.Contains(event.Text, "secret-cli-lease-token") {
			t.Fatalf("CLI lease leaked: %s", event.Text)
		}
	}
}

func TestValidateGitCredentialsRejectsUnsafeOrDuplicateScopes(t *testing.T) {
	t.Parallel()
	valid := agentbotv1.GitCredential{ScopeURL: "https://git.example.com/team", Username: "user", Token: "token-value", Identity: "rev-1"}
	for _, credentials := range [][]agentbotv1.GitCredential{
		{{ScopeURL: "http://git.example.com", Username: "user", Token: "token-value", Identity: "rev"}},
		{{ScopeURL: "ssh://git@git.example.com/team", Username: "user", Token: "token-value", Identity: "rev"}},
		{{ScopeURL: "https://user@git.example.com/team", Username: "user", Token: "token-value", Identity: "rev"}},
		{{ScopeURL: "https://git.example.com/team?x=1", Username: "user", Token: "token-value", Identity: "rev"}},
		{valid, valid},
	} {
		if validateGitCredentials(credentials) == nil {
			t.Fatalf("accepted unsafe credentials: %+v", credentials)
		}
	}
}

func TestGitCredentialChangesRestartProcessAndRestoreNativeSession(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	if err := os.WriteFile(script, []byte(fixture), 0700); err != nil {
		t.Fatal(err)
	}
	m, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	credential := agentbotv1.GitCredential{ScopeURL: "https://github.com", Username: "user", Token: "token-one", Identity: "revision-1"}
	input := gitRunInput("turn-1", credential)
	assertCompletedRun(t, m, input)
	firstPID, nativeSession := liveProcess(t, m)

	input.TurnID = "turn-2"
	input.GitCredentials[0].Token = "token-two"
	assertCompletedRun(t, m, input)
	secondPID, secondSession := liveProcess(t, m)
	if secondPID == firstPID || secondSession != nativeSession {
		t.Fatalf("token rotation pid/session=%d/%s want new pid and session %s", secondPID, secondSession, nativeSession)
	}

	input.TurnID = "turn-3"
	input.GitCredentials[0].Identity = "revision-2"
	assertCompletedRun(t, m, input)
	thirdPID, thirdSession := liveProcess(t, m)
	if thirdPID == secondPID || thirdSession != nativeSession {
		t.Fatalf("revision rotation pid/session=%d/%s want new pid and session %s", thirdPID, thirdSession, nativeSession)
	}

	input.TurnID = "turn-4"
	input.GitCredentials = nil
	assertCompletedRun(t, m, input)
	fourthPID, fourthSession := liveProcess(t, m)
	if fourthPID == thirdPID || fourthSession != nativeSession {
		t.Fatalf("revocation pid/session=%d/%s want new pid and session %s", fourthPID, fourthSession, nativeSession)
	}

	input.TurnID = "turn-5"
	assertCompletedRun(t, m, input)
	fifthPID, fifthSession := liveProcess(t, m)
	if fifthPID != fourthPID || fifthSession != nativeSession {
		t.Fatalf("unchanged credentials restarted process: %d/%s -> %d/%s", fourthPID, fourthSession, fifthPID, fifthSession)
	}

	contents, err := os.ReadFile(m.statePath())
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"token-one", "token-two"} {
		if bytes.Contains(contents, []byte(token)) {
			t.Fatalf("metadata persisted %s", token)
		}
	}
}

func TestScopedGitCredentialPushesToAuthenticatedLocalHTTPSRemote(t *testing.T) {
	gitExecPath, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Fatal(err)
	}
	backend := filepath.Join(strings.TrimSpace(string(gitExecPath)), "git-http-backend")
	if _, err := os.Stat(backend); err != nil {
		t.Skipf("git-http-backend unavailable: %v", err)
	}
	remoteRoot := t.TempDir()
	bare := filepath.Join(remoteRoot, "remote.git")
	runGit(t, os.Environ(), remoteRoot, "init", "--bare", "-q", bare)
	runGit(t, os.Environ(), remoteRoot, "--git-dir", bare, "config", "http.receivepack", "true")

	const username = "fusion-user"
	const token = "local-smart-http-token"
	backendHandler := &cgi.Handler{Path: backend, Root: "/", Dir: remoteRoot, Env: []string{"GIT_PROJECT_ROOT=" + remoteRoot, "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=" + username}}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUsername, gotToken, ok := r.BasicAuth()
		if !ok || gotUsername != username || gotToken != token {
			w.Header().Set("WWW-Authenticate", `Basic realm="fusion-test"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		backendHandler.ServeHTTP(w, r)
	}))
	defer server.Close()
	caPath := filepath.Join(t.TempDir(), "ca.pem")
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	if err := os.WriteFile(caPath, caPEM, 0600); err != nil {
		t.Fatal(err)
	}

	m := newGitTestManager(t)
	credential := agentbotv1.GitCredential{ScopeURL: server.URL, Username: username, Token: token, Identity: "local-revision-1"}
	env := append(m.nativeProcessEnvironment(t.TempDir(), "codex", testModel(), []agentbotv1.GitCredential{credential}), "GIT_SSL_CAINFO="+caPath)
	source := t.TempDir()
	runGit(t, env, source, "init", "-q")
	if err := os.WriteFile(filepath.Join(source, "probe.txt"), []byte("authenticated push\n"), 0600); err != nil {
		t.Fatal(err)
	}
	runGit(t, env, source, "add", "probe.txt")
	runGit(t, env, source, "commit", "-q", "-m", "authenticated push")
	runGit(t, env, source, "remote", "add", "origin", server.URL+"/remote.git")
	runGit(t, env, source, "push", "-q", "origin", "HEAD:refs/heads/main")

	localRevision := strings.TrimSpace(gitOutput(t, env, source, "rev-parse", "HEAD"))
	remoteRevision := strings.TrimSpace(gitOutput(t, os.Environ(), remoteRoot, "--git-dir", bare, "rev-parse", "refs/heads/main"))
	if remoteRevision != localRevision {
		t.Fatalf("bare remote ref=%s want=%s", remoteRevision, localRevision)
	}
	clone := t.TempDir()
	runGit(t, env, clone, "clone", "-q", "--branch", "main", server.URL+"/remote.git", "checkout")
	if fetched := strings.TrimSpace(gitOutput(t, env, filepath.Join(clone, "checkout"), "rev-parse", "HEAD")); fetched != localRevision {
		t.Fatalf("authenticated fetch ref=%s want=%s", fetched, localRevision)
	}
}

func gitRunInput(turn string, credential agentbotv1.GitCredential) agentbotv1.RunRequest {
	return agentbotv1.RunRequest{
		RuntimeGeneration: 7, WorkspaceID: "ws-1", ConversationID: "conv-git", TurnID: turn,
		RuntimeID: "codex", Model: testModel(), Prompt: "inspect", ActionMode: "automatic",
		GitCredentials: []agentbotv1.GitCredential{credential},
	}
}

func assertCompletedRun(t *testing.T, m *Manager, input agentbotv1.RunRequest) {
	t.Helper()
	events := decodeSidecarEvents(t, []byte(serveRunBody(t, m.Handler(), input)))
	if len(events) == 0 || events[len(events)-1].Kind != "completed" {
		t.Fatalf("run events=%+v", events)
	}
}

func liveProcess(t *testing.T, m *Manager) (int, string) {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	runtime := m.live[key("ws-1", "conv-git")]
	if runtime == nil || runtime.command == nil || runtime.command.Process == nil {
		t.Fatal("native process is not live")
	}
	return runtime.command.Process.Pid, runtime.sessionID
}

func newGitTestManager(t *testing.T) *Manager {
	t.Helper()
	m, err := newTestManager(Config{Root: t.TempDir(), OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"true"}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	return m
}

func testModel() agentbotv1.Model {
	return agentbotv1.Model{Protocol: "openai-responses", BaseURL: "https://gateway.example/v1", APIKey: "model-secret", ModelID: "model"}
}

func gitCredentialFill(t *testing.T, env []string, request string) string {
	t.Helper()
	cmd := exec.Command("git", "credential", "fill")
	cmd.Env = env
	cmd.Stdin = strings.NewReader(request)
	output, _ := cmd.Output()
	return string(output)
}

func gitCredentialFillInRepository(t *testing.T, env []string, repo, request string) string {
	t.Helper()
	cmd := exec.Command("git", "-C", repo, "credential", "fill")
	cmd.Env = env
	cmd.Stdin = strings.NewReader(request)
	output, _ := cmd.Output()
	return string(output)
}

func runGit(t *testing.T, env []string, repo string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
	cmd.Env = env
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, output)
	}
}

func gitOutput(t *testing.T, env []string, repo string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
	cmd.Env = env
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, output)
	}
	return string(output)
}

func containsEnvironment(env []string, value string) bool {
	for _, item := range env {
		if item == value {
			return true
		}
	}
	return false
}

func TestNativeProcessEnvironmentLinksGitCLIAndStripsInheritedVars(t *testing.T) {
	t.Setenv("GH_TOKEN", "stale-gh-token")
	t.Setenv("GITHUB_TOKEN", "stale-github-token")
	t.Setenv("GITLAB_TOKEN", "stale-gitlab-token")
	t.Setenv("GLAB_DEBUG_HTTP", "1")

	m := newGitTestManager(t)
	home := t.TempDir()

	// Without credentials, stale gh/glab vars must be stripped.
	stripped := m.nativeProcessEnvironment(home, "codex", testModel(), nil)
	for _, item := range stripped {
		key, _, _ := strings.Cut(item, "=")
		if agentbotv1.IsManagedGitCLIEnvVar(key) {
			t.Fatalf("inherited Git CLI env leaked: %s", item)
		}
	}

	// Self-hosted GHE + GitLab must bind host and token without setting public GH_TOKEN.
	creds := []agentbotv1.GitCredential{
		{ScopeURL: "https://ghe.corp.internal:8443", Username: "x-access-token", Token: "ghe-secret-1", Identity: "ghe-1", Provider: "github"},
		{ScopeURL: "https://git.corp.internal/team", APIBaseURL: "https://api.git.corp.internal/api/v4", Username: "oauth2", Token: "gl-secret-1", Identity: "gl-1", Provider: "gitlab"},
	}
	linked := m.nativeProcessEnvironment(home, "codex", testModel(), creds)
	for _, want := range []string{
		"GH_HOST=ghe.corp.internal:8443",
		"GH_ENTERPRISE_TOKEN=ghe-secret-1",
		"GH_PROMPT_DISABLED=1",
		"GITLAB_HOST=https://git.corp.internal/team",
		"GITLAB_API_HOST=api.git.corp.internal",
		"GITLAB_TOKEN=gl-secret-1",
		"GLAB_CHECK_UPDATE=false",
	} {
		if !containsEnvironment(linked, want) {
			t.Fatalf("missing linked Git CLI env %q", want)
		}
	}
	for _, item := range linked {
		if strings.HasPrefix(item, "GH_TOKEN=") || strings.HasPrefix(item, "GITHUB_TOKEN=") || strings.HasPrefix(item, "GLAB_DEBUG_HTTP=") {
			t.Fatalf("unexpected public or stale Git CLI env: %s", item)
		}
	}
}
