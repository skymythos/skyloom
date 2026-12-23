package runtimefeature

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCompleteCorruptPartialRestartsWithoutRange(t *testing.T) {
	t.Parallel()
	body := []byte("verified archive")
	driver := testBrowserDriver(t, body, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "" {
			t.Error("corrupt complete archive produced an out-of-range retry")
		}
		_, _ = w.Write(body)
	})
	path := filepath.Join(driver.root, "download.zip.part")
	if err := os.WriteFile(path, bytes.Repeat([]byte("x"), len(body)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := driver.download(t.Context(), path, func(int64, int64) {}); err != nil {
		t.Fatal(err)
	}
	if !archiveMatches(path, driver.manifest.SHA256) {
		t.Fatal("complete corrupt archive was not replaced")
	}
}

// 在真实 HTTP 读取中取消，随后从已落盘字节续传并校验；不是把下载成功直接写进状态的替身。
func TestCanceledHTTPDownloadKeepsBytesAndResumes(t *testing.T) {
	t.Parallel()
	body := bytes.Repeat([]byte("x"), 2<<20)
	var calls atomic.Int32
	driver := testBrowserDriver(t, body, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			_, _ = w.Write(body[:1<<20])
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		offset, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(r.Header.Get("Range"), "bytes="), "-"))
		if err != nil || offset == 0 {
			t.Error("retry did not resume")
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", offset, len(body)-1, len(body)))
		w.WriteHeader(206)
		_, _ = w.Write(body[offset:])
	})
	path := filepath.Join(driver.root, "download.zip.part")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := driver.download(ctx, path, func(downloaded, _ int64) {
		if downloaded >= 1<<20 {
			cancel()
		}
	}); err == nil {
		t.Fatal("canceled download reported success")
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() < 1<<20 {
		t.Fatal("download bytes were discarded")
	}
	if err := driver.download(t.Context(), path, func(int64, int64) {}); err != nil {
		t.Fatal(err)
	}
	if !archiveMatches(path, driver.manifest.SHA256) || calls.Load() != 2 {
		t.Fatal("resume did not yield verified archive")
	}
}
