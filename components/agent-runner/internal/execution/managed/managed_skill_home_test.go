package managed

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

func TestManagedSkillAllNativeHomesReadOneCompleteFrozenPackage(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	sentinel := filepath.Join(t.TempDir(), "script-executed")
	files := []skillbundle.File{
		{Path: "SKILL.md", Mode: 0o644, Content: []byte("---\nname: complete\ndescription: Complete package\nversion: 1.0.0\n---\nRead references and scripts.\n")},
		{Path: "references/contract.md", Mode: 0o644, Content: []byte("frozen contract\n")},
		{Path: "scripts/check.sh", Mode: 0o755, Content: []byte(fmt.Sprintf("#!/bin/sh\ntouch %q\n", sentinel))},
		{Path: "assets/data.bin", Mode: 0o644, Content: []byte{0xff, 0x00}},
	}
	compiler, _ := skillbundle.New(skillbundle.DefaultLimits)
	bundle, err := compiler.Compile(files)
	if err != nil {
		t.Fatal(err)
	}
	server := skillArchiveServer(t, bundle.Archive)
	engine := NewSupervisorManagedEngine("owner", t.TempDir(), nil)
	request := ownerSkillRequest("complete", bundle.SHA256, server.URL)
	for range 2 {
		if err = engine.materializeMemberSkills(t.Context(), root, home, request); err != nil {
			t.Fatal(err)
		}
	}
	for _, directory := range []string{".codex", ".claude", filepath.Join(".pi", "agent")} {
		for _, file := range files {
			path := filepath.Join(home, directory, "skills", "complete", file.Path)
			content, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(content, file.Content) {
				t.Fatalf("native home %s lost %s: %v", directory, file.Path, err)
			}
			info, err := os.Stat(path)
			if err != nil || (info.Mode().Perm()&0o111 != 0) != (file.Mode.Perm()&0o111 != 0) {
				t.Fatalf("native home %s lost executable mode: %v", directory, err)
			}
		}
	}
	if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
		t.Fatalf("materialization executed a script: %v", err)
	}
}

func TestManagedSkillHomeRejectsSymlinkedDirectories(t *testing.T) {
	for _, directory := range []string{".codex", ".claude", ".pi"} {
		t.Run(directory, func(t *testing.T) {
			home, outside := t.TempDir(), t.TempDir()
			if err := os.Symlink(outside, filepath.Join(home, directory)); err != nil {
				t.Fatal(err)
			}
			if err := linkManagedSkillHomes(home, "skill", "skill", t.TempDir()); err == nil {
				t.Fatal("followed an untrusted native home symlink")
			}
			entries, err := os.ReadDir(outside)
			if err != nil || len(entries) != 0 {
				t.Fatalf("wrote through native home symlink: %v", err)
			}
		})
	}
}

func TestManagedSkillHomeRejectsNonDirectoryWithoutMutation(t *testing.T) {
	parent := t.TempDir()
	home := filepath.Join(parent, "home")
	original := []byte("keep user home file")
	if err := os.WriteFile(home, original, 0o600); err != nil {
		t.Fatal(err)
	}
	err := linkManagedSkillHomes(home, "skill", "skill", t.TempDir())
	if err == nil || err.Error() != "managed Skill home is not a directory" {
		t.Fatalf("non-directory home error: %v", err)
	}
	content, err := os.ReadFile(home)
	if err != nil || !bytes.Equal(content, original) {
		t.Fatalf("replaced user home file: %q %v", content, err)
	}
	entries, err := os.ReadDir(parent)
	if err != nil || len(entries) != 1 {
		t.Fatalf("created native home state after rejection: %v %v", entries, err)
	}
}

func TestManagedSkillHomeRejectsUserFileAtNativeLink(t *testing.T) {
	for _, directory := range []string{".codex", ".claude", filepath.Join(".pi", "agent")} {
		t.Run(directory, func(t *testing.T) {
			home, destination := t.TempDir(), t.TempDir()
			skills := filepath.Join(home, directory, "skills")
			if err := os.MkdirAll(skills, 0o700); err != nil {
				t.Fatal(err)
			}
			occupied := filepath.Join(skills, "skill")
			original := []byte("keep user Skill file")
			if err := os.WriteFile(occupied, original, 0o600); err != nil {
				t.Fatal(err)
			}
			err := linkManagedSkillHomes(home, "skill", "skill", destination)
			if err == nil || err.Error() != "skill skill agent home path is not its managed link" {
				t.Fatalf("occupied native Skill link error: %v", err)
			}
			content, err := os.ReadFile(occupied)
			if err != nil || !bytes.Equal(content, original) {
				t.Fatalf("replaced user Skill file: %q %v", content, err)
			}
		})
	}
}

