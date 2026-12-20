package sandboxidentity

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestLoadOrCreateAuthorityPersistsSinglePrivateFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "internal-ca.json")
	now := time.Now().UTC().Truncate(time.Second)
	authority, err := LoadOrCreateAuthority(path, now, 365*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	cert, key := authority.PEM()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("CA private file has permissions %o", info.Mode().Perm())
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatalf("CA storage left extra files: %v, %v", entries, err)
	}
	loaded, err := LoadOrCreateAuthority(path, now.Add(time.Hour), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	loadedCert, loadedKey := loaded.PEM()
	if !bytes.Equal(cert, loadedCert) || !bytes.Equal(key, loadedKey) {
		t.Fatal("restart regenerated CA identity")
	}
	csr, _, err := NewCSR()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := loaded.IssueCSR(csr, Identity{Kind: "control-plane", ID: "cp", Generation: 1}, nil, time.Hour, now); err != nil {
		t.Fatalf("persisted CA cannot sign: %v", err)
	}
}

func TestLoadOrCreateAuthorityConcurrentStartKeepsStableRoot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ca.json")
	now := time.Now()
	type result struct {
		authority *Authority
		err       error
	}
	results := make(chan result, 24)
	start := make(chan struct{})
	var workers sync.WaitGroup
	for range cap(results) {
		workers.Go(func() {
			<-start
			authority, err := LoadOrCreateAuthority(path, now, 365*24*time.Hour)
			results <- result{authority: authority, err: err}
		})
	}
	close(start)
	workers.Wait()
	close(results)
	var certificate, privateKey []byte
	for result := range results {
		if result.err != nil {
			t.Fatal(result.err)
		}
		cert, key := result.authority.PEM()
		if certificate == nil {
			certificate, privateKey = cert, key
		}
		if !bytes.Equal(cert, certificate) || !bytes.Equal(key, privateKey) {
			t.Fatal("concurrent startup returned different authority roots")
		}
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatalf("concurrent publication left temporary files: %v, %v", entries, err)
	}
}

func TestLoadOrCreateAuthorityRejectsExistingUnsafeOrCorruptFiles(t *testing.T) {
	for _, tc := range []struct {
		name, content string
		mode          os.FileMode
	}{
		{"corrupt JSON", "{", 0o600},
		{"missing key", `{"certificatePEM":"invalid"}`, 0o600},
		{"public permissions", "{}", 0o644},
		{"oversized file", strings.Repeat("x", maxAuthorityFileBytes+1), 0o600},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "ca.json")
			if err := os.WriteFile(path, []byte(tc.content), tc.mode); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadOrCreateAuthority(path, time.Now(), time.Hour); err == nil {
				t.Fatal("accepted invalid CA file")
			}
			data, err := os.ReadFile(path)
			if err != nil || string(data) != tc.content {
				t.Fatalf("invalid CA file was overwritten: %v", err)
			}
		})
	}
}

func TestLoadOrCreateAuthorityRejectsSymlinksAndInvalidTargets(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "ca.json")
	target := filepath.Join(directory, "target")
	if err := os.WriteFile(target, []byte("preserved"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	for _, candidate := range []string{"", path, directory, filepath.Join(target, "ca.json")} {
		if _, err := LoadOrCreateAuthority(candidate, time.Now(), time.Hour); err == nil {
			t.Errorf("accepted invalid authority target %q", candidate)
		}
	}
	missing := filepath.Join(directory, "missing.json")
	if _, err := LoadOrCreateAuthority(missing, time.Now(), 0); err == nil {
		t.Fatal("created CA with invalid lifetime")
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("failed CA creation published a file: %v", err)
	}
}
