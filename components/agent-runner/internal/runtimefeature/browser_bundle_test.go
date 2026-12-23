package runtimefeature

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func writeBrowserInstallation(t *testing.T, driver *BrowserDriver, root string) {
	t.Helper()
	executable := filepath.Join(root, "cache", driver.manifest.Directory, "chrome")
	if err := os.MkdirAll(filepath.Dir(executable), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(executable, []byte("browser-executable"), 0o755); err != nil {
		t.Fatal(err)
	}
	receipt, err := json.Marshal(map[string]string{"version": driver.Version(), "sha256": driver.manifest.SHA256})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "installed.json"), receipt, 0o644); err != nil {
		t.Fatal(err)
	}
}

func bundledTestDriver(t *testing.T) *BrowserDriver {
	t.Helper()
	driver := testBrowserDriver(t, browserZip(t, "chrome-test/chrome"), func(http.ResponseWriter, *http.Request) {
		t.Error("bundled browser requested a network download")
	})
	driver.bundledRoot = t.TempDir()
	writeBrowserInstallation(t, driver, driver.bundledRoot)
	return driver
}

func TestBundledBrowserIsAvailableWithoutWritableHomeCache(t *testing.T) {
	t.Parallel()
	driver := bundledTestDriver(t)
	expected := filepath.Join(driver.bundledRoot, "cache", driver.manifest.Directory, "chrome")
	if !driver.Installed() || driver.executable() != expected {
		t.Fatal("bundled browser was not selected")
	}
	if err := driver.Install(t.Context(), func(int64, int64) { t.Error("preinstalled browser reported a download") }); err != nil {
		t.Fatal(err)
	}
	executable, release, err := driver.AcquireInstallation(t.Context(), func(int64, int64) { t.Error("preview downloaded a bundled browser") })
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if executable != expected {
		t.Fatal(executable)
	}
	for _, name := range []string{"cache", "installed.json", "download.zip.part", "connection.json"} {
		if _, err := os.Lstat(filepath.Join(driver.root, name)); !os.IsNotExist(err) {
			t.Fatalf("preinstalled browser created mutable %s: %v", name, err)
		}
	}
}

func TestBundledBrowserRequiresMatchingReceiptAndExecutable(t *testing.T) {
	t.Parallel()
	for _, invalid := range []string{"version", "sha256", "json", "missing", "permissions"} {
		t.Run(invalid, func(t *testing.T) {
			driver := bundledTestDriver(t)
			receipt := filepath.Join(driver.bundledRoot, "installed.json")
			executable := driver.executable()
			var err error
			switch invalid {
			case "version", "sha256":
				value := map[string]string{"version": driver.Version(), "sha256": driver.manifest.SHA256}
				value[invalid] = "different-release"
				var raw []byte
				raw, err = json.Marshal(value)
				if err == nil {
					err = os.WriteFile(receipt, raw, 0o644)
				}
			case "json":
				err = os.WriteFile(receipt, []byte("{"), 0o644)
			case "missing":
				err = os.Remove(executable)
			case "permissions":
				err = os.Chmod(executable, 0o644)
			}
			if err != nil {
				t.Fatal(err)
			}
			if driver.Installed() {
				t.Fatal("invalid bundled browser accepted")
			}
			writeBrowserInstallation(t, driver, driver.root)
			if !driver.Installed() || driver.executable() != filepath.Join(driver.root, "cache", driver.manifest.Directory, "chrome") {
				t.Fatal("legacy HOME cache was not preserved")
			}
		})
	}
}

type bundledLifecycleDriver struct {
	*BrowserDriver
	runs atomic.Int32
}

func TestBrowserInstallationRejectsFilesLinkedOutsideItsRoot(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"installed.json", "cache/chrome-test/chrome"} {
		t.Run(name, func(t *testing.T) {
			driver := bundledTestDriver(t)
			outside := t.TempDir()
			writeBrowserInstallation(t, driver, outside)
			path := filepath.Join(driver.bundledRoot, name)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(outside, name), path); err != nil {
				t.Fatal(err)
			}
			if driver.Installed() {
				t.Fatal("installation accepted a receipt or executable outside its root")
			}
		})
	}
}

func (d *bundledLifecycleDriver) Run(ctx context.Context, _ string, ready func()) error {
	d.runs.Add(1)
	ready()
	<-ctx.Done()
	return ctx.Err()
}

func TestBundledBrowserStartsOnlyOnRequestAndSurvivesCacheCleanup(t *testing.T) {
	t.Parallel()
	driver := &bundledLifecycleDriver{BrowserDriver: bundledTestDriver(t)}
	manager := openFake(t, driver.root, driver)
	status, err := manager.Status()
	if err != nil || status.State != "stopped" || !status.Installed || driver.runs.Load() != 0 || status.DownloadCachePresent == nil || *status.DownloadCachePresent {
		t.Fatalf("bundled browser started by default: %+v, %v", status, err)
	}
	apply(t, manager, "start", "start")
	waitState(t, manager, "running")
	manager.Close()
	manager = openFake(t, driver.root, driver)
	waitState(t, manager, "running")
	if driver.runs.Load() != 2 {
		t.Fatal("saved running intent did not recover")
	}
	apply(t, manager, "stop", "stop")
	waitState(t, manager, "stopped")
	writeBrowserInstallation(t, driver.BrowserDriver, driver.root)
	status, err = manager.Status()
	if err != nil || status.DownloadCachePresent == nil || !*status.DownloadCachePresent || status.DownloadedBytes != 0 {
		t.Fatalf("preview-only legacy cache was hidden: %+v %v", status, err)
	}
	if driver.executable() != filepath.Join(driver.bundledRoot, "cache", driver.manifest.Directory, "chrome") {
		t.Fatal("legacy cache shadowed the current image bundle")
	}
	apply(t, manager, "uninstall", "clear-cache")
	status = waitState(t, manager, "stopped")
	if !status.Installed || !driver.Installed() || status.DownloadedBytes != 0 || status.DownloadCachePresent == nil || *status.DownloadCachePresent {
		t.Fatal("cleaning HOME cache removed the bundled installation")
	}
	if _, err := os.Stat(filepath.Join(driver.root, "cache")); !os.IsNotExist(err) {
		t.Fatal("legacy cache was not removed")
	}
	apply(t, manager, "start", "restart")
	waitState(t, manager, "running")
}