func TestManagedSkillHomeRejectsChangedLinksAndInvalidNames(t *testing.T) {
	home, destination := t.TempDir(), t.TempDir()
	if err := linkManagedSkillHomes(home, "skill", "skill", destination); err != nil {
		t.Fatal(err)
	}
	if err := linkManagedSkillHomes(home, "skill", "skill", t.TempDir()); err == nil {
		t.Fatal("changed a frozen native Skill link")
	}
	for _, name := range []string{"../outside", "nested/skill", "nested\\skill", ".", ""} {
		if err := linkManagedSkillHomes(t.TempDir(), "skill", name, destination); err == nil {
			t.Fatalf("accepted unsafe name: %q", name)
		}
	}
	if err := linkManagedSkillHomes("relative", "skill", "skill", destination); err == nil {
		t.Fatal("accepted relative managed home")
	}
}

func TestManagedSkillMaterializationRejectsChangedDigestAndCancelledDownload(t *testing.T) {
	bundle := compileOwnerSkill(t, "---\nname: skill\ndescription: Example\nversion: 1.0.0\n---\nbody\n")
	server := skillArchiveServer(t, bundle.Archive)
	engine := NewSupervisorManagedEngine("owner", t.TempDir(), nil)
	root, home := t.TempDir(), t.TempDir()
	request := ownerSkillRequest("skill", bundle.SHA256, server.URL)
	if err := engine.materializeMemberSkills(t.Context(), root, home, request); err != nil {
		t.Fatal(err)
	}
	request.Capabilities.Skills[0].Digest = "sha256:changed"
	if err := engine.materializeMemberSkills(t.Context(), root, home, request); err == nil {
		t.Fatal("accepted changed archive digest")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := engine.materializeMemberSkills(ctx, t.TempDir(), t.TempDir(), request); err == nil {
		t.Fatal("cancelled download continued")
	}
	body, err := os.ReadFile(filepath.Join(home, ".pi", "agent", "skills", "skill", "SKILL.md"))
	if err != nil || len(body) == 0 {
		t.Fatalf("failed retry removed original package: %v", err)
	}
}

func TestManagedSkillMaterializationRejectsUnsafeArchive(t *testing.T) {
	for _, path := range []string{"../outside", "linked"} {
		t.Run(path, func(t *testing.T) {
			var buffer bytes.Buffer
			writer := zip.NewWriter(&buffer)
			entry, _ := writer.Create("SKILL.md")
			_, _ = entry.Write([]byte("---\nname: skill\ndescription: Example\nversion: 1.0.0\n---\nbody\n"))
			header := &zip.FileHeader{Name: path}
			if path == "linked" {
				header.SetMode(os.ModeSymlink | 0o777)
			}
			entry, _ = writer.CreateHeader(header)
			_, _ = entry.Write([]byte("outside"))
			_ = writer.Close()
			sum := sha256.Sum256(buffer.Bytes())
			server := skillArchiveServer(t, buffer.Bytes())
			engine := NewSupervisorManagedEngine("owner", t.TempDir(), nil)
			if err := engine.materializeMemberSkills(t.Context(), t.TempDir(), t.TempDir(), ownerSkillRequest("skill", hex.EncodeToString(sum[:]), server.URL)); err == nil {
				t.Fatal("unsafe archive was published to native homes")
			}
		})
	}
}

func TestManagedSkillRejectsEscapingNameBeforeDownload(t *testing.T) {
	var called atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called.Store(true) }))
	defer server.Close()
	engine := NewSupervisorManagedEngine("owner", t.TempDir(), nil)
	request := ownerSkillRequest("../outside", "digest", server.URL)
	if err := engine.materializeMemberSkills(t.Context(), t.TempDir(), t.TempDir(), request); err == nil || called.Load() {
		t.Fatalf("unsafe name reached filesystem or network: called=%t err=%v", called.Load(), err)
	}
}

func skillArchiveServer(t *testing.T, archive []byte) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(archive) }))
	t.Cleanup(server.Close)
	return server
}
