package browserpreview

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

type fakeInstallation struct {
	released atomic.Int32
	fail     bool
}

func (f *fakeInstallation) Installed() bool { return true }
func (f *fakeInstallation) AcquireInstallation(context.Context, func(int64, int64)) (string, func(), error) {
	if f.fail {
		return "", nil, errors.New("cache failure")
	}
	return "/fixed/chrome", func() { f.released.Add(1) }, nil
}
func TestEngineOwnsIndependentProcessesAndCancelsThem(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(node, "shims") {
		if resolved, resolveErr := exec.Command(node, "-p", "process.execPath").Output(); resolveErr == nil {
			if trimmed := strings.TrimSpace(string(resolved)); trimmed != "" {
				node = trimmed
			}
		}
	}
	tools := t.TempDir()
	fixture := &cdpFixture{focus: true}
	endpoint := fixture.endpoint(t)
	script := filepath.Join(tools, "children.mjs")
	source := `import net from 'node:net';import http from 'node:http';import fs from 'node:fs';
const role=process.argv[2],args=process.argv.slice(3);
if(role==='chrome'){
 const display=process.env.FUSION_BROWSER_DISPLAY.slice(1),socket='/tmp/.X11-unix/X'+display;
 const vncPort=Number(process.env.FUSION_BROWSER_VNC_PORT);
 fs.writeFileSync(process.env.PREVIEW_TEST_VNCPORT,String(vncPort));
 fs.mkdirSync('/tmp/.X11-unix',{recursive:true});
 const socketRoot=process.env.TMPDIR;
 fs.mkdirSync(socketRoot+'/org.chromium.Chromium.ABCDEF');
 net.createServer(c=>c.end()).listen(socketRoot+'/org.chromium.Chromium.ABCDEF/SingletonSocket');
 fs.writeFileSync(process.env.PREVIEW_TEST_TMPDIR,socketRoot);
 net.createServer(c=>c.end()).listen(vncPort,'127.0.0.1',()=>{
  net.createServer(c=>c.end()).listen(socket,()=>{
   fs.writeFileSync(process.env.PREVIEW_TEST_SOCKET,socket);
   fs.writeFileSync(process.env.FUSION_BROWSER_CONNECTION_FILE,JSON.stringify({wsEndpoint:process.env.PREVIEW_TEST_CDP}));
  });
 });
}else if(role==='vnc'){
 fs.writeFileSync(process.env.PREVIEW_TEST_X11VNC_CALLED,'1');
 process.exit(1);
}else{
 const address=args[args.length-2],port=Number(address.split(':').at(-1));http.createServer((r,w)=>w.end('private-preview-view')).listen(port,'127.0.0.1');
}`
	if err := os.WriteFile(script, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, role := range map[string]string{"node": "chrome", "x11vnc": "vnc", "websockify": "web"} {
		wrapper := "#!/bin/sh\nexec " + strconv.Quote(node) + " " + strconv.Quote(script) + " " + role + " \"$@\"\n"
		if err := os.WriteFile(filepath.Join(tools, name), []byte(wrapper), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	socketRecord := filepath.Join(tools, "socket")
	temporaryRecord := filepath.Join(tools, "temporary")
	vncPortRecord := filepath.Join(tools, "vncport")
	x11vncCalledRecord := filepath.Join(tools, "x11vnc-called")
	t.Setenv("PREVIEW_TEST_TMPDIR", temporaryRecord)
	t.Setenv("PREVIEW_TEST_CDP", endpoint)
	t.Setenv("PREVIEW_TEST_SOCKET", socketRecord)
	t.Setenv("PREVIEW_TEST_VNCPORT", vncPortRecord)
	t.Setenv("PREVIEW_TEST_X11VNC_CALLED", x11vncCalledRecord)
	t.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Cleanup(func() {
		if socket, err := os.ReadFile(socketRecord); err == nil {
			_ = os.Remove(string(socket))
		}
	})
	installation := &fakeInstallation{}
	directory := filepath.Join(t.TempDir(), strings.Repeat("preview-", 12), strings.Repeat("private-profile-", 5))
	engine := &Engine{Cache: installation, Root: directory}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ready := make(chan Runtime, 1)
	done := make(chan error, 1)
	go func() {
		done <- engine.Run(ctx, "preview-one", runnerv1.BrowserPreviewCommand{}, func(int64, int64) {}, func(runtime Runtime) { ready <- runtime })
	}()
	var runtime Runtime
	select {
	case runtime = <-ready:
	case err := <-done:
		t.Fatal(err)
	case <-time.After(8 * time.Second):
		t.Fatal("engine did not become ready")
	}
	if !strings.HasPrefix(runtime.ViewURL, "http://127.0.0.1:") || !runtime.ResizeSupported {
		t.Fatal(runtime)
	}
	if vncPortData, err := os.ReadFile(vncPortRecord); err != nil || string(vncPortData) == "" || string(vncPortData) == "0" {
		t.Fatalf("FUSION_BROWSER_VNC_PORT missing: %q %v", vncPortData, err)
	}
	if _, err := os.Stat(x11vncCalledRecord); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("ExternalVNC preview should not invoke x11vnc")
	}
	response, err := http.Get(runtime.ViewURL + "/vnc.html")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if string(body) != "private-preview-view" {
		t.Fatal(string(body))
	}
	if err := runtime.Control(t.Context(), runnerv1.BrowserPreviewCommand{Action: "navigate", URL: "http://127.0.0.1:5173/"}); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("engine processes did not stop")
	}
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
	if installation.released.Load() != 1 {
		t.Fatal("installation lease not released")
	}
	tmp, err := os.ReadFile(temporaryRecord)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(tmp), "/tmp/fb-") {
		t.Fatal("preview reused its long profile directory for sockets", string(tmp))
	}
	if _, err := os.Stat(string(tmp)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("private socket directory leaked", err)
	}
	if response, err := http.Get(runtime.ViewURL + "/vnc.html"); err == nil {
		_ = response.Body.Close()
		t.Fatal("view port remained open")
	}
}
func TestEngineStartupFailuresReleaseInstallation(t *testing.T) {
	installation := &fakeInstallation{fail: true}
	engine := &Engine{Cache: installation, Root: t.TempDir()}
	if !engine.Installed() {
		t.Fatal("installation status lost")
	}
	if err := engine.Run(t.Context(), "id", runnerv1.BrowserPreviewCommand{}, func(int64, int64) {}, func(Runtime) {}); err == nil {
		t.Fatal("cache failure hidden")
	}
	installation.fail = false
	t.Setenv("PATH", t.TempDir())
	if err := engine.Run(t.Context(), "id", runnerv1.BrowserPreviewCommand{}, func(int64, int64) {}, func(Runtime) {}); err == nil {
		t.Fatal("missing node hidden")
	}
	if installation.released.Load() != 1 {
		t.Fatal("failed startup held installation")
	}
	closed := make(chan error)
	close(closed)
	if _, err := awaitChrome(t.Context(), filepath.Join(t.TempDir(), "missing.json"), closed); err == nil {
		t.Fatal("early exit hidden")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := awaitChrome(ctx, filepath.Join(t.TempDir(), "missing.json"), make(chan error)); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	output := &readyMarker{ready: func() {}}
	_, _ = output.Write([]byte(strings.Repeat("x", 5000)))
	_, _ = output.Write([]byte("FUSION_DESKTOP_READY\n"))
}

type previewRegistryFunc func(int) func()

func (f previewRegistryFunc) RegisterManagedRoot(pid int) func() { return f(pid) }

func TestStartChromeRegistersAndUnregistersManagedRoot(t *testing.T) {
	tools := t.TempDir()
	if err := os.WriteFile(filepath.Join(tools, "node"), []byte("#!/bin/sh\nsleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	var regCount, unregCount atomic.Int32
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done, _, err := startChrome(ctx, "/fixed/chrome", t.TempDir(), ":199", t.TempDir(), 15900, previewRegistryFunc(func(pid int) func() {
		if pid > 0 {
			regCount.Add(1)
		}
		return func() { unregCount.Add(1) }
	}))
	if err != nil {
		t.Fatal(err)
	}
	if regCount.Load() != 1 || unregCount.Load() != 0 {
		t.Fatalf("registration after start = (%d, %d)", regCount.Load(), unregCount.Load())
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("startChrome did not stop after cancel")
	}
	if unregCount.Load() != 1 {
		t.Fatalf("unregCount = %d, want 1", unregCount.Load())
	}
}
