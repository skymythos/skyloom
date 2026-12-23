package sandboxsubscription

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestPrepareNativeProfileRestoresMountedDirectoryPermissions(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "skybot-subscriptions")
	root := filepath.Join(parent, "codex")
	home, config := filepath.Join(root, "home"), filepath.Join(root, "config")
	directories := []string{root, home, config}
	mountedDirectories := append([]string{parent}, directories...)
	for _, dir := range mountedDirectories {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	credential := filepath.Join(config, "saved.json")
	if err := os.WriteFile(credential, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, dir := range mountedDirectories {
		if err := os.Chmod(dir, os.ModeSetgid|0770); err != nil {
			t.Fatal(err)
		}
	}

	gotHome, gotConfig, err := prepareNativeProfile(root)
	if err != nil || gotHome != home || gotConfig != config {
		t.Fatalf("native profile: home %q, config %q, error %v", gotHome, gotConfig, err)
	}
	for _, dir := range directories {
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if mode := info.Mode() & (os.ModePerm | os.ModeSetgid); mode != 0700 {
			t.Errorf("%s mode = %v, want 0700", dir, mode)
		}
	}
	data, err := os.ReadFile(credential)
	if err != nil || string(data) != "fixture" {
		t.Fatalf("existing credential fixture: %q, %v", data, err)
	}
}

func TestPrepareNativeProfileRejectsUnexpectedGroupPermissions(t *testing.T) {
	root := filepath.Join(t.TempDir(), "claude-code")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0770); err != nil {
		t.Fatal(err)
	}
	if _, _, err := prepareNativeProfile(root); !errors.Is(err, errNativeProfile) {
		t.Fatalf("arbitrarily shared profile: %v", err)
	}
	info, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0770 {
		t.Fatalf("unexpected mode rewritten: %o", mode)
	}
}
