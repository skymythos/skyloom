package runtimefeature

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	contract "github.com/SkyMythos-ai/fusion-harness/libraries/harness/runtimefeature"
)

type disappearingCacheDriver struct {
	*fakeDriver
	checks atomic.Int32
}

func (d *disappearingCacheDriver) Installed() bool {
	if d.checks.Add(1) == 2 {
		// 模拟 start 校验刚通过，安装目录即被并发卸载或存储故障删除。
		return d.installed.Swap(false)
	}
	return d.installed.Load()
}

func TestCachedStartNeverAuthorizesDownloadAfterCacheDisappears(t *testing.T) {
	t.Parallel()
	driver := &disappearingCacheDriver{fakeDriver: newFakeDriver()}
	driver.installed.Store(true)
	manager := openFake(t, t.TempDir(), driver)
	apply(t, manager, "start", "cached-start")
	status := waitState(t, manager, "failed")
	if status.ErrorCode != "installation_missing" || driver.installs.Load() != 0 {
		t.Fatalf("cached start implicitly downloaded: %+v", status)
	}
}

func TestMissingCacheRejectsStartBeforeAcceptingIntent(t *testing.T) {
	t.Parallel()
	driver := newFakeDriver()
	driver.installed.Store(true)
	manager := openFake(t, t.TempDir(), driver)
	driver.installed.Store(false)
	if _, err := manager.Apply(contract.Command{Action: "start", OperationID: "cached-start", ExpectedRevision: 1}); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("missing cache was accepted: %v", err)
	}
	if driver.installs.Load() != 0 {
		t.Fatal("missing cache triggered download")
	}
}

type failingLifecycleDriver struct {
	*fakeDriver
	phase string
}

func (d *failingLifecycleDriver) Run(context.Context, string, func()) error {
	return errors.New("browser crashed")
}
func (d *failingLifecycleDriver) Uninstall() error {
	if d.phase == "uninstall" {
		return errors.New("cache is busy")
	}
	return d.fakeDriver.Uninstall()
}

func TestLifecycleFailuresRetainRecoverableInstallation(t *testing.T) {
	t.Parallel()
	for _, phase := range []string{"run", "uninstall"} {
		t.Run(phase, func(t *testing.T) {
			driver := &failingLifecycleDriver{fakeDriver: newFakeDriver(), phase: phase}
			driver.installed.Store(true)
			manager := openFake(t, t.TempDir(), driver)
			action, code := "start", "browser_exited"
			if phase == "uninstall" {
				action, code = "uninstall", "uninstall_failed"
			}
			apply(t, manager, action, "one")
			status := waitState(t, manager, "failed")
			if !status.Installed || status.ErrorCode != code {
				t.Fatalf("installation fact lost: %+v", status)
			}
		})
	}
}

func TestStatusPersistenceFailureCancelsDownloadAndRejectsCommands(t *testing.T) {
	t.Parallel()
	driver := newFakeDriver()
	manager := openFake(t, t.TempDir(), driver)
	apply(t, manager, "enable", "one")
	progress := <-driver.started
	if err := os.Remove(manager.path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(manager.path, 0o700); err != nil {
		t.Fatal(err)
	}
	progress(1, 2)
	if _, err := manager.Status(); err == nil {
		t.Fatal("storage failure hidden")
	}
	if _, err := manager.Apply(contract.Command{Action: "stop", OperationID: "two", ExpectedRevision: 2}); err == nil {
		t.Fatal("commands accepted without persistent state")
	}
	closed := make(chan struct{})
	go func() { manager.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("failed state leaked download")
	}
}

func TestCorruptJournalDoesNotStartBrowserOrHoldCacheLock(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	path := filepath.Join(root, "state.json")
	for _, body := range []string{"{", `{"status":{"id":"wrong","revision":1}}`} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if manager, err := Open(t.Context(), root, newFakeDriver()); err == nil {
			manager.Close()
			t.Fatal("corrupt journal accepted")
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	openFake(t, root, newFakeDriver())
}

type observedDriver struct {
	*fakeDriver
	contexts chan context.Context
}

func (f *observedDriver) Run(ctx context.Context, mode string, ready func()) error {
	f.contexts <- ctx
	return f.fakeDriver.Run(ctx, mode, ready)
}

func TestRepeatedStartDoesNotCancelActiveBrowser(t *testing.T) {
	t.Parallel()
	f := &observedDriver{fakeDriver: newFakeDriver(), contexts: make(chan context.Context, 4)}
	f.installed.Store(true)
	m := openFake(t, t.TempDir(), f)
	apply(t, m, "start", "first")
	<-f.running
	active := <-f.contexts
	before, _ := m.Status()
	for _, action := range []string{"start", "enable"} {
		after := apply(t, m, action, "repeat-"+action)
		if after.Revision != before.Revision || active.Err() != nil {
			t.Fatal("duplicate intent interrupted active browser")
		}
	}
}

func TestCommandMustPersistBeforeAnyDownloadStarts(t *testing.T) {
	t.Parallel()
	f := newFakeDriver()
	m := openFake(t, t.TempDir(), f)
	if err := os.Remove(m.path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(m.path, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Apply(contract.Command{Action: "enable", OperationID: "not-committed", ExpectedRevision: 1}); err == nil {
		t.Fatal("uncommitted command accepted")
	}
	status, err := m.Status()
	if err != nil || status.Revision != 1 || f.installs.Load() != 0 {
		t.Fatal("failed commit changed execution")
	}
}

func TestDriverManifestSupportsOnlyReviewedLinuxArchives(t *testing.T) {
	t.Parallel()
	for _, architecture := range []string{"arm64", "amd64"} {
		driver, err := browserDriverFor(t.TempDir(), "linux", architecture)
		if err != nil || len(driver.manifest.SHA256) != 64 || driver.manifest.Size < 100<<20 || !strings.HasPrefix(driver.manifest.URL, "https://storage.googleapis.com/chrome-for-testing-public/") {
			t.Fatal("invalid reviewed manifest")
		}
		if driver.Version() != "153.0.8010.12" || driver.Installed() {
			t.Fatal("manifest creation installed browser")
		}
	}
	if _, err := browserDriverFor(t.TempDir(), "darwin", "arm64"); err == nil {
		t.Fatal("non-Linux download allowed")
	}
	if _, err := browserDriverFor(t.TempDir(), "linux", "unknown"); err == nil {
		t.Fatal("unreviewed architecture allowed")
	}
	if _, err := Open(t.Context(), "relative-root", newFakeDriver()); !errors.Is(err, ErrInvalid) {
		t.Fatal("relative feature root accepted")
	}
	_, _ = NewBrowserDriver(t.TempDir()) // 当前主机只检查构造，不执行网络或进程。
}

func TestReadyOutputHandlesPartialFramesOnlyOnce(t *testing.T) {
	t.Parallel()
	ready := 0
	writer := &readyOutput{ready: func() { ready++ }}
	for _, part := range []string{"FUSION_BROWSER_", "READY\n", strings.Repeat("x", 5000), "FUSION_BROWSER_READY\n"} {
		if _, err := writer.Write([]byte(part)); err != nil {
			t.Fatal(err)
		}
	}
	if ready != 1 {
		t.Fatal("readiness framing is not idempotent")
	}
}

func TestPartialFilesCannotEscapeFeatureCache(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	target := filepath.Join(root, "target")
	if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "download.zip.part")
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if _, err := partialSize(path); err == nil {
		t.Fatal("symbolic partial download accepted")
	}
}
