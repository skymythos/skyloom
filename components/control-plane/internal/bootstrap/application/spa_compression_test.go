package application

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/edition"
)

func TestAcceptsEncoding(t *testing.T) {
	t.Parallel()
	cases := []struct {
		header string
		target string
		want   bool
	}{
		{"", "gzip", false},
		{"gzip, deflate, br", "br", true},
		{"gzip, deflate, br", "gzip", true},
		{"BR;q=0.8, gzip;q=1.0", "br", true},
		{"br;q=0, gzip;q=0.9", "br", false},
		{"br;q=0, gzip;q=0.9", "gzip", true},
		{"br;q=invalid, gzip", "br", false},
		{"*", "br", false},
		{"zstd, gzip", "br", false},
	}
	for _, tc := range cases {
		if got := acceptsEncoding(tc.header, tc.target); got != tc.want {
			t.Fatalf("acceptsEncoding(%q, %q) = %v, want %v", tc.header, tc.target, got, tc.want)
		}
	}
}

func gunzipBytes(t *testing.T, data []byte) string {
	t.Helper()
	reader, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("gzip.NewReader: %v", err)
	}
	defer func() { _ = reader.Close() }()
	out, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("io.ReadAll: %v", err)
	}
	return string(out)
}

func gzipFixtureBytes(t *testing.T, text string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write([]byte(text)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func writeCompressionFixtureDir(t *testing.T) (string, string, string) {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	htmlBody := strings.Repeat("<!doctype html><html><body>console</body></html>\n", 10)
	jsBody := strings.Repeat("export const v = 'fusion-console';\n", 40)
	cssBody := strings.Repeat(".box { display: grid; }\n", 40)

	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte(htmlBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "index.html.gz"), gzipFixtureBytes(t, htmlBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "assets", "app-123.js"), []byte(jsBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "assets", "app-123.js.br"), []byte("BROTLI_PRECOMPRESSED_BYTES"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "assets", "app-123.js.gz"), gzipFixtureBytes(t, jsBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "assets", "no-pre-123.css"), []byte(cssBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "assets", "font.woff2"), []byte("WOFF2DATA"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root, htmlBody, jsBody
}

func TestSPAHandlerPrecompressedNegotiation(t *testing.T) {
	t.Parallel()
	root, htmlBody, jsBody := writeCompressionFixtureDir(t)
	handler := spaHandler(root)

	t.Run("prefers brotli over gzip when precompressed", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/assets/app-123.js", nil)
		req.Header.Set("Accept-Encoding", "gzip, deflate, br")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "br" {
			t.Fatalf("status=%d encoding=%q", rec.Code, rec.Header().Get("Content-Encoding"))
		}
		if !strings.Contains(rec.Header().Get("Content-Type"), "javascript") {
			t.Fatalf("unexpected Content-Type: %q", rec.Header().Get("Content-Type"))
		}
		if rec.Header().Get("Vary") != "Accept-Encoding" {
			t.Fatalf("Vary = %q", rec.Header().Get("Vary"))
		}
		if rec.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
			t.Fatalf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
		}
		if rec.Body.String() != "BROTLI_PRECOMPRESSED_BYTES" {
			t.Fatalf("body = %q", rec.Body.String())
		}
	})

	t.Run("falls back to gzip when br has q=0", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/assets/app-123.js", nil)
		req.Header.Set("Accept-Encoding", "br;q=0, gzip;q=0.8")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("status=%d encoding=%q", rec.Code, rec.Header().Get("Content-Encoding"))
		}
		if got := gunzipBytes(t, rec.Body.Bytes()); got != jsBody {
			t.Fatalf("decompressed mismatch")
		}
	})

	t.Run("serves uncompressed when no Accept-Encoding", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/assets/app-123.js", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "" {
			t.Fatalf("status=%d encoding=%q", rec.Code, rec.Header().Get("Content-Encoding"))
		}
		if rec.Body.String() != jsBody {
			t.Fatalf("plain body mismatch")
		}
	})

	t.Run("serves precompressed index.html for root and SPA fallback", func(t *testing.T) {
		for _, target := range []string{"/", "/w/ws-1/chat", "/index.html"} {
			req := httptest.NewRequest(http.MethodGet, target, nil)
			req.Header.Set("Accept-Encoding", "gzip")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "gzip" {
				t.Fatalf("%s: status=%d encoding=%q", target, rec.Code, rec.Header().Get("Content-Encoding"))
			}
			if rec.Header().Get("Cache-Control") != "no-cache, no-store, must-revalidate" {
				t.Fatalf("%s: Cache-Control=%q", target, rec.Header().Get("Cache-Control"))
			}
			if !strings.Contains(rec.Header().Get("Content-Type"), "text/html") {
				t.Fatalf("%s: Content-Type=%q", target, rec.Header().Get("Content-Type"))
			}
			if got := gunzipBytes(t, rec.Body.Bytes()); got != htmlBody {
				t.Fatalf("%s: html body mismatch", target)
			}
		}
	})
}

