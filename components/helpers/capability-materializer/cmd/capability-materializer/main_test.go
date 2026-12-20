package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestRunDownloadsVerifiesAndMaterializesSkill(t *testing.T) {
	bundle := testBundle(t, []testZipEntry{
		{name: "manifest.yaml", body: "apiVersion: fusion.io/v1alpha1\n"},
		{name: "SKILL.md", body: "---\nname: tdd\ndescription: test first\n---\n"},
	})
	var authorization string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		authorization = request.Header.Get("Authorization")
		_, _ = writer.Write(bundle)
	}))
	t.Cleanup(server.Close)
	root := t.TempDir()
	lock := skillLock(server.URL, bundle)
	content, _ := json.Marshal(lock)
	environment := map[string]string{"FUSION_CAPABILITY_LOCK_JSON": string(content), "FUSION_CAPABILITY_ROOT": root, "FUSION_CAPABILITY_DOWNLOAD_TOKEN": "task-token"}
	if err := run(context.Background(), func(name string) string { return environment[name] }, server.Client()); err != nil {
		t.Fatal(err)
	}
	if authorization != "Bearer task-token" {
		t.Fatalf("Authorization = %q", authorization)
	}
	entrypoint := filepath.Join(root, "skills", "tidemind", "tdd", "1.0.0", "SKILL.md")
	if content, err := os.ReadFile(entrypoint); err != nil || !strings.Contains(string(content), "test first") {
		t.Fatalf("materialized entrypoint = %q, %v", content, err)
	}
}

func TestRunRejectsDigestMismatchAndUnsafeArchiveEntries(t *testing.T) {
	tests := []struct {
		name   string
		entry  testZipEntry
		mutate func(*sandbox.CapabilityLock)
	}{
		{"digest", testZipEntry{name: "SKILL.md", body: "x"}, func(lock *sandbox.CapabilityLock) { lock.Skills[0].Digest = "sha256:" + strings.Repeat("b", 64) }},
		{"traversal", testZipEntry{name: "../SKILL.md", body: "x"}, func(*sandbox.CapabilityLock) {}},
		{"symlink", testZipEntry{name: "SKILL.md", body: "/etc/passwd", mode: os.ModeSymlink}, func(*sandbox.CapabilityLock) {}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			bundle := testBundle(t, []testZipEntry{test.entry})
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) { _, _ = writer.Write(bundle) }))
			defer server.Close()
			lock := skillLock(server.URL, bundle)
			test.mutate(&lock)
			content, _ := json.Marshal(lock)
			environment := map[string]string{"FUSION_CAPABILITY_LOCK_JSON": string(content), "FUSION_CAPABILITY_ROOT": t.TempDir()}
			if err := run(context.Background(), func(name string) string { return environment[name] }, server.Client()); err == nil {
				t.Fatal("run() accepted unsafe bundle")
			}
		})
	}
}

func skillLock(downloadURL string, bundle []byte) sandbox.CapabilityLock {
	digest := sha256.Sum256(bundle)
	return sandbox.CapabilityLock{
		Version:       sandbox.CapabilityLockVersion,
		Skills:        []sandbox.SkillBundleLock{{ID: "tidemind/tdd", SkillName: "tdd", Version: "1.0.0", Digest: "sha256:" + hex.EncodeToString(digest[:]), BlobRef: "skills/tdd/1.0.0", DownloadURL: downloadURL, EntryPoint: "SKILL.md", Required: true}},
		StageProfiles: []sandbox.StageCapabilityProfile{{WorkNodeID: "code", Skills: []string{"tidemind/tdd"}}},
	}
}

type testZipEntry struct {
	name string
	body string
	mode os.FileMode
}

func testBundle(t *testing.T, entries []testZipEntry) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, entry := range entries {
		header := &zip.FileHeader{Name: entry.name, Method: zip.Deflate}
		if entry.mode != 0 {
			header.SetMode(entry.mode)
		}
		file, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte(entry.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}
