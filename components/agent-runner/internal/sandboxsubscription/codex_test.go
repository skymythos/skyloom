package sandboxsubscription

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestCodexCommandUsesOnlyOfficialInteractiveSettings(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	t.Setenv("OPENAI_BASE_URL", "https://example.invalid")
	t.Setenv("CODEX_ACCESS_TOKEN", "test-token")
	t.Setenv("FUSION_RUNTIME_TOKEN", "test-platform-token")
	t.Setenv("CODEX_HOME", t.TempDir())
	profile := filepath.Join(t.TempDir(), "codex")
	binary := fakeCodexBinary(t, 0700)

	command, err := codexTerminalCommand(binary, profile)
	if err != nil {
		t.Fatal(err)
	}
	if command.Path != binary || command.Dir != "/workspace" || !command.IsolatedEnvironment {
		t.Fatalf("unexpected command: %#v", command)
	}
	wantArgs := []string{
		"-c", `forced_login_method="chatgpt"`,
		"-c", `cli_auth_credentials_store="ephemeral"`,
		"-c", `model_provider="openai"`,
		"-c", `chatgpt_base_url="https://chatgpt.com/backend-api/"`,
		"-c", `openai_base_url="https://chatgpt.com/backend-api/codex"`,
	}
	if !slices.Equal(command.Args, wantArgs) {
		t.Fatalf("unexpected CLI arguments: %v", command.Args)
	}
	wantEnv := []string{"HOME=" + filepath.Join(profile, "home"), "CODEX_HOME=" + filepath.Join(profile, "config"), nativeTerminalPath, "LANG=C.UTF-8"}
	if !slices.Equal(command.Env, wantEnv) {
		t.Fatal("terminal environment must contain only the native CLI allowlist")
	}
	for _, dir := range []string{profile, filepath.Join(profile, "home"), filepath.Join(profile, "config")} {
		info, err := os.Stat(dir)
		if err != nil || info.Mode().Perm() != 0700 {
			t.Fatalf("private directory %s: %v", dir, err)
		}
	}
}

func TestCodexCommandRejectsUnsafeProfileOrUnavailableBinary(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "codex")
	binary := fakeCodexBinary(t, 0700)
	if err := os.Symlink(t.TempDir(), profile); err != nil {
		t.Fatal(err)
	}
	if _, err := codexTerminalCommand(binary, profile); !errors.Is(err, errCodexProfile) {
		t.Fatalf("symlink profile: %v", err)
	}
	if _, err := codexTerminalCommand(fakeCodexBinary(t, 0600), t.TempDir()); !errors.Is(err, errCodexProfile) {
		t.Fatalf("non-executable binary: %v", err)
	}
	if _, err := codexTerminalCommand(filepath.Join(t.TempDir(), "missing"), t.TempDir()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing binary: %v", err)
	}
	publicProfile := filepath.Join(t.TempDir(), "codex")
	if err := os.Mkdir(publicProfile, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := codexTerminalCommand(binary, publicProfile); !errors.Is(err, errCodexProfile) {
		t.Fatalf("public profile: %v", err)
	}
}

func fakeCodexBinary(t *testing.T, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), mode); err != nil {
		t.Fatal(err)
	}
	return path
}