func TestSPAHandlerDynamicGzipAndSkips(t *testing.T) {
	t.Parallel()
	root, _, _ := writeCompressionFixtureDir(t)
	handler := spaHandler(root)

	t.Run("dynamically gzips CSS without companion file", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/assets/no-pre-123.css", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("status=%d encoding=%q", rec.Code, rec.Header().Get("Content-Encoding"))
		}
		if !strings.Contains(rec.Header().Get("Content-Type"), "text/css") {
			t.Fatalf("Content-Type = %q", rec.Header().Get("Content-Type"))
		}
		got := gunzipBytes(t, rec.Body.Bytes())
		if !strings.Contains(got, ".box { display: grid; }") {
			t.Fatalf("unexpected css body: %q", got)
		}
	})

	t.Run("HEAD dynamic gzip sends headers without body", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodHead, "/assets/no-pre-123.css", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "gzip" || rec.Body.Len() != 0 {
			t.Fatalf("status=%d encoding=%q len=%d", rec.Code, rec.Header().Get("Content-Encoding"), rec.Body.Len())
		}
	})

	t.Run("skips compression for Range requests and woff2 fonts", func(t *testing.T) {
		rangeReq := httptest.NewRequest(http.MethodGet, "/assets/app-123.js", nil)
		rangeReq.Header.Set("Accept-Encoding", "br, gzip")
		rangeReq.Header.Set("Range", "bytes=0-5")
		rangeRec := httptest.NewRecorder()
		handler.ServeHTTP(rangeRec, rangeReq)
		if rangeRec.Header().Get("Content-Encoding") != "" {
			t.Fatalf("expected no compression for Range request, got %q", rangeRec.Header().Get("Content-Encoding"))
		}

		fontReq := httptest.NewRequest(http.MethodGet, "/assets/font.woff2", nil)
		fontReq.Header.Set("Accept-Encoding", "br, gzip")
		fontRec := httptest.NewRecorder()
		handler.ServeHTTP(fontRec, fontReq)
		if fontRec.Code != http.StatusOK || fontRec.Header().Get("Content-Encoding") != "" || fontRec.Body.String() != "WOFF2DATA" {
			t.Fatalf("font status=%d encoding=%q body=%q", fontRec.Code, fontRec.Header().Get("Content-Encoding"), fontRec.Body.String())
		}
	})
}

func TestSPAHandlerInlinesRuntimeConfig(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	html := "<!doctype html><html><head><title>Console</title></head><body><div id=\"root\"></div><!-- __FUSION_RUNTIME_CONFIG__ --></body></html>"
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte(html), 0o644); err != nil {
		t.Fatal(err)
	}
	// 即使存在预压缩文件，也必须先替换占位符而不是直接回放未替换的 sidecar。
	if err := os.WriteFile(filepath.Join(root, "index.html.br"), []byte("STALE_BR"), 0o644); err != nil {
		t.Fatal(err)
	}
	handler := spaHandlerWithWorkMode(root, "cowork")

	t.Run("plain response inlines workMode and Vary header", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/w/ws-1/chat", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d", rec.Code)
		}
		if rec.Header().Get("Vary") != "Accept-Encoding" {
			t.Fatalf("Vary=%q", rec.Header().Get("Vary"))
		}
		if !strings.Contains(rec.Header().Get("Cache-Control"), "no-cache") {
			t.Fatalf("Cache-Control=%q", rec.Header().Get("Cache-Control"))
		}
		body := rec.Body.String()
		wantScript := `<script>window.__FUSION_CONFIG__ = {"edition":"` + edition.Current() + `","workMode":"cowork"};</script>`
		if !strings.Contains(body, wantScript) || strings.Contains(body, "__FUSION_RUNTIME_CONFIG__") {
			t.Fatalf("unexpected body: %q", body)
		}
	})

	t.Run("gzip response inlines workMode cleanly", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Accept-Encoding", "br, gzip")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("status=%d encoding=%q", rec.Code, rec.Header().Get("Content-Encoding"))
		}
		body := gunzipBytes(t, rec.Body.Bytes())
		wantScript := `<script>window.__FUSION_CONFIG__ = {"edition":"` + edition.Current() + `","workMode":"cowork"};</script>`
		if !strings.Contains(body, wantScript) {
			t.Fatalf("unexpected gzipped body: %q", body)
		}
	})
}
