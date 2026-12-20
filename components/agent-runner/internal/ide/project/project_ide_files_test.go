package project

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func previewFileHost(t *testing.T, root string) *Host {
	t.Helper()
	host := previewTestHost(t)
	host.SetFileRootResolver(func(_ context.Context, workspace, conversation, scope string) (*os.Root, error) {
		if workspace != "workspace" || conversation != "conversation-a" {
			return nil, os.ErrNotExist
		}
		if scope == "project" {
			return os.OpenRoot(root)
		}
		return os.OpenRoot(filepath.Join(root, scope))
	})
	return host
}

// 归档会话没有可写 IDE 根；静态读取仍须逐请求检查身份、scope 和文件路径。
func TestProjectIDEPreviewFilesRemainReadableWithoutWritableIDE(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte("archived page"), 0o600); err != nil {
		t.Fatal(err)
	}
	host := previewFileHost(t, root)
	writableResolver := host.resolve
	writableCalls, guardCalls := 0, 0
	host.resolve = func(context.Context, string, string, string) (string, error) {
		writableCalls++
		return "", errors.New("archived thread has no writable IDE root")
	}
	host.SetAccessGuard(func(context.Context, string, string) error {
		guardCalls++
		return errors.New("thread is read only")
	})
	base := previewTestRoute("conversation-a") + "/files/project/"
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		response := projectIDERequest(t, host, method, base+"index.html", nil)
		if response.Code != http.StatusOK || method == http.MethodGet && response.Body.String() != "archived page" || method == http.MethodHead && response.Body.Len() != 0 {
			t.Fatalf("read-only file %s: %d %q", method, response.Code, response.Body.String())
		}
	}
	if writableCalls != 0 || guardCalls != 0 {
		t.Fatalf("static request touched writable IDE: resolver=%d guard=%d", writableCalls, guardCalls)
	}
	for _, target := range []string{previewTestRoute("conversation-a") + "/files/private/index.html", base + ".fusion/session.json"} {
		if response := projectIDERequest(t, host, http.MethodGet, target, nil); response.Code == http.StatusOK {
			t.Fatalf("unsafe path %q: %d", target, response.Code)
		}
	}
	for _, header := range []string{"X-Forwarded-User", "X-Fusion-Runtime-Generation"} {
		request := httptest.NewRequest(http.MethodGet, base+"index.html", nil)
		request.Header.Set("X-Forwarded-User", "owner")
		request.Header.Set("X-Fusion-Runtime-Generation", "7")
		request.Header.Set(header, "invalid")
		response := httptest.NewRecorder()
		host.ServeHTTP(response, request)
		if response.Code != http.StatusForbidden {
			t.Fatalf("invalid %s: %d", header, response.Code)
		}
	}
	if writableCalls != 0 || guardCalls != 0 {
		t.Fatalf("rejected file request touched writable IDE: resolver=%d guard=%d", writableCalls, guardCalls)
	}
	host.resolve = writableResolver
	if response := projectIDERequest(t, host, http.MethodPost, previewTestRoute("conversation-a")+"/previews", []byte(`{"port":3000}`)); response.Code != http.StatusConflict || guardCalls != 1 {
		t.Fatalf("preview registration bypassed writable guard: %d guard=%d", response.Code, guardCalls)
	}
}

