package project

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestPurgeWorkspaceRequiresQuiescenceAndClearsAllGenerations(t *testing.T) {
	host, root := quiescenceHost(t)
	digest := sha256.Sum256([]byte("workspace\x00" + filepath.Clean(root)))
	names := []string{"p-" + hex.EncodeToString(digest[:12]), projectIDEKey(host.generation, "workspace", root), projectIDEKey(99, "workspace", root)}
	for _, name := range append(names, "unrelated") {
		if err := os.MkdirAll(filepath.Join(host.runtimeRoot, name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(host.runtimeRoot, name, "private"), []byte("data"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := host.PurgeWorkspace(t.Context(), "workspace", root); err == nil {
		t.Fatal("unreserved purge accepted")
	}
	release, err := host.QuiesceWorkspace(t.Context(), "workspace", root, true)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err = host.PurgeWorkspace(t.Context(), "workspace", root); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if _, err = os.Stat(filepath.Join(host.runtimeRoot, name)); !os.IsNotExist(err) {
			t.Fatalf("retained %s %v", name, err)
		}
	}
	if _, err = os.Stat(filepath.Join(host.runtimeRoot, "unrelated", "private")); err != nil {
		t.Fatal("unrelated deleted")
	}
}

func TestCanPurgeWorkspaceRejectsActiveAdmissionAndCanceledContext(t *testing.T) {
	host, root := quiescenceHost(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := host.CanPurgeWorkspace(ctx, "workspace", root); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := host.PurgeWorkspace(ctx, "workspace", root); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := host.CanPurgeWorkspace(t.Context(), "workspace", root); err != nil {
		t.Fatal(err)
	}
	release, err := host.QuiesceWorkspace(t.Context(), "workspace", root, true)
	if err != nil {
		t.Fatal(err)
	}
	if err = host.CanPurgeWorkspace(t.Context(), "workspace", root); !errors.Is(err, ErrWorkspaceBusy) {
		t.Fatal(err)
	}
	release()
	key := projectIDEKey(host.generation, "workspace", root)
	host.mu.Lock()
	host.instances[key] = &projectIDEInstance{}
	host.mu.Unlock()
	if err = host.CanPurgeWorkspace(t.Context(), "workspace", root); !errors.Is(err, ErrWorkspaceBusy) {
		t.Fatal(err)
	}
	host.mu.Lock()
	delete(host.instances, key)
	host.mu.Unlock()
}
func TestPurgeWorkspaceRejectsSymlinkedUserStateAndLostStorage(t *testing.T) {
	host, root := quiescenceHost(t)
	digest := sha256.Sum256([]byte("workspace\x00" + filepath.Clean(root)))
	name := "p-" + hex.EncodeToString(digest[:12])
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "keep"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(host.runtimeRoot, name)); err != nil {
		t.Fatal(err)
	}
	release, err := host.QuiesceWorkspace(t.Context(), "workspace", root, true)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err = host.PurgeWorkspace(t.Context(), "workspace", root); err == nil {
		t.Fatal("symlinked state accepted")
	}
	if _, err = os.Stat(filepath.Join(outside, "keep")); err != nil {
		t.Fatal("outside touched")
	}
	if err = os.Remove(filepath.Join(host.runtimeRoot, name)); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(host.runtimeRoot, host.runtimeRoot+"-offline"); err != nil {
		t.Fatal(err)
	}
	if err = host.PurgeWorkspace(t.Context(), "workspace", root); err == nil {
		t.Fatal("offline cache accepted")
	}
	if err = os.Rename(host.runtimeRoot+"-offline", host.runtimeRoot); err != nil {
		t.Fatal(err)
	}
	closed, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = closed.Close(); err != nil {
		t.Fatal(err)
	}
	if err = syncIDEPurgeDirectory(closed); err == nil {
		t.Fatal("closed cache synced")
	}
	if err = removeIDEState(closed, name); err == nil {
		t.Fatal("closed cache removed")
	}
}
