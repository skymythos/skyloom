package development

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrepareDevelopmentShellCreatesZshrcOnce(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	if err := prepareDevelopmentShell(home); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(home, ".zshrc"))
	if err != nil || !strings.HasPrefix(string(content), "#") {
		t.Fatalf(".zshrc = %q, %v", content, err)
	}
	if err := os.WriteFile(filepath.Join(home, ".zshrc"), []byte("alias ll='ls -l'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := prepareDevelopmentShell(home); err != nil {
		t.Fatal(err)
	}
	if content, _ := os.ReadFile(filepath.Join(home, ".zshrc")); string(content) != "alias ll='ls -l'\n" {
		t.Fatalf("user .zshrc overwritten: %q", content)
	}
}

func TestPrepareDevelopmentShellKeepsOtherStartupFiles(t *testing.T) {
	t.Parallel()
	for _, name := range []string{".zshenv", ".zprofile", ".zlogin"} {
		home := t.TempDir()
		if err := os.WriteFile(filepath.Join(home, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := prepareDevelopmentShell(home); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(home, ".zshrc")); !os.IsNotExist(err) {
			t.Fatalf("%s present but .zshrc created: %v", name, err)
		}
	}
}

func TestPrepareDevelopmentShellReportsUnreadableHome(t *testing.T) {
	t.Parallel()
	if err := prepareDevelopmentShell(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("missing home accepted")
	}
}

func TestPrepareDevelopmentShellEnvironmentPreparesRustupGoAndZsh(t *testing.T) {
	t.Parallel()
	home, seed := t.TempDir(), rustupSeed(t)
	environment := map[string]string{"GOTOOLCHAIN": "local"}
	lookup := func(name string) (string, bool) { value, ok := environment[name]; return value, ok }
	setenv := func(name, value string) error { environment[name] = value; return nil }
	if err := prepareDevelopmentShellEnvironment(home, seed, lookup, setenv); err != nil {
		t.Fatal(err)
	}
	if environment["RUSTUP_HOME"] != filepath.Join(home, ".rustup") || environment["GOTOOLCHAIN"] != "auto" {
		t.Fatalf("environment = %v", environment)
	}
	if _, err := os.Stat(filepath.Join(home, ".zshrc")); err != nil {
		t.Fatal(err)
	}
}

func TestPrepareDevelopmentShellEnvironmentReportsEachStep(t *testing.T) {
	t.Parallel()
	lookup := func(string) (string, bool) { return "", false }
	failing := func(string, string) error { return errors.New("setenv failed") }
	if err := prepareDevelopmentShellEnvironment(t.TempDir(), filepath.Join(t.TempDir(), "missing-seed"), lookup, failing); err == nil {
		t.Fatal("missing Rustup seed accepted")
	}
	lookupCustom := func(name string) (string, bool) {
		if name == "RUSTUP_HOME" {
			return "/custom/rustup", true
		}
		return "", false
	}
	if err := prepareDevelopmentShellEnvironment(t.TempDir(), "", lookupCustom, failing); err == nil || err.Error() != "setenv failed" {
		t.Fatalf("GOTOOLCHAIN error = %v", err)
	}
	ok := func(string, string) error { return nil }
	if err := prepareDevelopmentShellEnvironment(filepath.Join(t.TempDir(), "missing-home"), "", lookupCustom, ok); err == nil || !strings.Contains(err.Error(), "prepare development shell") {
		t.Fatalf("shell error = %v", err)
	}
}
