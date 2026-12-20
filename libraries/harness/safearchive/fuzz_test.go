package safearchive

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func buildFuzzZipSeed(entries map[string]string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range entries {
		w, err := zw.Create(name)
		if err == nil {
			_, _ = io.WriteString(w, body)
		}
	}
	_ = zw.Close()
	return buf.Bytes()
}

func FuzzExtractZipToDir(f *testing.F) {
	f.Add(buildFuzzZipSeed(map[string]string{"SKILL.md": "# valid", "sub/a.txt": "ok"}), "sub/a.txt")
	f.Add(buildFuzzZipSeed(map[string]string{"../../etc/passwd": "nope"}), "../../etc/passwd")
	f.Add(buildFuzzZipSeed(map[string]string{"/abs/path": "nope"}), "/abs/path")
	f.Add([]byte("not-a-zip"), "SKILL.md")

	f.Fuzz(func(t *testing.T, raw []byte, pathCandidate string) {
		if rel, ok := CleanRelativePath(pathCandidate); ok {
			if rel == "" || rel == "." || strings.HasPrefix(rel, "/") || strings.Contains(rel, "..") || !filepath.IsLocal(filepath.FromSlash(rel)) {
				t.Fatalf("CleanRelativePath accepted unsafe path %q -> %q", pathCandidate, rel)
			}
		}

		limits := ZipLimits{
			MaxEntries:     16,
			MaxFileBytes:   4096,
			MaxTotalBytes:  8192,
			RejectSymlinks: true,
		}
		files, err := ReadZipBytes(context.Background(), raw, limits)
		if err == nil {
			if len(files) > limits.MaxEntries {
				t.Fatalf("read %d entries > %d", len(files), limits.MaxEntries)
			}
			var total int64
			for _, file := range files {
				if !filepath.IsLocal(filepath.FromSlash(file.Path)) {
					t.Fatalf("non-local extracted path: %q", file.Path)
				}
				total += int64(len(file.Data))
			}
			if total > limits.MaxTotalBytes {
				t.Fatalf("total bytes %d > limit %d", total, limits.MaxTotalBytes)
			}
		}

		if rc, found, openErr := OpenMatchingZipEntry(raw, func(cleanRel string, _ *zip.File) bool {
			return cleanRel == "SKILL.md"
		}); openErr == nil && found && rc != nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(rc, 8192))
			_ = rc.Close()
		}

		if len(raw) > 16<<10 {
			return
		}
		tmpDir, mkErr := os.MkdirTemp("", "safearchive-fuzz-*")
		if mkErr != nil {
			t.Fatalf("mkdir temp: %v", mkErr)
		}
		defer func() { _ = os.RemoveAll(tmpDir) }()
		zipPath := filepath.Join(tmpDir, "in.zip")
		if writeErr := os.WriteFile(zipPath, raw, 0o600); writeErr != nil {
			t.Fatalf("write temp zip: %v", writeErr)
		}
		destDir := filepath.Join(tmpDir, "out")
		_ = ExtractZipToDir(context.Background(), zipPath, destDir, limits)
	})
}
