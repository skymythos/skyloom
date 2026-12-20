package agentsession

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestNativeAgentInheritsPersonalToolsWithIsolatedHome(t *testing.T) {
	personalHome, sessionHome := t.TempDir(), t.TempDir()
	bin := filepath.Join(personalHome, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "user-tool"), []byte("#!/bin/sh\nprintf '%s\\n' \"$HOME|$PYTHONUSERBASE|$PNPM_HOME\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", os.Getenv("PATH")+string(os.PathListSeparator)+bin)
	t.Setenv("PYTHONUSERBASE", personalHome+"/.local")
	t.Setenv("PNPM_HOME", personalHome+"/.local/share/pnpm")
	t.Setenv("NPM_CONFIG_USERCONFIG", personalHome+"/.npmrc")
	t.Setenv("GOTOOLCHAIN", "auto")
	manager := &Manager{native: newTestNative(t)}
	command := exec.Command("sh", "-c", "user-tool")
	command.Env = manager.nativeProcessEnvironment(sessionHome, "codex", testModel(), nil)
	output, err := command.CombinedOutput()
	want := sessionHome + "|" + personalHome + "/.local|" + personalHome + "/.local/share/pnpm\n"
	if err != nil || string(output) != want {
		t.Fatalf("Agent could not run shared tool with isolated HOME: %q, %v", output, err)
	}
	for _, value := range []string{"NPM_CONFIG_USERCONFIG=" + personalHome + "/.npmrc", "GOTOOLCHAIN=auto"} {
		if !containsEnvironment(command.Env, value) {
			t.Fatalf("Agent lost %s", value)
		}
	}
}
