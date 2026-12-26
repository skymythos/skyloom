package application

import (
	"bytes"
	"compress/gzip"
	"io"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
)

const runtimeConfigPlaceholder = "<!-- __FUSION_RUNTIME_CONFIG__ -->"

var compressibleStaticExts = map[string]bool{
	".js":   true,
	".mjs":  true,
	".css":  true,
	".html": true,
	".json": true,
	".svg":  true,
	".yaml": true,
	".txt":  true,
	".xml":  true,
}

var staticMimeFallbacks = map[string]string{
	".js":   "text/javascript; charset=utf-8",
	".mjs":  "text/javascript; charset=utf-8",
	".css":  "text/css; charset=utf-8",
	".html": "text/html; charset=utf-8",
	".json": "application/json; charset=utf-8",
	".svg":  "image/svg+xml",
	".yaml": "application/yaml; charset=utf-8",
	".txt":  "text/plain; charset=utf-8",
	".xml":  "application/xml; charset=utf-8",
}

// acceptsEncoding 检查请求头 Accept-Encoding 是否显式允许目标编码且权重 q > 0。
func acceptsEncoding(header, target string) bool {
	if strings.TrimSpace(header) == "" {
		return false
	}
	for part := range strings.SplitSeq(header, ",") {
		name, q := parseEncodingItem(part)
		if name == target {
			return q > 0
		}
	}
	return false
}

func parseEncodingItem(item string) (string, float64) {
	segments := strings.Split(strings.TrimSpace(item), ";")
	name := strings.ToLower(strings.TrimSpace(segments[0]))
	q := 1.0
	for _, param := range segments[1:] {
		k, v, ok := strings.Cut(strings.TrimSpace(param), "=")
		if !ok || !strings.EqualFold(strings.TrimSpace(k), "q") {
			continue
		}
		parsed, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return name, 0
		}
		q = parsed
	}
	return name, q
}

func staticContentType(filePath string) string {
	ext := strings.ToLower(path.Ext(filePath))
	if value := mime.TypeByExtension(ext); value != "" {
		return value
	}
	return staticMimeFallbacks[ext]
}

func shouldNegotiateCompression(request *http.Request, filePath string) bool {
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		return false
	}
	if request.Header.Get("Range") != "" {
		return false
	}
	return compressibleStaticExts[strings.ToLower(path.Ext(filePath))]
}

// serveConsoleStaticFile 为控制台静态文件提供 br/gzip 预压缩协商与动态 gzip 兜底。
func serveConsoleStaticFile(writer http.ResponseWriter, request *http.Request, fileSystem http.FileSystem, filePath string) {
	if !shouldNegotiateCompression(request, filePath) {
		servePlainStaticFile(writer, request, fileSystem, filePath)
		return
	}
	writer.Header().Add("Vary", "Accept-Encoding")
	accept := request.Header.Get("Accept-Encoding")
	if acceptsEncoding(accept, "br") && tryServePrecompressed(writer, request, fileSystem, filePath, "br", ".br") {
		return
	}
	if acceptsEncoding(accept, "gzip") && tryServePrecompressed(writer, request, fileSystem, filePath, "gzip", ".gz") {
		return
	}
	if acceptsEncoding(accept, "gzip") && tryServeDynamicGzip(writer, request, fileSystem, filePath) {
		return
	}
	servePlainStaticFile(writer, request, fileSystem, filePath)
}

