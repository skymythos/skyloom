package browserpreview

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/safefs"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

// FileRootResolver 复用会话文件工作区的权威绑定；每次读取重新打开和验证，调用方关闭句柄。
type FileRootResolver func(context.Context, string, string, string) (*os.Root, error)

type fileServers struct {
	mu      sync.Mutex
	resolve FileRootResolver
	servers map[string]*http.Server
	urls    map[string]string
	wait    sync.WaitGroup
	closed  bool
}

func (f *fileServers) open(ctx context.Context, c runnerv1.BrowserPreviewCommand) (string, error) {
	if f.resolve == nil {
		return "", errors.New("preview files unavailable")
	}
	root, err := f.resolve(ctx, c.WorkspaceID, c.ConversationID, c.Scope)
	if err != nil {
		return "", err
	}
	_ = root.Close()
	key := c.WorkspaceID + "\x00" + c.ConversationID + "\x00" + c.Scope
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return "", ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if base := f.urls[key]; base != "" {
		return base + escapedPath(c.Path), nil
	}
	if len(f.servers) >= 16 {
		return "", errors.New("preview file roots limit reached")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	server := &http.Server{Handler: f.handler(c), ReadHeaderTimeout: 5e9}
	f.servers[key] = server
	base := "http://" + listener.Addr().String() + "/"
	f.urls[key] = base
	f.wait.Go(func() { _ = server.Serve(listener) })
	return base + escapedPath(c.Path), nil
}

func escapedPath(name string) string {
	parts := strings.Split(name, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}

func (f *fileServers) close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	for _, server := range f.servers {
		_ = server.Close()
	}
	f.wait.Wait()
}

func (f *fileServers) handler(binding runnerv1.BrowserPreviewCommand) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "read only", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		if !validFileName(strings.TrimSuffix(name, "/")) {
			http.NotFound(w, r)
			return
		}
		root, err := f.resolve(r.Context(), binding.WorkspaceID, binding.ConversationID, binding.Scope)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer func() { _ = root.Close() }()
		boundary, err := safefs.OpenRoot(root)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer func() { _ = boundary.Close() }()
		serveFile(w, r, boundary, name)
	})
}

func serveFile(w http.ResponseWriter, r *http.Request, root *safefs.Root, name string) {
	candidate := strings.TrimSuffix(name, "/")
	if candidate == "" {
		candidate = "."
	}
	file, err := root.OpenFile(candidate, os.O_RDONLY, 0)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if info.IsDir() {
		serveIndex(w, r, root, candidate)
		return
	}
	if !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, path.Base(candidate), info.ModTime(), file)
}

func serveIndex(w http.ResponseWriter, r *http.Request, root *safefs.Root, directory string) {
	if !strings.HasSuffix(r.URL.Path, "/") {
		w.Header().Set("Location", url.PathEscape(path.Base(r.URL.Path))+"/")
		w.WriteHeader(http.StatusTemporaryRedirect)
		return
	}
	for _, index := range []string{"index.html", "index.htm"} {
		name := path.Join(directory, index)
		file, err := root.OpenFile(name, os.O_RDONLY, 0)
		if err != nil {
			continue
		}
		_ = file.Close()
		serveFile(w, r, root, name)
		return
	}
	http.NotFound(w, r)
}
