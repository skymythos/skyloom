package compression

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func FuzzCompressionMiddleware(f *testing.F) {
	f.Add("gzip, deflate", "application/json", bytes.Repeat([]byte(`{"ok":true}`), 150), http.MethodGet, "", "")
	f.Add("gzip;q=0", "text/plain", bytes.Repeat([]byte("abc"), 500), http.MethodPost, "", "")
	f.Add("br, *;q=0.5", "text/event-stream", bytes.Repeat([]byte("data: 1\n\n"), 200), http.MethodGet, "", "")
	f.Add("gzip", "application/octet-stream", []byte("small"), http.MethodGet, "bytes=0-1", "")
	f.Add("gzip", "application/json", bytes.Repeat([]byte("x"), 2048), http.MethodHead, "", "")

	f.Fuzz(func(t *testing.T, acceptEnc, contentType string, body []byte, method, rangeHdr, upgradeHdr string) {
		if len(body) > 32<<10 {
			body = body[:32<<10]
		}
		switch method {
		case http.MethodGet, http.MethodPost, http.MethodHead, http.MethodPut:
		default:
			method = http.MethodGet
		}

		handler := Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if contentType != "" {
				w.Header().Set("Content-Type", contentType)
			}
			w.WriteHeader(http.StatusOK)
			if method != http.MethodHead && len(body) > 0 {
				_, _ = w.Write(body)
			}
		}))

		req := httptest.NewRequest(method, "http://example.invalid/api/v1/test", nil)
		if acceptEnc != "" {
			req.Header.Set("Accept-Encoding", acceptEnc)
		}
		if rangeHdr != "" {
			req.Header.Set("Range", rangeHdr)
		}
		if upgradeHdr != "" {
			req.Header.Set("Upgrade", upgradeHdr)
		}

		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		resp := rec.Result()
		defer func() { _ = resp.Body.Close() }()

		if method == http.MethodHead {
			return
		}
		rawOut := rec.Body.Bytes()
		if strings.EqualFold(resp.Header.Get("Content-Encoding"), "gzip") {
			gr, err := gzip.NewReader(bytes.NewReader(rawOut))
			if err != nil {
				t.Fatalf("gzip reader failed: %v", err)
			}
			decoded, readErr := io.ReadAll(gr)
			_ = gr.Close()
			if readErr != nil {
				t.Fatalf("gzip read failed: %v", readErr)
			}
			if !bytes.Equal(decoded, body) {
				t.Fatalf("gunzipped body mismatch: got %d bytes, want %d", len(decoded), len(body))
			}
			return
		}
		if !bytes.Equal(rawOut, body) {
			t.Fatalf("uncompressed body mismatch: got %d bytes, want %d", len(rawOut), len(body))
		}
	})
}