func tryServePrecompressed(writer http.ResponseWriter, request *http.Request, fileSystem http.FileSystem, filePath, encoding, suffix string) bool {
	file, err := fileSystem.Open(filePath + suffix)
	if err != nil {
		return false
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil || info.IsDir() {
		return false
	}
	if contentType := staticContentType(filePath); contentType != "" {
		writer.Header().Set("Content-Type", contentType)
	}
	writer.Header().Set("Content-Encoding", encoding)
	http.ServeContent(writer, request, path.Base(filePath), info.ModTime(), file)
	return true
}

func tryServeDynamicGzip(writer http.ResponseWriter, request *http.Request, fileSystem http.FileSystem, filePath string) bool {
	file, err := fileSystem.Open(filePath)
	if err != nil {
		return false
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil || info.IsDir() || info.Size() == 0 {
		return false
	}
	if contentType := staticContentType(filePath); contentType != "" {
		writer.Header().Set("Content-Type", contentType)
	}
	writer.Header().Set("Content-Encoding", "gzip")
	writer.Header().Del("Content-Length")
	if request.Method == http.MethodHead {
		writer.WriteHeader(http.StatusOK)
		return true
	}
	gzw := gzip.NewWriter(writer)
	_, _ = io.Copy(gzw, file)
	_ = gzw.Close()
	return true
}

func servePlainStaticFile(writer http.ResponseWriter, request *http.Request, fileSystem http.FileSystem, filePath string) {
	file, err := fileSystem.Open(filePath)
	if err != nil {
		http.NotFound(writer, request)
		return
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil || info.IsDir() {
		http.NotFound(writer, request)
		return
	}
	if contentType := staticContentType(filePath); contentType != "" {
		writer.Header().Set("Content-Type", contentType)
	}
	http.ServeContent(writer, request, path.Base(filePath), info.ModTime(), file)
}

func isReservedBackendPath(requestedPath string) bool {
	return requestedPath == "/api/v1" || strings.HasPrefix(requestedPath, "/api/v1/") ||
		requestedPath == "/auth/apigo" || strings.HasPrefix(requestedPath, "/auth/apigo/") ||
		requestedPath == "/internal" || strings.HasPrefix(requestedPath, "/internal/")
}

func tryServeExistingConsoleAsset(writer http.ResponseWriter, request *http.Request, fileSystem http.FileSystem, fileServer http.Handler, requestedPath string) bool {
	file, err := fileSystem.Open(requestedPath)
	if err != nil {
		return false
	}
	stat, statErr := file.Stat()
	_ = file.Close()
	if statErr != nil {
		return false
	}
	setConsoleCachePolicy(writer, requestedPath)
	if stat.IsDir() {
		fileServer.ServeHTTP(writer, request)
		return true
	}
	serveConsoleStaticFile(writer, request, fileSystem, requestedPath)
	return true
}

// serveSPAIndex 在 index.html 含运行模式占位符时内联 window.__FUSION_CONFIG__，否则沿用静态预压缩协商。
func serveSPAIndex(writer http.ResponseWriter, request *http.Request, fileSystem http.FileSystem, workMode string) error {
	raw, isDir, err := readSPAIndexBytes(fileSystem)
	if err != nil {
		return err
	}
	if isDir {
		http.NotFound(writer, request)
		return nil
	}
	setConsoleCachePolicy(writer, "/index.html")
	if !bytes.Contains(raw, []byte(runtimeConfigPlaceholder)) {
		serveConsoleStaticFile(writer, request, fileSystem, "/index.html")
		return nil
	}
	scriptTag := "<script>" + strings.TrimSpace(workModeConfigScript(workMode)) + "</script>"
	rendered := bytes.ReplaceAll(raw, []byte(runtimeConfigPlaceholder), []byte(scriptTag))
	writeRenderedSPAIndex(writer, request, rendered)
	return nil
}

func readSPAIndexBytes(fileSystem http.FileSystem) ([]byte, bool, error) {
	file, err := fileSystem.Open("/index.html")
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = file.Close() }()
	if info, statErr := file.Stat(); statErr == nil && info.IsDir() {
		return nil, true, nil
	}
	raw, readErr := safeio.ReadAllLimit(file, 4<<20)
	return raw, false, readErr
}

func canGzipRenderedIndex(request *http.Request) bool {
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		return false
	}
	return request.Header.Get("Range") == "" && acceptsEncoding(request.Header.Get("Accept-Encoding"), "gzip")
}

func writeRenderedSPAIndex(writer http.ResponseWriter, request *http.Request, rendered []byte) {
	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	writer.Header().Add("Vary", "Accept-Encoding")
	if canGzipRenderedIndex(request) {
		writer.Header().Set("Content-Encoding", "gzip")
		writer.Header().Del("Content-Length")
		if request.Method == http.MethodHead {
			writer.WriteHeader(http.StatusOK)
			return
		}
		gzw := gzip.NewWriter(writer)
		_, _ = gzw.Write(rendered)
		_ = gzw.Close()
		return
	}
	writer.WriteHeader(http.StatusOK)
	if request.Method != http.MethodHead {
		_, _ = writer.Write(rendered)
	}
}
