package runtimefeature

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func browserZip(t *testing.T, name string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	header := &zip.FileHeader{Name: name}
	header.SetMode(0o755)
	entry, err := writer.CreateHeader(header)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write([]byte("browser-executable")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func testBrowserDriver(t *testing.T, body []byte, serve http.HandlerFunc) *BrowserDriver {
	t.Helper()
	server := httptest.NewServer(serve)
	t.Cleanup(server.Close)
	digest := sha256.Sum256(body)
	return &BrowserDriver{root: t.TempDir(), manifest: browserManifest{URL: server.URL, SHA256: hex.EncodeToString(digest[:]), Directory: "chrome-test", Size: int64(len(body))}, client: server.Client()}
}

func TestDownloadResumesAndCacheIsUsableWithoutNetwork(t *testing.T) {
	t.Parallel()
	body := browserZip(t, "chrome-test/chrome")
	var calls atomic.Int32
	driver := testBrowserDriver(t, body, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Range") != "bytes=17-" {
			t.Errorf("range=%s", r.Header.Get("Range"))
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes 17-%d/%d", len(body)-1, len(body)))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(body[17:])
	})
	if err := os.WriteFile(filepath.Join(driver.root, "download.zip.part"), body[:17], 0o600); err != nil {
		t.Fatal(err)
	}
	var downloaded, total int64
	if err := driver.Install(t.Context(), func(a, b int64) { downloaded, total = a, b }); err != nil {
		t.Fatal(err)
	}
	if !driver.Installed() || downloaded != int64(len(body)) || total != int64(len(body)) {
		t.Fatal("verified installation not published")
	}
	if calls.Load() != 1 {
		t.Fatal("unexpected network calls")
	}
	if err := os.WriteFile(filepath.Join(driver.root, "download.zip.part"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := driver.Install(t.Context(), func(int64, int64) {}); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatal("complete archive requested network")
	}
	project := filepath.Join(filepath.Dir(driver.root), "project-sentinel")
	if err := os.WriteFile(project, []byte("preserve"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := driver.Uninstall(); err != nil {
		t.Fatal(err)
	}
	if driver.Installed() {
		t.Fatal("uninstall kept cache")
	}
	if _, err := os.Stat(project); err != nil {
		t.Fatal("uninstall touched project")
	}
}

func TestServerIgnoringRangeRestartsRatherThanConcatenates(t *testing.T) {
	t.Parallel()
	body := browserZip(t, "chrome-test/chrome")
	driver := testBrowserDriver(t, body, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) })
	if err := os.WriteFile(filepath.Join(driver.root, "download.zip.part"), body[:20], 0o600); err != nil {
		t.Fatal(err)
	}
	if err := driver.Install(t.Context(), func(int64, int64) {}); err != nil {
		t.Fatal(err)
	}
	if !driver.Installed() {
		t.Fatal("installation was not committed")
	}
}

func TestChecksumFailureDoesNotPublishInstallation(t *testing.T) {
	t.Parallel()
	body := browserZip(t, "chrome-test/chrome")
	corrupt := append([]byte(nil), body...)
	corrupt[len(corrupt)-1] ^= 0xff
	driver := testBrowserDriver(t, body, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(corrupt) })
	if err := driver.Install(t.Context(), func(int64, int64) {}); err == nil {
		t.Fatal("checksum mismatch accepted")
	}
	if driver.Installed() {
		t.Fatal("failed archive marked installed")
	}
	if _, err := os.Stat(filepath.Join(driver.root, "download.zip.part")); !os.IsNotExist(err) {
		t.Fatal("corrupt complete download retained")
	}
}

func TestArchiveTraversalAndMissingExecutableAreRejected(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"../escape", "/escape", "chrome-test/missing"} {
		t.Run(strings.ReplaceAll(path, "/", "_"), func(t *testing.T) {
			body := browserZip(t, path)
			driver := testBrowserDriver(t, body, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) })
			if err := driver.Install(t.Context(), func(int64, int64) {}); err == nil {
				t.Fatal("unsafe archive accepted")
			}
			if driver.Installed() {
				t.Fatal("unsafe archive installed")
			}
		})
	}
}

func TestDownloadRangeBudgetAndCancellation(t *testing.T) {
	t.Parallel()
	for _, response := range []*http.Response{
		{StatusCode: 200, ContentLength: maxBrowserArchiveBytes + 1},
		{StatusCode: 206, Header: http.Header{"Content-Range": []string{"bytes 1-5/6"}}},
		{StatusCode: 503, Header: make(http.Header)},
	} {
		if _, _, err := downloadRange(response, 0); err == nil {
			t.Fatal("invalid range accepted")
		}
	}
	body := browserZip(t, "chrome-test/chrome")
	driver := testBrowserDriver(t, body, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.Copy(w, bytes.NewReader(body)) })
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := driver.Install(ctx, func(int64, int64) {}); err == nil {
		t.Fatal("canceled download installed")
	}
}
