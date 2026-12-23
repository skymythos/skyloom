package sandboxsubscription

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func fakeAGY(t *testing.T, script string) *AGY {
	t.Helper()
	a := NewAGY(filepath.Join(t.TempDir(), "profile"))
	bin := filepath.Join(t.TempDir(), "agy")
	a.binary = bin
	a.statusCmd = func(ctx context.Context) *exec.Cmd {
		return exec.CommandContext(ctx, bin, "auth", "status", "--json")
	}
	a.loginCmd = func(ctx context.Context) *exec.Cmd {
		return exec.CommandContext(ctx, bin, "auth", "login")
	}
	a.logoutCmd = func(ctx context.Context) *exec.Cmd {
		return exec.CommandContext(ctx, bin, "auth", "logout")
	}
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+script), 0o700); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestAGYCommandIsolatesEnvironmentFromAPIKeys(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "leaked-gemini-key")
	t.Setenv("GOOGLE_API_KEY", "leaked-google-key")
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", "/tmp/creds.json")
	t.Setenv("ANTHROPIC_BASE_URL", "https://gateway.invalid")
	a := fakeAGY(t, "exit 0\n")
	spec, err := a.Command()
	if err != nil || !spec.IsolatedEnvironment || spec.Path != a.binary || spec.Dir != "/workspace" || len(spec.Args) != 0 {
		t.Fatalf("unexpected AGY command: %+v, %v", spec, err)
	}
	for _, forbidden := range []string{"GEMINI_API_KEY=", "GOOGLE_API_KEY=", "GOOGLE_APPLICATION_CREDENTIALS=", "ANTHROPIC_BASE_URL="} {
		if slices.ContainsFunc(spec.Env, func(v string) bool { return strings.HasPrefix(v, forbidden) }) {
			t.Fatalf("AGY inherited forbidden env %s", forbidden)
		}
	}
	for _, dir := range []string{a.root, filepath.Join(a.root, "home"), filepath.Join(a.root, "config")} {
		if info, statErr := os.Stat(dir); statErr != nil || info.Mode().Perm() != 0o700 {
			t.Fatalf("unexpected profile permissions on %s: %v", dir, statErr)
		}
	}
}

func TestAGYStatusProjectsOnlyConsumerSubscription(t *testing.T) {
	tests := []struct{ name, body, want string }{
		{"google oauth", `printf '{"loggedIn":true,"authMethod":"google","configDirectory":"%s"}' "$AGY_CONFIG_DIR"`, "connected"},
		{"antigravity oauth", `printf '{"loggedIn":true,"authMethod":"antigravity","configDirectory":"%s"}' "$AGY_CONFIG_DIR"`, "connected"},
		{"signed out", `printf '{"loggedIn":false,"authMethod":"none","configDirectory":"%s"}' "$AGY_CONFIG_DIR"; exit 1`, "signed_out"},
		{"api key treated as signed out", `printf '{"loggedIn":true,"authMethod":"api_key","configDirectory":"%s"}' "$AGY_CONFIG_DIR"`, "signed_out"},
		{"adc treated as signed out", `printf '{"loggedIn":true,"authMethod":"adc","configDirectory":"%s"}' "$AGY_CONFIG_DIR"`, "signed_out"},
		{"missing config dir", `printf '{"loggedIn":false,"authMethod":"none"}'; exit 1`, "unavailable"},
		{"other config dir", `printf '{"loggedIn":true,"authMethod":"google","configDirectory":"/other"}'`, "failed"},
		{"contradictory exit", `printf '{"loggedIn":true,"authMethod":"google","configDirectory":"%s"}' "$AGY_CONFIG_DIR"; exit 1`, "failed"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a := fakeAGY(t, tc.body+"\n")
			status, err := a.Status(t.Context(), "owner-1")
			if err != nil || status.Provider != "agy" || status.State != tc.want {
				t.Fatalf("status=(%+v, %v), want state=%s", status, err, tc.want)
			}
		})
	}
	missing := NewAGY(filepath.Join(t.TempDir(), "profile"))
	missing.binary = filepath.Join(t.TempDir(), "missing-agy")
	status, err := missing.Status(t.Context(), "owner-1")
	if err != nil || status.State != "unavailable" {
		t.Fatalf("missing binary status=(%+v, %v)", status, err)
	}
}

func TestAGYCallbackStateVerificationAndOwnerIsolation(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	port := listener.Addr().(*net.TCPAddr).Port
	doneCh := make(chan struct{})
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth2callback" && r.URL.Query().Get("state") == "good-state" && r.URL.Query().Get("code") == "auth-code" {
			w.WriteHeader(http.StatusOK)
			close(doneCh)
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	})}
	go func() { _ = srv.Serve(listener) }()
	defer func() { _ = srv.Close() }()

	stateFile := filepath.Join(t.TempDir(), "connected")
	authURL := "https://accounts.google.com/o/oauth2/v2/auth?" + url.Values{
		"redirect_uri":   {fmt.Sprintf("http://localhost:%d/oauth2callback", port)},
		"state":          {"good-state"},
		"code_challenge": {"challenge-1"},
	}.Encode()
	script := fmt.Sprintf(`
if [ "$1" = "auth" ] && [ "$2" = "status" ]; then
  if [ -f %q ]; then
    printf '{"loggedIn":true,"authMethod":"google","configDirectory":"%%s"}' "$AGY_CONFIG_DIR"
    exit 0
  fi
  printf '{"loggedIn":false,"authMethod":"none","configDirectory":"%%s"}' "$AGY_CONFIG_DIR"
  exit 1
fi
if [ "$1" = "auth" ] && [ "$2" = "login" ]; then
  umask 077
  printf '%%s' %q > "$FUSION_AGY_AUTH_URL_FILE"
  while [ ! -f %q ]; do sleep 0.05; done
  exit 0
fi
if [ "$1" = "auth" ] && [ "$2" = "logout" ]; then
  rm -f %q
  exit 0
fi
`, stateFile, authURL, stateFile, stateFile)
	a := fakeAGY(t, script)
	defer a.Close(t.Context())

	started, err := a.Start(t.Context(), "owner-1")
	if err != nil || started.State != "pending" {
		t.Fatalf("Start = (%+v, %v)", started, err)
	}
	if _, err = a.Status(t.Context(), "other-user"); err == nil {
		t.Fatal("other user accessed owner AGY profile")
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st, stErr := a.Status(t.Context(), "owner-1")
		if stErr == nil && st.AuthorizationURL == authURL {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	wrongState := fmt.Sprintf("http://localhost:%d/oauth2callback?code=auth-code&state=wrong-state", port)
	if _, err = a.Complete(t.Context(), "owner-1", wrongState); !errors.Is(err, ErrInvalidCallback) {
		t.Fatalf("wrong state callback err = %v, want ErrInvalidCallback", err)
	}
	go func() {
		<-doneCh
		_ = os.WriteFile(stateFile, []byte("ok"), 0o600)
	}()
	goodCB := fmt.Sprintf("http://localhost:%d/oauth2callback?code=auth-code&state=good-state", port)
	connected, err := a.Complete(t.Context(), "owner-1", goodCB)
	if err != nil || connected.State != "connected" {
		t.Fatalf("Complete = (%+v, %v)", connected, err)
	}
	loggedOut, err := a.Logout(t.Context(), "owner-1")
	if err != nil || loggedOut.State != "signed_out" {
		t.Fatalf("Logout = (%+v, %v)", loggedOut, err)
	}
}
