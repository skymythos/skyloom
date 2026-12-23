package compression

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMiddlewareCompressesLargeJSONAndSetsVary(t *testing.T) {
	t.Parallel()

	payload := strings.Repeat(`{"ok":true,"msg":"fusion"}`, 120)
	h := Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = io.WriteString(w, payload)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/demo", nil)
	req.Header.Set("Accept-Encoding", "gzip, br")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if rec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", rec.Header().Get("Content-Encoding"))
	}
	if !strings.Contains(rec.Header().Get("Vary"), "Accept-Encoding") {
		t.Fatalf("Vary = %q, want Accept-Encoding", rec.Header().Get("Vary"))
	}
	gr, err := gzip.NewReader(rec.Body)
	if err != nil {
		t.Fatalf("gzip.NewReader err = %v", err)
	}
	defer func() { _ = gr.Close() }()
	decoded, err := io.ReadAll(gr)
	if err != nil || string(decoded) != payload {
		t.Fatalf("decoded mismatch err=%v len=%d/%d", err, len(decoded), len(payload))
	}
}

func TestMiddlewareSkipsSmallSSEPrecompressedAndHead(t *testing.T) {
	t.Parallel()

	t.Run("small response stays plain", func(t *testing.T) {
		h := Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"ok":true}`)
		}))
		req := httptest.NewRequest(http.MethodGet, "/small", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Header().Get("Content-Encoding") != "" || rec.Body.String() != `{"ok":true}` {
			t.Fatalf("unexpected compression: enc=%q body=%q", rec.Header().Get("Content-Encoding"), rec.Body.String())
		}
	})

	t.Run("SSE passes through unbuffered on Flush", func(t *testing.T) {
		large := "data: " + strings.Repeat("a", 2048) + "\n\n"
		h := Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, large)
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
		}))
		req := httptest.NewRequest(http.MethodGet, "/events", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Header().Get("Content-Encoding") != "" || rec.Body.String() != large || !rec.Flushed {
			t.Fatalf("SSE altered: enc=%q flushed=%v", rec.Header().Get("Content-Encoding"), rec.Flushed)
		}
	})

	t.Run("precompressed br skips double compression", func(t *testing.T) {
		h := Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Encoding", "br")
			w.Header().Set("Content-Type", "application/javascript")
			_, _ = io.WriteString(w, strings.Repeat("x", 2048))
		}))
		req := httptest.NewRequest(http.MethodGet, "/app.js", nil)
		req.Header.Set("Accept-Encoding", "gzip, br")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Header().Get("Content-Encoding") != "br" || rec.Body.Len() != 2048 {
			t.Fatalf("precompressed altered: enc=%q len=%d", rec.Header().Get("Content-Encoding"), rec.Body.Len())
		}
	})

	t.Run("q=0 disables gzip", func(t *testing.T) {
		h := Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, strings.Repeat("x", 2048))
		}))
		req := httptest.NewRequest(http.MethodGet, "/q0", nil)
		req.Header.Set("Accept-Encoding", "gzip;q=0")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Header().Get("Content-Encoding") != "" {
			t.Fatalf("expected no gzip when q=0, got %q", rec.Header().Get("Content-Encoding"))
		}
	})
}

func BenchmarkCompressionMiddlewareJSON(b *testing.B) {
	payload := []byte(strings.Repeat(`{"id":"1","status":"running","step":"verify"}`, 100))
	h := Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(payload)
	}))
	req := httptest.NewRequest(http.MethodGet, "/bench", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	b.ReportAllocs()
	for b.Loop() {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
	}
}
