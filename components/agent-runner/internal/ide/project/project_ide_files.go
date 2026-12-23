package project

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/safefs"
)

// SetFileRootResolver 注入文件面板同源的会话 scope。输入 Workspace、Conversation、scope，
// 返回调用方须关闭的现有目录句柄；缺失目录返回错误，不能在预览请求中创建目录。
// 例如 project scope 返回项目根，未绑定项目时返回错误。
func (host *Host) SetFileRootResolver(resolve func(context.Context, string, string, string) (*os.Root, error)) {
	host.mu.Lock()
	defer host.mu.Unlock()
	host.fileRoots = resolve
}

func (host *Host) servePreviewFile(w http.ResponseWriter, r *http.Request, route projectIDERoute) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	scope, filePath, ok := previewFilePath(r, route)
	if !ok {
		http.Error(w, "invalid preview file path", http.StatusBadRequest)
		return
	}
	host.mu.Lock()
	resolve := host.fileRoots
	host.mu.Unlock()
	if resolve == nil {
		http.Error(w, "preview files unavailable", http.StatusServiceUnavailable)
		return
	}
	root, err := resolve(r.Context(), route.workspaceID, route.conversationID, scope)
	if err != nil || root == nil {
		http.NotFound(w, r)
		return
	}
	defer func() { _ = root.Close() }()
	file, name, directory, err := openPreviewFile(root, filePath)
	if err != nil {
		writePreviewFileError(w, r, err)
		return
	}
	serveOpenedPreviewFile(w, r, file, name, directory)
}

func serveOpenedPreviewFile(w http.ResponseWriter, r *http.Request, file *os.File, name string, directory bool) {
	defer func() { _ = file.Close() }()
	if directory && !strings.HasSuffix(r.URL.Path, "/") {
		location := path.Base(r.URL.EscapedPath()) + "/"
		if r.URL.RawQuery != "" {
			location += "?" + r.URL.RawQuery
		}
		w.Header().Set("Location", location)
		w.WriteHeader(http.StatusTemporaryRedirect)
		return
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, name, info.ModTime(), file)
}

func writePreviewFileError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, fs.ErrInvalid) {
		http.Error(w, "invalid preview file path", http.StatusBadRequest)
		return
	}
	http.NotFound(w, r)
}

func previewFilePath(r *http.Request, route projectIDERoute) (string, string, bool) {
	rawPrefix := ProjectIDEPrefix + route.workspaceID + "/conversations/" + route.conversationID + "/files/"
	raw := r.URL.EscapedPath()
	if !strings.HasPrefix(raw, rawPrefix) {
		return "", "", false
	}
	rest := strings.TrimPrefix(raw, rawPrefix)
	parts := strings.SplitN(rest, "/", 2)
	if len(parts) != 2 || !previewScope(parts[0]) {
		return "", "", false
	}
	if parts[1] == "" {
		return parts[0], "", true
	}
	if !validRawPreviewPath(parts[1]) {
		return "", "", false
	}
	decodedPrefix := "/files/" + parts[0] + "/"
	if !strings.HasPrefix(route.suffix, decodedPrefix) {
		return "", "", false
	}
	filePath := strings.TrimSuffix(strings.TrimPrefix(route.suffix, decodedPrefix), "/")
	return parts[0], filePath, validPreviewName(filePath)
}

func validRawPreviewPath(raw string) bool {
	segments := strings.Split(raw, "/")
	for index, segment := range segments {
		lower := strings.ToLower(segment)
		if segment == "" && index != len(segments)-1 || strings.Contains(lower, "%2f") || strings.Contains(lower, "%5c") {
			return false
		}
	}
	return true
}

func validPreviewName(name string) bool {
	if name == "" {
		return true
	}
	if !safefs.ValidPath(name) {
		return false
	}
	for segment := range strings.SplitSeq(name, "/") {
		lower := strings.ToLower(segment)
		if lower == ".fusion" || lower == ".git" || strings.HasPrefix(lower, ".fusion-") || strings.Contains(lower, "%2f") || strings.Contains(lower, "%5c") {
			return false
		}
	}
	return true
}

func previewScope(scope string) bool {
	switch scope {
	case "project", "repositories", "inputs", "artifacts":
		return true
	default:
		return false
	}
}

func openPreviewFile(root *os.Root, filePath string) (*os.File, string, bool, error) {
	boundary, err := safefs.OpenRoot(root)
	if err != nil {
		return nil, "", false, err
	}
	defer func() { _ = boundary.Close() }()
	name := filePath
	if name == "" {
		file, index, err := openPreviewIndex(boundary, ".")
		return file, index, true, err
	}
	file, err := boundary.OpenFile(name, os.O_RDONLY, 0)
	if err != nil {
		return nil, "", false, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, "", false, err
	}
	if !info.IsDir() {
		return file, name, false, nil
	}
	_ = file.Close()
	file, index, err := openPreviewIndex(boundary, name)
	return file, index, true, err
}

func openPreviewIndex(boundary *safefs.Root, directory string) (*os.File, string, error) {
	for _, index := range []string{"index.html", "index.htm"} {
		candidate := path.Join(directory, index)
		file, err := boundary.OpenFile(candidate, os.O_RDONLY, 0)
		if err == nil {
			return file, candidate, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, "", err
		}
	}
	return nil, "", fs.ErrNotExist
}
