package lifecycle

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestValidateCredentialKey(t *testing.T) {
	t.Parallel()
	valid := []string{"A", "_", "OPENAI_API_KEY", "FUSION_TOKEN_2", "_PRIVATE_1"}
	for _, key := range valid {
		if err := ValidateCredentialKey(key); err != nil {
			t.Fatalf("expected valid key %q, got %v", key, err)
		}
	}
	invalid := []string{"", "../SECRET", "a", "foo_bar", "1ABC", "FOO-BAR", "FOO/BAR", "FOO.BAR", "FOO BAR"}
	for _, key := range invalid {
		if err := ValidateCredentialKey(key); err == nil {
			t.Fatalf("expected invalid key %q to fail", key)
		}
	}
}

func TestWriteCredentialsAtomicAndPermissions(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "creds")
	input := map[string]string{
		"OPENAI_API_KEY":    "sk-first",
		"ANTHROPIC_API_KEY": "ant-first",
		"EMPTY_IGNORED":     "",
	}
	if err := WriteCredentials(dir, input); err != nil {
		t.Fatalf("WriteCredentials: %v", err)
	}
	if runtime.GOOS != "windows" {
		dirInfo, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if dirInfo.Mode().Perm() != 0o700 {
			t.Fatalf("dir perm = %o, want 0700", dirInfo.Mode().Perm())
		}
	}
	for key, want := range map[string]string{"OPENAI_API_KEY": "sk-first", "ANTHROPIC_API_KEY": "ant-first"} {
		path := filepath.Join(dir, key)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", key, err)
		}
		if string(data) != want {
			t.Fatalf("%s = %q, want %q", key, string(data), want)
		}
		if runtime.GOOS == "windows" {
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("%s perm = %o, want 0600", key, info.Mode().Perm())
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "EMPTY_IGNORED")); !os.IsNotExist(err) {
		t.Fatalf("empty credential should not be written, got err=%v", err)
	}
	// Overwrite atomically.
	if err := WriteCredentials(dir, map[string]string{"OPENAI_API_KEY": "sk-rotated"}); err != nil {
		t.Fatalf("overwrite WriteCredentials: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "OPENAI_API_KEY"))
	if err != nil || string(data) != "sk-rotated" {
		t.Fatalf("overwritten value = %q, %v", string(data), err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != "OPENAI_API_KEY" && entry.Name() != "ANTHROPIC_API_KEY" {
			t.Fatalf("unexpected leftover file %q", entry.Name())
		}
	}
}

func TestWriteCredentialsRejectsInvalidKeyBeforeWriting(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "creds")
	err := WriteCredentials(dir, map[string]string{
		"VALID_KEY": "secret",
		"../escape": "evil",
	})
	if err == nil {
		t.Fatal("expected invalid key error")
	}
	if _, statErr := os.Stat(dir); !os.IsNotExist(statErr) {
		t.Fatalf("expected dir not to be created on validation failure, err=%v", statErr)
	}
}

func TestWriteCredentialsRejectsSymlinkDir(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	realDir := filepath.Join(base, "real")
	if err := os.MkdirAll(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(base, "link")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if err := WriteCredentials(linkDir, map[string]string{"FOO": "bar"}); err == nil {
		t.Fatal("expected symlink dir to be rejected")
	}
}
