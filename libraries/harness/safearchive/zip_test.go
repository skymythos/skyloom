package safearchive_test

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/safearchive"
)

type zipEntrySpec struct {
	name string
	body string
	mode os.FileMode
}

func buildZip(t *testing.T, specs []zipEntrySpec) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, spec := range specs {
		hdr := &zip.FileHeader{Name: spec.name, Method: zip.Deflate}
		if spec.mode != 0 {
			hdr.SetMode(spec.mode)
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatalf("CreateHeader %q: %v", spec.name, err)
		}
		if _, err := w.Write([]byte(spec.body)); err != nil {
			t.Fatalf("Write %q: %v", spec.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	return buf.Bytes()
}

func TestCleanRelativePathRejectsTraversalAndWindowsEscapes(t *testing.T) {
	t.Parallel()
	bad := []string{
		"", "   ", ".", "..", "/", "\\",
		"/etc/passwd", "\\etc\\passwd",
		"../secret", "..\\secret", "a/../../secret",
		"a/b\x00c",
	}
	for _, raw := range bad {
		if got, ok := safearchive.CleanRelativePath(raw); ok {
			t.Fatalf("CleanRelativePath(%q) unexpectedly succeeded with %q", raw, got)
		}
	}
	good := map[string]string{
		"SKILL.md":           "SKILL.md",
		"scripts\\run.sh":    "scripts/run.sh",
		"./refs/guide.md":    "refs/guide.md",
		"dir/sub/../file.md": "dir/file.md",
	}
	for raw, want := range good {
		got, ok := safearchive.CleanRelativePath(raw)
		if !ok || got != want {
			t.Fatalf("CleanRelativePath(%q) = (%q, %v), want (%q, true)", raw, got, ok, want)
		}
	}
}

func TestReadZipBytesEnforcesBoundsAndSecurity(t *testing.T) {
	t.Parallel()

	traversalZip := buildZip(t, []zipEntrySpec{{name: "../../etc/passwd", body: "x"}})
	if _, err := safearchive.ReadZipBytes(t.Context(), traversalZip, safearchive.ZipLimits{MaxTotalBytes: 1024}); !errors.Is(err, safearchive.ErrInvalidEntryPath) {
		t.Fatalf("expected ErrInvalidEntryPath, got %v", err)
	}

	symlinkZip := buildZip(t, []zipEntrySpec{{name: "link", body: "/etc/passwd", mode: os.ModeSymlink | 0o777}})
	if _, err := safearchive.ReadZipBytes(t.Context(), symlinkZip, safearchive.ZipLimits{RejectSymlinks: true, MaxTotalBytes: 1024}); !errors.Is(err, safearchive.ErrUnsafeEntry) {
		t.Fatalf("expected ErrUnsafeEntry, got %v", err)
	}

	manyEntriesZip := buildZip(t, []zipEntrySpec{{name: "a", body: "1"}, {name: "b", body: "2"}, {name: "c", body: "3"}})
	if _, err := safearchive.ReadZipBytes(t.Context(), manyEntriesZip, safearchive.ZipLimits{MaxEntries: 2, MaxTotalBytes: 1024}); !errors.Is(err, safearchive.ErrTooManyEntries) {
		t.Fatalf("expected ErrTooManyEntries, got %v", err)
	}

	bombZip := buildZip(t, []zipEntrySpec{{name: "a.txt", body: "123456"}, {name: "b.txt", body: "123456"}})
	if _, err := safearchive.ReadZipBytes(t.Context(), bombZip, safearchive.ZipLimits{MaxTotalBytes: 10}); !errors.Is(err, safearchive.ErrSizeLimitExceeded) {
		t.Fatalf("expected ErrSizeLimitExceeded on total limit, got %v", err)
	}
	if _, err := safearchive.ReadZipBytes(t.Context(), bombZip, safearchive.ZipLimits{MaxFileBytes: 5, MaxTotalBytes: 100}); !errors.Is(err, safearchive.ErrSizeLimitExceeded) {
		t.Fatalf("expected ErrSizeLimitExceeded on per-file limit, got %v", err)
	}
}

func TestExtractZipToDirAndOpenMatchingZipEntry(t *testing.T) {
	t.Parallel()

	archive := buildZip(t, []zipEntrySpec{
		{name: "../escape", body: "bad"},
		{name: "bin/tool", body: "#!/bin/sh\necho ok\n", mode: 0o755},
	})
	src := filepath.Join(t.TempDir(), "archive.zip")
	if err := os.WriteFile(src, archive, 0o600); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "out")
	if err := safearchive.ExtractZipToDir(t.Context(), src, dest, safearchive.ZipLimits{MaxTotalBytes: 1024, RejectSymlinks: true, PreserveExec: true}); !errors.Is(err, safearchive.ErrInvalidEntryPath) {
		t.Fatalf("expected ErrInvalidEntryPath during ExtractZipToDir, got %v", err)
	}

	validArchive := buildZip(t, []zipEntrySpec{
		{name: "bin/tool", body: "#!/bin/sh\necho ok\n", mode: 0o755},
		{name: "README.md", body: "hello", mode: 0o644},
	})
	validSrc := filepath.Join(t.TempDir(), "valid.zip")
	if err := os.WriteFile(validSrc, validArchive, 0o600); err != nil {
		t.Fatal(err)
	}
	validDest := filepath.Join(t.TempDir(), "valid-out")
	if err := safearchive.ExtractZipToDir(t.Context(), validSrc, validDest, safearchive.ZipLimits{MaxTotalBytes: 1024, RejectSymlinks: true, PreserveExec: true}); err != nil {
		t.Fatalf("ExtractZipToDir failed: %v", err)
	}
	info, err := os.Stat(filepath.Join(validDest, "bin", "tool"))
	if err != nil || info.Mode()&0o111 == 0 {
		t.Fatalf("expected executable bit preserved, info=%v err=%v", info, err)
	}

	rc, found, err := safearchive.OpenMatchingZipEntry(validArchive, func(cleanRel string, _ *zip.File) bool {
		return filepath.Base(cleanRel) == "tool"
	})
	if err != nil || !found {
		t.Fatalf("OpenMatchingZipEntry = (%v, %v, %v)", rc, found, err)
	}
	_ = rc.Close()
}
