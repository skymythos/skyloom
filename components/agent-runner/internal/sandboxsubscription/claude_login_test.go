package sandboxsubscription

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

const claudeTestAuthorizationURL = "https://claude.com/cai/oauth/authorize?state=fixture&code_challenge=fixture&redirect_uri=http%3A%2F%2Flocalhost%3A45781%2Fcallback"

func claudeLoginFixture(t *testing.T, callBrowser string) *Claude {
	t.Helper()
	c := fakeClaude(t, `
[ "$1" = auth ] && [ "$PWD" -ef "$HOME" ] && [ -d "$CLAUDE_CONFIG_DIR" ] || exit 11
[ -z "${ANTHROPIC_API_KEY:-}" ] && [ -z "${CLAUDE_CODE_OAUTH_TOKEN:-}" ] || exit 12
case "$2" in
  status)
    [ "$3" = --json ] || exit 13
    if [ -f "${CLAUDE_CONFIG_DIR}/session" ]; then
      printf '{"loggedIn":true,"authMethod":"claude.ai","configDirectory":"%s"}' "$CLAUDE_CONFIG_DIR"
    else
      printf '{"loggedIn":false,"authMethod":"none","configDirectory":"%s"}' "$CLAUDE_CONFIG_DIR"
      exit 1
    fi
    ;;
  login)
    [ "$3" = --claudeai ] && [ -x "$BROWSER" ] || exit 14
    printf 'Open this manual fallback instead: https://claude.com/wrong'
    printf 'ignored native command stderr' >&2
    printf 'start\n' >> "${HOME}/launches"
    `+callBrowser+`
    while [ ! -f "${HOME}/finish" ]; do sleep 0.01; done
    touch "${CLAUDE_CONFIG_DIR}/session"
    ;;
  logout)
    [ "$#" -eq 2 ] || exit 15
    rm "${CLAUDE_CONFIG_DIR}/session"
    touch "${HOME}/logged-out-by-cli"
    ;;
  *) exit 16 ;;
esac
`)
	helper, err := filepath.Abs("../../../../deploy/images/browser/claude-auth-capture.sh")
	if err != nil {
		t.Fatal(err)
	}
	c.browser = helper
	t.Cleanup(func() { c.Close(t.Context()) })
	return c
}

