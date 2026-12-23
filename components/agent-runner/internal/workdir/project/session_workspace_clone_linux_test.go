//go:build linux

package project

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigureCloneDirectoryExecutesInsideHeldDirectoryOnLinux(t *testing.T) {
	t.Parallel()
	targetPath := t.TempDir()
	target, err := os.Open(targetPath)
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	command := exec.Command("/bin/pwd")
	configureCloneDirectory(command, target, "/unsafe/path", "linux")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("execute through held directory fd: %v: %s", err, output)
	}
	actual, err := filepath.EvalSymlinks(strings.TrimSpace(string(output)))
	if err != nil {
		t.Fatal(err)
	}
	expected, err := filepath.EvalSymlinks(targetPath)
	if err != nil {
		t.Fatal(err)
	}
	if actual != expected {
		t.Fatalf("working directory = %q, want %q", actual, expected)
	}
}
