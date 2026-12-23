package application

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	capabilityhttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/capability"
	httptaskruntime "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/taskruntime"
)

func isTrustedLocalBind(address string) bool {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func spaHandler(root string) http.Handler {
	return spaHandlerWithWorkMode(root, "all")
}

func spaHandlerWithWorkMode(root, workMode string) http.Handler {
	if workMode == "" {
		workMode = "all"
	}
	fileSystem := http.Dir(root)
	fileServer := http.FileServer(fileSystem)
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requestedPath := path.Clean(request.URL.Path)
		if isReservedBackendPath(requestedPath) {
			http.NotFound(writer, request)
			return
		}
		if requestedPath != "/" && requestedPath != "/index.html" {
			if tryServeExistingConsoleAsset(writer, request, fileSystem, fileServer, requestedPath) {
				return
			}
			if invalidResourcePageScope(request, requestedPath) {
				writeResourcePageScopeError(writer, request)
				return
			}
		}
		if err := serveSPAIndex(writer, request, fileSystem, workMode); err != nil {
			http.Error(writer, fmt.Sprintf("Web Console is not built: %v", err), http.StatusServiceUnavailable)
		}
	})
}

func invalidResourcePageScope(request *http.Request, requestedPath string) bool {
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		return false
	}
	segments := strings.SplitN(requestedPath, "/", 5)
	if len(segments) < 4 || !strings.EqualFold(segments[1], "w") || segments[2] == "" {
		return false
	}
	if !strings.EqualFold(segments[3], "marketplace") && !strings.EqualFold(segments[3], "knowledge") {
		return false
	}
	return !validResourceScopeQuery(request.URL.RawQuery)
}

// 仅校验 scope，目录搜索等其他参数仍由 Console 按 URLSearchParams 解析。
func validResourceScopeQuery(rawQuery string) bool {
	seen := false
	for field := range strings.SplitSeq(rawQuery, "&") {
		key, value, _ := strings.Cut(field, "=")
		name, _ := url.QueryUnescape(key)
		if name != "scope" {
			continue
		}
		scope, err := url.QueryUnescape(value)
		if seen || err != nil || !assetlibrary.Scope(scope).Valid() {
			return false
		}
		seen = true
	}
	return true
}

func writeResourcePageScopeError(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	writer.Header().Set("Cache-Control", "no-store")
	writer.WriteHeader(http.StatusBadRequest)
	if request.Method == http.MethodGet {
		_, _ = writer.Write([]byte(`<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>无效的资源范围</title><main><h1>无效的资源范围</h1><p>链接中的 scope 只能指定一次，允许值为 workspace（工作区）或 public（公开）。</p><p><a href="?">清除无效参数并重新打开</a></p></main></html>`))
	}
}

// registerTaskRuntimeRoutes is the single production registration point for
// taskruntime paths. Keeping the loop here ensures newly declared runtime
// routes reach the main mux through the same authentication boundary.
func registerTaskRuntimeRoutes(mux *http.ServeMux, handler *httptaskruntime.Handler, protect func(http.Handler) http.Handler) {
	if mux == nil || handler == nil || protect == nil {
		return
	}
	protected := protect(handler)
	for _, pattern := range handler.Paths() {
		mux.Handle(pattern, protected)
	}
}

func registerCapabilityRoutes(mux *http.ServeMux, handler *capabilityhttp.Handler, protect func(http.Handler) http.Handler) {
	protected := protect(handler)
	for _, pattern := range handler.Paths() {
		mux.Handle(pattern, protected)
	}
}

func setConsoleCachePolicy(writer http.ResponseWriter, requestedPath string) {
	if requestedPath == "/" || requestedPath == "/index.html" {
		writer.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		return
	}
	if strings.HasPrefix(requestedPath, "/assets/") {
		writer.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		return
	}
	writer.Header().Set("Cache-Control", "no-cache")
}