func TestClaudeNativeLoginAndLogout(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "other-purpose-key")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "other-purpose-token")
	c := claudeLoginFixture(t, `"$BROWSER" '`+claudeTestAuthorizationURL+`' || exit 17`)
	request, cancel := context.WithCancel(t.Context())
	initial, err := c.Start(request, "owner")
	cancel()
	if err != nil || initial.State != "pending" || initial.AuthorizationURL != "" {
		t.Fatalf("initial state=%s err=%v", initial.State, err)
	}
	waitClaudeState(t, c, "pending", claudeTestAuthorizationURL)
	attempt, err := c.ownerAttempt("owner")
	if err != nil || attempt == nil {
		t.Fatal("missing owner attempt")
	}
	for _, path := range []string{attempt.dir, attempt.urlPath()} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm()&0077 != 0 {
			t.Fatalf("browser exchange is not private: %v", err)
		}
	}

	retry, err := c.Start(t.Context(), "owner")
	if err != nil || retry.State != "pending" || retry.AuthorizationURL != claudeTestAuthorizationURL {
		t.Fatalf("retry state=%s err=%v", retry.State, err)
	}
	launches, err := os.ReadFile(filepath.Join(c.root, "home", "launches"))
	if err != nil || string(launches) != "start\n" {
		t.Fatalf("repeated launch: %q %v", launches, err)
	}
	if _, err = c.Status(t.Context(), "other-owner"); !errors.Is(err, errClaudeProfile) {
		t.Fatalf("second owner read: %v", err)
	}
	if _, err = c.Logout(t.Context(), "other-owner"); !errors.Is(err, errClaudeProfile) {
		t.Fatalf("second owner logout: %v", err)
	}
	if err := os.WriteFile(filepath.Join(c.root, "home", "finish"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	waitClaudeState(t, c, "connected", "")
	if _, err := os.Stat(attempt.dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temporary files still present: %v", err)
	}

	status, err := c.Logout(t.Context(), "owner")
	if err != nil || status.State != "signed_out" {
		t.Fatalf("logout state=%s err=%v", status.State, err)
	}
	if _, err := os.Stat(filepath.Join(c.root, "home", "logged-out-by-cli")); err != nil {
		t.Fatal("native logout was not invoked")
	}
}

func TestClaudeConcurrentStartAdmitsOneOwner(t *testing.T) {
	c := claudeLoginFixture(t, `"$BROWSER" '`+claudeTestAuthorizationURL+`' || exit 17`)
	type result struct {
		owner string
		state string
		err   error
	}
	var calls sync.WaitGroup
	begin := make(chan struct{})
	results := make(chan result, 3)
	for _, owner := range []string{"one", "one", "two"} {
		calls.Go(func() {
			<-begin
			status, err := c.Start(t.Context(), owner)
			results <- result{owner, status.State, err}
		})
	}
	close(begin)
	calls.Wait()
	close(results)

	for entry := range results {
		if entry.owner == c.owner {
			if entry.err != nil || entry.state != "pending" {
				t.Fatalf("selected owner state=%s err=%v", entry.state, entry.err)
			}
		} else if !errors.Is(entry.err, errClaudeProfile) {
			t.Fatalf("other owner was admitted: %v", entry.err)
		}
	}
	status, err := c.Cancel(t.Context(), c.owner)
	if err != nil || status.State != "signed_out" {
		t.Fatalf("cancel state=%s err=%v", status.State, err)
	}
}

func TestClaudeCancelLeavesCompletedNativeLoginConnected(t *testing.T) {
	c := claudeLoginFixture(t, `"$BROWSER" '`+claudeTestAuthorizationURL+`' || exit 17`)
	startClaudeFixture(t, c)
	waitClaudeState(t, c, "pending", claudeTestAuthorizationURL)
	// The official client may have already stored credentials as the tab closes.
	if err := os.WriteFile(filepath.Join(c.root, "config", "session"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	status, err := c.Cancel(t.Context(), "owner")
	if err != nil || status.State != "connected" {
		t.Fatalf("cancel state=%s err=%v", status.State, err)
	}
}

func TestClaudeIgnoresManualFallbackAndRejectsWrongBrowserURL(t *testing.T) {
	c := claudeLoginFixture(t, `"$BROWSER" 'https://claude.com/cai/oauth/authorize?state=fixture&code_challenge=fixture&redirect_uri=http%3A%2F%2Fexample.invalid%3A45781%2Fcallback' || exit 17`)
	startClaudeFixture(t, c)
	waitClaudeState(t, c, "failed", "")
	attempt, err := c.ownerAttempt("owner")
	if err != nil {
		t.Fatal(err)
	}
	waitClaudeLoginCleanup(t, attempt)
}

func TestClaudeLogoutCancelsPendingAndAllowsRetry(t *testing.T) {
	c := claudeLoginFixture(t, `"$BROWSER" '`+claudeTestAuthorizationURL+`' || exit 17`)
	startClaudeFixture(t, c)
	waitClaudeState(t, c, "pending", claudeTestAuthorizationURL)
	attempt, err := c.ownerAttempt("owner")
	if err != nil {
		t.Fatal(err)
	}
	status, err := c.Logout(t.Context(), "owner")
	if err != nil || status.State != "signed_out" || status.AuthorizationURL != "" {
		t.Fatalf("cancel state=%s err=%v", status.State, err)
	}
	waitClaudeLoginCleanup(t, attempt)
	startClaudeFixture(t, c)
	waitClaudeState(t, c, "pending", claudeTestAuthorizationURL)
	attempt, err = c.ownerAttempt("owner")
	if err != nil {
		t.Fatal(err)
	}
	c.Close(t.Context())
	waitClaudeLoginCleanup(t, attempt)
	if _, err := c.Start(t.Context(), "owner"); !errors.Is(err, errClaudeProfile) {
		t.Fatalf("start after Close: %v", err)
	}
}

func TestClaudeCompleteDeliversValidatedLoopbackCallback(t *testing.T) {
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	port := listener.Addr().(*net.TCPAddr).Port
	authURL := fmt.Sprintf("https://claude.com/cai/oauth/authorize?state=expected-state&code_challenge=fixture&redirect_uri=http%%3A%%2F%%2Flocalhost%%3A%d%%2Fcallback", port)
	c := claudeLoginFixture(t, fmt.Sprintf(`"$BROWSER" '%s' || exit 17`, authURL))

	received := make(chan string, 1)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received <- r.URL.RawQuery
		_ = os.WriteFile(filepath.Join(c.root, "home", "finish"), nil, 0600)
		w.WriteHeader(http.StatusOK)
	})}
	go func() { _ = srv.Serve(listener) }()
	defer func() { _ = srv.Close() }()

	startClaudeFixture(t, c)
	waitClaudeState(t, c, "pending", authURL)

	for _, bad := range []string{
		fmt.Sprintf("http://localhost:%d/callback?code=c1&state=wrong", port),
		fmt.Sprintf("http://localhost:%d/callback?code=c1&state=expected-state", port+1),
		"https://evil.example/callback?code=c1&state=expected-state",
	} {
		status, err := c.Complete(t.Context(), "owner", bad)
		if !errors.Is(err, ErrInvalidCallback) || status.State != "pending" {
			t.Fatalf("bad callback %q -> state=%s err=%v", bad, status.State, err)
		}
	}

	status, err := c.Complete(t.Context(), "owner", fmt.Sprintf("http://localhost:%d/callback?code=auth-code&state=expected-state", port))
	if err != nil || status.State != "connected" {
		t.Fatalf("complete state=%s err=%v", status.State, err)
	}
	if query := <-received; query != "code=auth-code&state=expected-state" {
		t.Fatalf("unexpected loopback query: %q", query)
	}
}

func startClaudeFixture(t *testing.T, c *Claude) {
	t.Helper()
	if status, err := c.Start(t.Context(), "owner"); err != nil || status.State != "pending" {
		t.Fatalf("start state=%s err=%v", status.State, err)
	}
}

func waitClaudeState(t *testing.T, c *Claude, expectedState, expectedURL string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	retry := time.NewTicker(10 * time.Millisecond)
	defer retry.Stop()
	for {
		status, err := c.Status(ctx, "owner")
		if err != nil {
			t.Fatal(err)
		}
		if status.State == expectedState && status.AuthorizationURL == expectedURL {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("state=%s, expected %s (URL present: %t)", status.State, expectedState, status.AuthorizationURL != "")
		case <-retry.C:
		}
	}
}

func waitClaudeLoginCleanup(t *testing.T, attempt *claudeLogin) {
	t.Helper()
	if attempt == nil {
		t.Fatal("missing owner attempt")
	}
	select {
	case <-attempt.done:
	case <-time.After(4 * time.Second):
		t.Fatal("process not reaped")
	}
	if _, err := os.Stat(attempt.dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temporary files still present: %v", err)
	}
}
