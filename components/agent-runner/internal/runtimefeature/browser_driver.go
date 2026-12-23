package runtimefeature

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/processgroup"
	contract "github.com/SkyMythos-ai/fusion-harness/libraries/harness/runtimefeature"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

type browserManifest struct {
	Version                string
	URL, SHA256, Directory string
	Size                   int64
}

type BrowserDriver struct {
	root            string
	bundledRoot     string
	manifest        browserManifest
	client          *http.Client
	ProcessRegistry interface{ RegisterManagedRoot(pid int) func() }
}

// NewBrowserDriver 优先使用镜像预装制品，旧镜像仍可显式下载同一固定版本。
// 预装目录位于持久 HOME 之外，挂载用户卷不会遮蔽浏览器；调用者不能指定下载地址。
func NewBrowserDriver(root string) (*BrowserDriver, error) {
	driver, err := browserDriverFor(root, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return nil, err
	}
	driver.bundledRoot = "/opt/fusion/browser/browsers"
	return driver, nil
}

func browserDriverFor(root, system, architecture string) (*BrowserDriver, error) {
	if system != "linux" {
		return nil, errors.New("optional browser requires a Linux Sandbox")
	}
	var release struct {
		Version   string
		Platforms map[string]browserManifest
	}
	if err := json.Unmarshal(browserReleaseJSON, &release); err != nil {
		return nil, err
	}
	manifest, ok := release.Platforms[architecture]
	if !ok {
		return nil, errors.New("unsupported browser architecture")
	}
	manifest.Version = release.Version
	return &BrowserDriver{root: root, manifest: manifest, client: safehttp.NewWithHeaderTimeout(15*time.Minute, safehttp.DefaultTimeout, false)}, nil
}

func (d *BrowserDriver) Version() string { return d.manifest.Version }
func (d *BrowserDriver) executable() string {
	if d.installationAt(d.bundledRoot) {
		return filepath.Join(d.bundledRoot, "cache", d.manifest.Directory, "chrome")
	}
	return filepath.Join(d.root, "cache", d.manifest.Directory, "chrome")
}
func (d *BrowserDriver) Installed() bool {
	return d.installationAt(d.bundledRoot) || d.installationAt(d.root)
}

// DownloadCachePresent 查询真实 HOME 缓存，不把自动化下载进度当作人工预览的安装记录。
func (d *BrowserDriver) DownloadCachePresent() bool {
	for _, name := range []string{"cache", "installed.json", "download.zip.part"} {
		if _, err := os.Lstat(filepath.Join(d.root, name)); !errors.Is(err, os.ErrNotExist) {
			return true
		}
	}
	return false
}

func (d *BrowserDriver) installationAt(root string) bool {
	if root == "" {
		return false
	}
	directory, err := os.OpenRoot(root)
	if err != nil {
		return false
	}
	defer func() { _ = directory.Close() }()
	raw, err := directory.ReadFile("installed.json")
	var receipt struct {
		SHA256  string `json:"sha256"`
		Version string `json:"version"`
	}
	if err != nil || json.Unmarshal(raw, &receipt) != nil || receipt.SHA256 != d.manifest.SHA256 || receipt.Version != d.Version() {
		return false
	}
	info, err := directory.Stat(filepath.Join("cache", d.manifest.Directory, "chrome"))
	return err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0
}

// Uninstall 只清理持久 HOME 中的下载缓存，不修改镜像自带的浏览器。
func (d *BrowserDriver) Uninstall() error {
	preview, err := d.previewLock(true)
	if err != nil {
		return err
	}
	defer func() { _ = preview.Close() }()
	lock, err := d.cacheLock(context.Background(), true, false)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	for _, name := range []string{"cache", "installed.json", "connection.json", "download.zip.part"} {
		if err := os.RemoveAll(filepath.Join(d.root, name)); err != nil {
			return err
		}
	}
	return d.cleanTemporary()
}

// Run 由一个 CommandContext 拥有 Node 及 Chromium 的整个进程组；取消后等待退出再删除临时目录。
// mode 只表达显示方式：headless 不启动 Xvfb，headed 由 serve.mjs 先启动虚拟显示再运行有头浏览器。
func (d *BrowserDriver) Run(ctx context.Context, mode string, ready func()) (result error) {
	lock, err := d.cacheLock(ctx, false, true)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	if err := d.cleanTemporary(); err != nil {
		return err
	}
	temporary, err := os.MkdirTemp("/tmp", "fb-")
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, os.RemoveAll(temporary)) }()
	connection := filepath.Join(d.root, "connection.json")
	defer func() {
		if err := os.Remove(connection); !errors.Is(err, os.ErrNotExist) {
			result = errors.Join(result, err)
		}
	}()
	startup, cancel := context.WithCancel(ctx)
	defer cancel()
	command := exec.CommandContext(startup, "node", "/opt/fusion/browser/serve.mjs")
	command.Env = append(os.Environ(), "TMPDIR="+temporary,
		"FUSION_BROWSER_EXECUTABLE="+d.executable(),
		"FUSION_BROWSER_CONNECTION_FILE="+connection,
		"FUSION_BROWSER_MODE="+contract.NormalizeMode(mode))
	processgroup.ConfigureCancellation(command)
	timer := time.AfterFunc(30*time.Second, cancel)
	defer timer.Stop()
	command.Stdout = &readyOutput{ready: func() { timer.Stop(); ready() }}
	command.Stderr = os.Stderr // worker 只输出无网页内容的启动诊断，不通过 HTTP 回显。
	if err := command.Start(); err != nil {
		return err
	}
	if d.ProcessRegistry != nil && command.Process != nil {
		defer d.ProcessRegistry.RegisterManagedRoot(command.Process.Pid)()
	}
	return command.Wait()
}

func (d *BrowserDriver) cleanTemporary() error {
	entries, err := os.ReadDir(d.root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "session-") || strings.HasPrefix(entry.Name(), ".install-") {
			if err := os.RemoveAll(filepath.Join(d.root, entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

type readyOutput struct {
	buffer string
	once   sync.Once
	ready  func()
}

func (w *readyOutput) Write(value []byte) (int, error) {
	w.buffer += string(value)
	if len(w.buffer) > 4096 {
		w.buffer = w.buffer[len(w.buffer)-4096:]
	}
	if strings.Contains(w.buffer, "FUSION_BROWSER_READY\n") {
		w.once.Do(w.ready)
	}
	return len(value), nil
}
