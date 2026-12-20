package runtimefeature

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	contract "github.com/SkyMythos-ai/fusion-harness/libraries/harness/runtimefeature"
)

func TestPreviewInstallationLeaseCoordinatesDownloadAndUninstall(t *testing.T) {
	t.Parallel()
	body := browserZip(t, "chrome-test/chrome")
	var requests atomic.Int32
	driver := testBrowserDriver(t, body, func(w http.ResponseWriter, _ *http.Request) { requests.Add(1); _, _ = w.Write(body) })
	path, release, err := driver.AcquireInstallation(t.Context(), func(int64, int64) {})
	if err != nil {
		t.Fatal(err)
	}
	if path != driver.executable() || !driver.Installed() {
		t.Fatal(path)
	}
	_, second, err := driver.AcquireInstallation(t.Context(), func(int64, int64) { t.Error("cached install downloaded") })
	if err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 1 {
		t.Fatal(requests.Load())
	}
	if err := driver.Uninstall(); !errors.Is(err, ErrBrowserInUse) {
		t.Fatal(err)
	}
	if err := driver.CheckUnused(); !errors.Is(err, ErrBrowserInUse) {
		t.Fatal(err)
	}
	release()
	release()
	if err := driver.CheckUnused(); !errors.Is(err, ErrBrowserInUse) {
		t.Fatal(err)
	}
	second()
	if err := driver.CheckUnused(); err != nil {
		t.Fatal(err)
	}
	if err := driver.Uninstall(); err != nil {
		t.Fatal(err)
	}
	if driver.Installed() {
		t.Fatal("uninstall retained cache")
	}
}
func TestPreviewConcurrentAcquisitionPublishesOneInstallation(t *testing.T) {
	t.Parallel()
	body := browserZip(t, "chrome-test/chrome")
	var requests atomic.Int32
	driver := testBrowserDriver(t, body, func(w http.ResponseWriter, _ *http.Request) { requests.Add(1); _, _ = w.Write(body) })
	// 两个进程级驱动共享同一路径，但不共享 Manager state.json。
	peer := *driver
	var wait sync.WaitGroup
	start := make(chan struct{})
	for _, d := range []*BrowserDriver{driver, &peer} {
		wait.Add(1)
		go func(d *BrowserDriver) {
			defer wait.Done()
			<-start
			_, release, err := d.AcquireInstallation(t.Context(), func(int64, int64) {})
			if err != nil {
				entries, readErr := os.ReadDir(d.root)
				t.Errorf("%v root=%s entries=%v readErr=%v", err, d.root, entries, readErr)
				return
			}
			release()
		}(d)
	}
	close(start)
	wait.Wait()
	if requests.Load() != 1 {
		t.Fatal(requests.Load())
	}
}
func TestCacheLockCancellationAndAutomationUninstallAdmission(t *testing.T) {
	t.Parallel()
	driver := &BrowserDriver{root: t.TempDir()}
	lock, err := driver.cacheLock(t.Context(), true, true)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if _, err := driver.cacheLock(ctx, false, true); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	_ = lock.Close()
	body := browserZip(t, "chrome-test/chrome")
	driver = testBrowserDriver(t, body, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) })
	_, release, err := driver.AcquireInstallation(t.Context(), func(int64, int64) {})
	if err != nil {
		t.Fatal(err)
	}
	manager, err := Open(t.Context(), driver.root, driver)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	before, _ := manager.Status()
	if _, err := manager.Apply(contract.Command{Action: "uninstall", OperationID: "remove", ExpectedRevision: before.Revision}); !errors.Is(err, ErrBrowserInUse) {
		t.Fatal(err)
	}
	after, _ := manager.Status()
	if after.Revision != before.Revision {
		t.Fatal("refused uninstall changed state")
	}
	release()
	// 保持原自动化 manager 的状态，不由人工预览创建或覆盖。
	if _, err := os.Stat(filepath.Join(driver.root, "state.json")); err != nil {
		t.Fatal(err)
	}
}

func TestInstalledCacheIsReusableWhileAnotherPreviewKeepsLease(t *testing.T) {
	t.Parallel()
	body := browserZip(t, "chrome-test/chrome")
	entered, allow := make(chan struct{}), make(chan struct{})
	driver := testBrowserDriver(t, body, func(w http.ResponseWriter, _ *http.Request) { close(entered); <-allow; _, _ = w.Write(body) })
	peer := *driver
	first := make(chan func(), 1)
	go func() {
		_, release, err := driver.AcquireInstallation(t.Context(), func(int64, int64) {})
		if err != nil {
			t.Error(err)
			return
		}
		first <- release
	}()
	<-entered
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	reused := make(chan error, 1)
	go func() { reused <- peer.Install(ctx, func(int64, int64) {}) }()
	close(allow)
	release := <-first
	defer release()
	if err := <-reused; err != nil {
		t.Fatal("existing preview lease blocked reuse", err)
	}
	_, releasePeer, err := peer.AcquireInstallation(ctx, func(int64, int64) { t.Error("cache redownloaded") })
	if err != nil {
		t.Fatal(err)
	}
	releasePeer()
}

func TestAutomationStatusObservesPreviewInstalledCacheWithoutStarting(t *testing.T) {
	t.Parallel()
	body := browserZip(t, "chrome-test/chrome")
	var requests atomic.Int32
	driver := testBrowserDriver(t, body, func(w http.ResponseWriter, _ *http.Request) { requests.Add(1); _, _ = w.Write(body) })
	manager, err := Open(t.Context(), driver.root, driver)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	before, _ := manager.Status()
	if before.Installed || before.State != "not_installed" || before.DownloadCachePresent == nil || *before.DownloadCachePresent {
		t.Fatal(before)
	}
	_, release, err := driver.AcquireInstallation(t.Context(), func(int64, int64) {})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	after, _ := manager.Status()
	if !after.Installed || after.State != "stopped" || after.Revision != before.Revision || after.DownloadCachePresent == nil || !*after.DownloadCachePresent || after.DownloadedBytes != 0 {
		t.Fatal(after)
	}
	if _, err := manager.Apply(contract.Command{Action: "start", OperationID: "start-cached", ExpectedRevision: after.Revision}); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 1 {
		t.Fatal("automatic start downloaded cached browser")
	}
}
