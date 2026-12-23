package sandboxsubscription

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func fakeClaude(t *testing.T, script string) *Claude {
	t.Helper()
	c := NewClaude(filepath.Join(t.TempDir(), "profile"))
	setClaudeTestCommands(c, filepath.Join(t.TempDir(), "claude-code"))
	if err := os.WriteFile(c.binary, []byte("#!/bin/sh\n"+script), 0700); err != nil {
		t.Fatal(err)
	}
	return c
}

func setClaudeTestCommands(c *Claude, binary string) {
	c.binary = binary
	c.statusCmd = func(ctx context.Context) *exec.Cmd {
		return exec.CommandContext(ctx, binary, "auth", "status", "--json")
	}
	c.loginCmd = func(ctx context.Context) *exec.Cmd {
		return exec.CommandContext(ctx, binary, "auth", "login", "--claudeai")
	}
	c.logoutCmd = func(ctx context.Context) *exec.Cmd {
		return exec.CommandContext(ctx, binary, "auth", "logout")
	}
}

func TestClaudeCommandUsesUnmodifiedInteractiveClient(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "unrelated-test-key")
	t.Setenv("ANTHROPIC_BASE_URL", "https://example.invalid")
	c := fakeClaude(t, "exit 0\n")
	spec, err := c.Command()
	if err != nil || !spec.IsolatedEnvironment || spec.Path != c.binary || spec.Dir != "/workspace" || len(spec.Args) != 0 {
		t.Fatalf("unexpected terminal command: %v", err)
	}
	for _, key := range []string{"ANTHROPIC_API_KEY=", "ANTHROPIC_BASE_URL=", "CLAUDE_CODE_OAUTH_TOKEN="} {
		if slices.ContainsFunc(spec.Env, func(v string) bool { return strings.HasPrefix(v, key) }) {
			t.Fatalf("inherited %s", key)
		}
	}
	for _, dir := range []string{c.root, filepath.Join(c.root, "home"), filepath.Join(c.root, "config")} {
		if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0700 {
			t.Fatalf("profile directory permissions: %v", err)
		}
	}
}

func TestClaudeStatusProjectsOnlyOwnerSubscription(t *testing.T) {
	tests := []struct{ name, body, state string }{
		{"vendor account", `printf '{"loggedIn":true,"authMethod":"claude.ai","configDirectory":"%s","email":"private@example.invalid"}' "$CLAUDE_CONFIG_DIR"`, "connected"},
		{"signed out", `printf '{"loggedIn":false,"authMethod":"none","configDirectory":"%s"}' "$CLAUDE_CONFIG_DIR"; exit 1`, "signed_out"},
		{"personal API key", `printf '{"loggedIn":true,"authMethod":"api_key","configDirectory":"%s"}' "$CLAUDE_CONFIG_DIR"`, "signed_out"},
		{"older native CLI", `printf '{"loggedIn":false,"authMethod":"none"}'; exit 1`, "unavailable"},
		{"other profile", `printf '{"loggedIn":true,"authMethod":"claude.ai","configDirectory":"/other"}'`, "failed"},
		{"missing identity status", `printf '{"configDirectory":"%s"}' "$CLAUDE_CONFIG_DIR"`, "failed"},
		{"contradictory exit", `printf '{"loggedIn":true,"authMethod":"claude.ai","configDirectory":"%s"}' "$CLAUDE_CONFIG_DIR"; exit 1`, "failed"},
		{"oversize", `printf '{"loggedIn":true,"authMethod":"claude.ai","configDirectory":"%s"}' "$CLAUDE_CONFIG_DIR"; head -c 20000 /dev/zero | tr '\000' ' '`, "failed"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := fakeClaude(t, `[ "$#" -eq 3 ] && [ "$1" = auth ] && [ "$2" = status ] && [ "$3" = --json ] && [ "$PWD" -ef "$HOME" ] || exit 22
`+tc.body)
			s, err := c.Status(t.Context(), "owner")
			if err != nil || s.Provider != "claude" || s.State != tc.state || len(s.Models) != 0 || s.Revision != "" || s.AuthorizationURL != "" || s.UserCode != "" {
				t.Fatalf("state=%s, err=%v", s.State, err)
			}
		})
	}
}

func TestClaudeProfileAndAvailability(t *testing.T) {
	c := fakeClaude(t, "exit 0\n")
	if err := os.Symlink(t.TempDir(), c.root); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Command(); err == nil {
		t.Fatal("followed symlink profile")
	}
	c = NewClaude(t.TempDir())
	c.binary = filepath.Join(t.TempDir(), "missing")
	if s, e := c.Status(t.Context(), "u"); e != nil || s.State != "unavailable" {
		t.Fatalf("missing binary: %#v %v", s, e)
	}
	c = fakeClaude(t, "exec sleep 5")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.Status(ctx, "u"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
}

func TestClaudeOfficialSignedOut(t *testing.T) {
	path := os.Getenv("FUSION_TEST_CLAUDE_SUBSCRIPTION_CLI")
	if path == "" {
		t.Skip("requires the pinned native Claude Code binary")
	}
	c := NewClaude(filepath.Join(t.TempDir(), "profile"))
	setClaudeTestCommands(c, path)
	s, err := c.Status(t.Context(), "fixture")
	if err != nil || s.State != "signed_out" {
		t.Fatalf("fresh official profile: state=%s err=%v", s.State, err)
	}
}
