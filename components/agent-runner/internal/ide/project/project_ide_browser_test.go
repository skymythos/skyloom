package project

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/coder/websocket"
)

// TestProjectIDEBrowserFixture exposes only a temporary project in an isolated
// test container. Opt in explicitly and publish its port on loopback only; this
// is a protocol/browser fixture, not a production identity service.
func TestProjectIDEBrowserFixture(t *testing.T) {
	address := os.Getenv("FUSION_TEST_IDE_LISTEN")
	if address == "" {
		t.Skip("set FUSION_TEST_IDE_LISTEN only in an isolated browser test container")
	}
	root := projectIDETestDirectory(t)
	project := os.Getenv("FUSION_TEST_IDE_ROOT")
	if project == "" {
		project = filepath.Join(root, "demo")
		if err := os.MkdirAll(project, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(project, "hello.ts"), []byte("export const greeting = 'Fusion';\nexport function hello() {\n  return greeting;\n}\n"), 0o640); err != nil {
			t.Fatal(err)
		}
	} else {
		info, err := os.Stat(project)
		if err != nil || !filepath.IsAbs(project) || !info.IsDir() {
			t.Fatal("FUSION_TEST_IDE_ROOT must name an existing absolute directory")
		}
	}
	host, err := NewProjectIDEHost(t.Context(), "u1", 7, filepath.Join(root, "runtime"), "/opt/fusion/code-server/extensions", func(_ context.Context, workspace, conversation, _ string) (string, error) {
		if workspace != "w1" || conversation != "c1" {
			return "", os.ErrNotExist
		}
		return project, nil
	}, CodeServerLauncher{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Close() })
	host.SetFileRootResolver(func(_ context.Context, workspace, conversation, scope string) (*os.Root, error) {
		if workspace != "w1" || conversation != "c1" || !previewScope(scope) {
			return nil, os.ErrNotExist
		}
		base, err := os.OpenRoot(project)
		if err != nil || scope == "project" {
			return base, err
		}
		defer func() { _ = base.Close() }()
		return base.OpenRoot(scope)
	})
	server := &http.Server{Handler: host, ReadHeaderTimeout: 5 * time.Second}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	if !listener.Addr().(*net.TCPAddr).IP.IsLoopback() {
		_ = listener.Close()
		t.Fatal("browser fixture must bind loopback")
	}
	t.Cleanup(func() { _ = server.Close() })
	go func() { _ = server.Serve(listener) }()
	previewPort := 5173
	if textPort := os.Getenv("FUSION_TEST_IDE_PORT"); textPort != "" {
		previewPort, err = strconv.Atoi(textPort)
		if err != nil || !runnerv1.AllowedProjectPreviewPort(previewPort) {
			t.Fatal("FUSION_TEST_IDE_PORT must be an allowed preview port")
		}
	} else {
		previewMux := http.NewServeMux()
		previewMux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
			conn, e := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if e != nil {
				return
			}
			defer conn.CloseNow()
			_ = conn.Write(r.Context(), websocket.MessageText, []byte("预览 WebSocket 已连接"))
			for {
				if _, _, e = conn.Read(r.Context()); e != nil {
					return
				}
			}
		})
		previewMux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write([]byte(`<!doctype html><meta charset="utf-8"><title>Fusion 预览验收</title><h1>项目页面预览</h1><p id="ws">正在连接开发服务</p><script>const ws=new WebSocket((location.protocol==='https:'?'wss:':'ws:')+'//'+location.host+'/ws');ws.onmessage=e=>document.getElementById('ws').textContent=e.data;</script>`))
		})
		preview := &http.Server{Addr: "127.0.0.1:5173", Handler: previewMux, ReadHeaderTimeout: 5 * time.Second}
		go func() { _ = preview.ListenAndServe() }()
		t.Cleanup(func() { _ = preview.Close() })
	}
	t.Logf("browser fixture ready on %s; project=%s; preview=%d", listener.Addr(), project, previewPort)
	select {
	case <-t.Context().Done():
	case <-time.After(45 * time.Minute):
	}
}