// 目录无尾斜杠时，浏览器若直接打开 HTML，会把 ./app.js 解析到 scope 根。
// 先重定向到 site/，相对资源才能继续留在 site 内。
func TestProjectIDEPreviewDirectoryRedirectPreservesRelativeAssets(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "site"), 0o750); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"index.html": `<script src="./app.js"></script>`, "app.js": "window.ready=true"} {
		if err := os.WriteFile(filepath.Join(root, "site", name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	host := previewFileHost(t, root)
	public, err := url.Parse("https://example.test/__fusion_preview/workspaces/workspace/conversations/conversation-a/files/project/site?x=1")
	if err != nil {
		t.Fatal(err)
	}
	backend := previewTestRoute("conversation-a") + "/files/project/site"
	response := projectIDERequest(t, host, http.MethodGet, backend+"?x=1", nil)
	if response.Code != http.StatusTemporaryRedirect || response.Header().Get("Location") != "site/?x=1" {
		t.Fatalf("redirect: %d %q", response.Code, response.Header().Get("Location"))
	}
	location, err := url.Parse(response.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	canonical := public.ResolveReference(location)
	asset := canonical.ResolveReference(&url.URL{Path: "./app.js"})
	if canonical.Path != "/__fusion_preview/workspaces/workspace/conversations/conversation-a/files/project/site/" || !strings.HasSuffix(asset.Path, "/files/project/site/app.js") {
		t.Fatalf("relative asset escaped directory: %s -> %s", canonical, asset)
	}
	if result := projectIDERequest(t, host, http.MethodGet, backend+"/app.js", nil); result.Code != http.StatusOK || result.Body.String() != "window.ready=true" {
		t.Fatalf("relative asset: %d %q", result.Code, result.Body.String())
	}
}

func TestProjectIDEPreviewFilesServeHTMLRangeAndHeadWithoutIDE(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "site"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "site", "index.html"), []byte("<h1>preview</h1>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "index.htm"), []byte("root index"), 0o600); err != nil {
		t.Fatal(err)
	}
	host := previewFileHost(t, root)
	base := previewTestRoute("conversation-a") + "/files/project/site/"
	response := projectIDERequest(t, host, http.MethodGet, base, nil)
	if response.Code != http.StatusOK || response.Body.String() != "<h1>preview</h1>" || !strings.HasPrefix(response.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("HTML response: %d %q %q", response.Code, response.Header().Get("Content-Type"), response.Body.String())
	}
	rootResponse := projectIDERequest(t, host, http.MethodGet, previewTestRoute("conversation-a")+"/files/project/", nil)
	if rootResponse.Code != http.StatusOK || rootResponse.Body.String() != "root index" {
		t.Fatalf("root index: %d %q", rootResponse.Code, rootResponse.Body.String())
	}
	head := projectIDERequest(t, host, http.MethodHead, base, nil)
	if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Length") != "16" {
		t.Fatalf("HEAD response: %d %q %q", head.Code, head.Header().Get("Content-Length"), head.Body.String())
	}
	request := httptest.NewRequest(http.MethodGet, base+"index.html", nil)
	request.Header.Set("X-Forwarded-User", "owner")
	request.Header.Set("X-Fusion-Runtime-Generation", "7")
	request.Header.Set("Range", "bytes=4-10")
	rangeResponse := httptest.NewRecorder()
	host.ServeHTTP(rangeResponse, request)
	if rangeResponse.Code != http.StatusPartialContent || rangeResponse.Body.String() != "preview" {
		t.Fatalf("range: %d %q", rangeResponse.Code, rangeResponse.Body.String())
	}
	if len(host.instances) != 0 {
		t.Fatal("static preview started an IDE")
	}
}

func TestProjectIDEPreviewFilesRejectPrivatePathsAndMissingIndexes(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{".fusion", "empty"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, ".fusion", "secret"), []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".fusion-edit-key"), []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(".fusion", filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	host := previewFileHost(t, root)
	base := previewTestRoute("conversation-a") + "/files/project/"
	for _, suffix := range []string{".fusion/secret", ".FUSION/secret", ".fusion-edit-key", "alias/secret", "empty/", "../secret", "a%2Fsecret", "a%5Csecret", "a//secret"} {
		response := projectIDERequest(t, host, http.MethodGet, base+suffix, nil)
		if response.Code == http.StatusOK || strings.Contains(response.Body.String(), "private") {
			t.Errorf("unsafe path %q: %d %q", suffix, response.Code, response.Body.String())
		}
	}
	if response := projectIDERequest(t, host, http.MethodPost, base+"empty", nil); response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("method: %d", response.Code)
	}
	if response := projectIDERequest(t, host, http.MethodGet, previewTestRoute("conversation-b")+"/files/project/.fusion/secret", nil); response.Code == http.StatusOK {
		t.Fatalf("foreign session: %d", response.Code)
	}
	request := httptest.NewRequest(http.MethodGet, base+".fusion/secret", nil)
	request.Header.Set("X-Forwarded-User", "foreign")
	request.Header.Set("X-Fusion-Runtime-Generation", "7")
	unauthorized := httptest.NewRecorder()
	host.ServeHTTP(unauthorized, request)
	if unauthorized.Code != http.StatusForbidden {
		t.Fatalf("foreign owner: %d", unauthorized.Code)
	}
}
