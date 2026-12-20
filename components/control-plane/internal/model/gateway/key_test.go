package llmgateway

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadEncryptionKeyRequiresDeploymentManagedPrivateKey(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "encryption.key")
	want := bytes.Repeat([]byte{0x42}, 32)
	if err := os.WriteFile(path, want, 0o400); err != nil {
		t.Fatal(err)
	}
	got, err := LoadEncryptionKey(path)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("LoadEncryptionKey() = %x, %v", got, err)
	}
	if _, err := LoadEncryptionKey(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("missing deployment-managed key was accepted")
	}
	if err := os.Chmod(path, 0o622); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadEncryptionKey(path); err == nil {
		t.Fatal("writable key material was accepted")
	}
}
