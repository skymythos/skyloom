// Package compression 提供基于对象池的动态 HTTP gzip 压缩中间件，严格避开流式 SSE、gRPC、WebSocket、已压缩静态资产与小响应。
package compression

import (
	"bufio"
	"compress/gzip"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

const minCompressBytes = 1024

var gzipWriterPool = sync.Pool{
	New: func() any {
		return gzip.NewWriter(io.Discard)
	},
}

// Middleware 对满足条件的可压缩响应启用池化动态 gzip 压缩。
func Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !shouldAttemptCompression(r) {
			next.ServeHTTP(w, r)
			return
		}
		gw := &gzipResponseWriter{ResponseWriter: w, statusCode: http.StatusOK}
		defer gw.finish()
		next.ServeHTTP(gw, r)
	})
}

func shouldAttemptCompression(r *http.Request) bool {
	if r == nil || r.Method == http.MethodHead || r.Method == http.MethodConnect {
		return false
	}
	if r.Header.Get("Range") != "" || r.Header.Get("Upgrade") != "" {
		return false
	}
	if strings.Contains(strings.ToLower(r.Header.Get("Connection")), "upgrade") {
		return false
	}
	return acceptsEncoding(r.Header.Get("Accept-Encoding"), "gzip")
}

func acceptsEncoding(header, target string) bool {
	for part := range strings.SplitSeq(header, ",") {
		segments := strings.Split(strings.TrimSpace(part), ";")
		name := strings.TrimSpace(segments[0])
		if !strings.EqualFold(name, target) && name != "*" {
			continue
		}
		if parseQuality(segments[1:]) > 0 {
			return true
		}
	}
	return false
}

func parseQuality(params []string) float64 {
	q := 1.0
	for _, param := range params {
		k, v, ok := strings.Cut(strings.TrimSpace(param), "=")
		if !ok || !strings.EqualFold(strings.TrimSpace(k), "q") {
			continue
		}
		parsed, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return 0
		}
		q = parsed
	}
	return q
}

type gzipResponseWriter struct {
	http.ResponseWriter
	statusCode  int
	wroteHeader bool
	decided     bool
	compress    bool
	buf         []byte
	gzw         *gzip.Writer
}

func (w *gzipResponseWriter) WriteHeader(code int) {
	if w.wroteHeader {
		return
	}
	w.statusCode = code
	w.wroteHeader = true
	if !w.headerForbidsCompression(code) {
		return
	}
	w.decided = true
	w.compress = false
	w.ResponseWriter.WriteHeader(code)
}

func (w *gzipResponseWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.statusCode = http.StatusOK
		w.wroteHeader = true
	}
	if !w.decided {
		if w.headerForbidsCompression(w.statusCode) {
			w.decided = true
			w.compress = false
			w.ResponseWriter.WriteHeader(w.statusCode)
			return w.ResponseWriter.Write(p)
		}
		w.buf = append(w.buf, p...)
		if len(w.buf) < minCompressBytes {
			return len(p), nil
		}
		if err := w.startGzip(); err != nil {
			return 0, err
		}
		return len(p), nil
	}
	if w.compress {
		return w.gzw.Write(p)
	}
	return w.ResponseWriter.Write(p)
}

func (w *gzipResponseWriter) Flush() {
	if !w.decided {
		// 显式 Flush 说明调用方需要实时流式输出（例如 SSE）；立即以未压缩模式透传并刷出。
		w.flushPlain()
	} else if w.compress && w.gzw != nil {
		if err := w.gzw.Flush(); err != nil {
			w.compress = false
		}
	}
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (w *gzipResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hijacker, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("compression: underlying ResponseWriter does not implement http.Hijacker")
	}
	return hijacker.Hijack()
}

func (w *gzipResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *gzipResponseWriter) startGzip() error {
	w.decided = true
	w.compress = true
	h := w.Header()
	h.Del("Content-Length")
	h.Set("Content-Encoding", "gzip")
	addVaryHeader(h, "Accept-Encoding")
	w.ResponseWriter.WriteHeader(w.statusCode)
	writer, _ := gzipWriterPool.Get().(*gzip.Writer)
	if writer == nil {
		writer = gzip.NewWriter(w.ResponseWriter)
	} else {
		writer.Reset(w.ResponseWriter)
	}
	w.gzw = writer
	if len(w.buf) > 0 {
		_, err := w.gzw.Write(w.buf)
		w.buf = nil
		return err
	}
	return nil
}

func (w *gzipResponseWriter) flushPlain() {
	w.decided = true
	w.compress = false
	if w.wroteHeader {
		w.ResponseWriter.WriteHeader(w.statusCode)
	}
	if len(w.buf) > 0 {
		if _, err := w.ResponseWriter.Write(w.buf); err != nil {
			w.buf = nil
			return
		}
		w.buf = nil
	}
}

func (w *gzipResponseWriter) finish() {
	if !w.decided {
		w.flushPlain()
		return
	}
	if !w.compress || w.gzw == nil {
		return
	}
	closeErr := w.gzw.Close()
	w.gzw.Reset(io.Discard)
	if closeErr == nil {
		gzipWriterPool.Put(w.gzw)
	}
	w.gzw = nil
}

func (w *gzipResponseWriter) headerForbidsCompression(code int) bool {
	if (code >= 100 && code < 200) || code == http.StatusNoContent || code == http.StatusNotModified {
		return true
	}
	h := w.Header()
	if h.Get("Content-Encoding") != "" {
		return true
	}
	return isIncompressibleContentType(h.Get("Content-Type"))
}

func isIncompressibleContentType(raw string) bool {
	if strings.TrimSpace(raw) == "" {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(raw)
	if err != nil {
		mediaType = strings.ToLower(strings.TrimSpace(strings.Split(raw, ";")[0]))
	}
	mediaType = strings.ToLower(mediaType)
	if strings.HasPrefix(mediaType, "image/") || strings.HasPrefix(mediaType, "video/") || strings.HasPrefix(mediaType, "audio/") {
		return mediaType != "image/svg+xml"
	}
	switch mediaType {
	case "text/event-stream", "application/grpc", "application/zip", "application/gzip", "application/x-gzip", "application/zstd", "application/br", "font/woff2":
		return true
	default:
		return false
	}
}

func addVaryHeader(h http.Header, value string) {
	for _, existing := range h.Values("Vary") {
		for token := range strings.SplitSeq(existing, ",") {
			if strings.EqualFold(strings.TrimSpace(token), value) {
				return
			}
		}
	}
	h.Add("Vary", value)
}
