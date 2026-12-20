package browserpreview

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

type fakeDriver struct {
	runs      atomic.Int32
	installed atomic.Bool
	target    string
	calls     chan runnerv1.BrowserPreviewCommand
	fail      bool
}

func (d *fakeDriver) Installed() bool { return d.installed.Load() }
func (d *fakeDriver) Run(ctx context.Context, _ string, _ runnerv1.BrowserPreviewCommand, progress func(int64, int64), ready func(Runtime)) error {
	d.runs.Add(1)
	progress(10, 20)
	if d.fail {
		return errors.New("failed")
	}
	d.installed.Store(true)
	ready(Runtime{ViewURL: d.target, ResizeSupported: true, Control: func(_ context.Context, c runnerv1.BrowserPreviewCommand) error { d.calls <- c; return nil }})
	<-ctx.Done()
	return ctx.Err()
}
func newTestService(t *testing.T, driver *fakeDriver, grace time.Duration) *Service {
	t.Helper()
	if driver.calls == nil {
		driver.calls = make(chan runnerv1.BrowserPreviewCommand, 16)
	}
	service, err := New(Config{Context: context.Background(), Driver: driver, ReconnectGrace: grace})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	return service
}
func awaitState(t *testing.T, s *Service, state string) runnerv1.BrowserPreviewStatus {
	t.Helper()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		status := s.Status()
		if status.State == state {
			return status
		}
		select {
		case <-deadline.C:
			t.Fatalf("want %s, got %+v", state, status)
		case <-tick.C:
		}
	}
}
func startTestSession(t *testing.T, s *Service) runnerv1.BrowserPreviewStatus {
	t.Helper()
	_, err := s.Apply(context.Background(), runnerv1.BrowserPreviewCommand{Action: "start", OperationID: "start", ExpectedRevision: s.Status().Revision})
	if err != nil {
		t.Fatal(err)
	}
	return awaitState(t, s, "running")
}
func TestLifecycleCASAndIdempotency(t *testing.T) {
	driver := &fakeDriver{}
	service := newTestService(t, driver, time.Minute)
	initial := service.Status()
	if initial.State != "stopped" || initial.Revision != 1 || driver.runs.Load() != 0 {
		t.Fatal(initial)
	}
	status := startTestSession(t, service)
	original := runnerv1.BrowserPreviewCommand{Action: "start", OperationID: "start", ExpectedRevision: 1}
	if _, err := service.Apply(context.Background(), original); err != nil {
		t.Fatal(err)
	}
	if driver.runs.Load() != 1 || status.DownloadedBytes != 10 || status.TotalBytes != 20 || !status.Installed || !status.ResizeSupported {
		t.Fatal(status)
	}
	original.Action = "stop"
	if _, err := service.Apply(context.Background(), original); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	stale := runnerv1.BrowserPreviewCommand{Action: "stop", OperationID: "stale", ExpectedRevision: 1, SessionID: status.SessionID}
	if _, err := service.Apply(context.Background(), stale); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	for _, action := range []string{"heartbeat", "navigate", "text", "file"} {
		c := runnerv1.BrowserPreviewCommand{Action: action, OperationID: action, ExpectedRevision: status.Revision, SessionID: status.SessionID}
		switch action {
		case "navigate":
			c.URL = "http://127.0.0.1:5173/"
		case "text":
			c.Text = "你好🙂\n第二行"
		case "file":
			c.WorkspaceID = "w"
			c.ConversationID = "c"
			c.Scope = "artifacts"
			c.Path = "中文.html"
		}
		got, err := service.Apply(context.Background(), c)
		if err != nil || got.Revision != status.Revision {
			t.Fatal(got, err)
		}
		if action != "heartbeat" && (<-driver.calls).Action != action {
			t.Fatal("wrong call")
		}
	}
	stop := runnerv1.BrowserPreviewCommand{Action: "stop", OperationID: "stop", ExpectedRevision: status.Revision, SessionID: status.SessionID}
	if _, err := service.Apply(context.Background(), stop); err != nil {
		t.Fatal(err)
	}
	stopped := awaitState(t, service, "stopped")
	if stopped.SessionID != "" || stopped.Revision != status.Revision+1 {
		t.Fatal(stopped)
	}
	if _, _, err := service.acquireView(status.SessionID); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if _, err := service.Apply(context.Background(), stop); err != nil {
		t.Fatal(err)
	}
	service.Close()
	service.Close()
	if _, err := service.Apply(context.Background(), runnerv1.BrowserPreviewCommand{Action: "start", OperationID: "later", ExpectedRevision: stopped.Revision}); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}
func TestServerLeaseStatusDoesNotRenewAndConnectionsDo(t *testing.T) {
	service := newTestService(t, &fakeDriver{}, 40*time.Millisecond)
	status := startTestSession(t, service)
	current, release, err := service.acquireView(status.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	service.expire(time.Now().Add(time.Hour))
	if current.ctx.Err() != nil || !service.Active() {
		t.Fatal("active view expired")
	}
	release()
	release()
	if service.Active() {
		t.Fatal("released connection active")
	}
	service.expire(time.Now().Add(time.Hour))
	if current.ctx.Err() == nil {
		t.Fatal("expiry did not cancel existing session")
	}
	awaitState(t, service, "stopped")
	other := newTestService(t, &fakeDriver{}, 20*time.Millisecond)
	startTestSession(t, other)
	awaitState(t, other, "stopped")
}
func TestFailureAndValidation(t *testing.T) {
	if _, err := New(Config{}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	service := newTestService(t, &fakeDriver{fail: true}, time.Minute)
	if _, err := service.Apply(context.Background(), runnerv1.BrowserPreviewCommand{Action: "start", OperationID: "one", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	failed := awaitState(t, service, "failed")
	if failed.ErrorCode == "" || failed.SessionID != "" {
		t.Fatal(failed)
	}
	commands := []runnerv1.BrowserPreviewCommand{
		{}, {Action: "other", OperationID: "id", ExpectedRevision: 1},
		{Action: "navigate", URL: "file:///etc/passwd", OperationID: "id", ExpectedRevision: 1},
		{Action: "navigate", URL: "https://u:p@example.com/", OperationID: "id", ExpectedRevision: 1},
		{Action: "text", Text: "", OperationID: "id", ExpectedRevision: 1},
		{Action: "file", WorkspaceID: "w", ConversationID: "c", Scope: "artifacts", Path: "../private", OperationID: "id", ExpectedRevision: 1},
		{Action: "file", WorkspaceID: "w", ConversationID: "c", Scope: "artifacts", Path: ".env", OperationID: "id", ExpectedRevision: 1},
		{Action: "file", WorkspaceID: "w", ConversationID: "c", Scope: "bad", Path: "a.html", OperationID: "id", ExpectedRevision: 1},
		{Action: "start", WorkspaceID: "w", OperationID: "id", ExpectedRevision: 1},
		{Action: "heartbeat", URL: "https://example.com/", OperationID: "id", ExpectedRevision: 1},
	}
	for _, c := range commands {
		if _, err := service.Apply(context.Background(), c); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%+v: %v", c, err)
		}
	}
}

type phasedDriver struct {
	finish, show chan struct{}
	progress     func(int64, int64)
}

func (*phasedDriver) Installed() bool { return false }
func (d *phasedDriver) Run(ctx context.Context, _ string, _ runnerv1.BrowserPreviewCommand, progress func(int64, int64), ready func(Runtime)) error {
	d.progress = progress
	progress(0, 100)
	select {
	case <-d.finish:
	case <-ctx.Done():
		return ctx.Err()
	}
	progress(100, 100)
	select {
	case <-d.show:
	case <-ctx.Done():
		return ctx.Err()
	}
	ready(Runtime{})
	<-ctx.Done()
	// 原下载任务的迟到通知不得覆盖停止事实。
	progress(50, 100)
	return ctx.Err()
}
func TestColdDownloadPublishesProgressBeforePreparingChrome(t *testing.T) {
	driver := &phasedDriver{finish: make(chan struct{}), show: make(chan struct{})}
	service, err := New(Config{Context: t.Context(), Driver: driver})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	if _, err := service.Apply(t.Context(), runnerv1.BrowserPreviewCommand{Action: "start", OperationID: "cold-start", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	download := awaitState(t, service, "downloading")
	if download.DownloadedBytes != 0 || download.TotalBytes != 100 || download.Installed {
		t.Fatal(download)
	}
	close(driver.finish)
	preparing := awaitState(t, service, "starting")
	if preparing.DownloadedBytes != 100 || preparing.TotalBytes != 100 {
		t.Fatal(preparing)
	}
	close(driver.show)
	running := awaitState(t, service, "running")
	if _, err := service.Apply(t.Context(), runnerv1.BrowserPreviewCommand{Action: "stop", OperationID: "cold-stop", ExpectedRevision: running.Revision, SessionID: running.SessionID}); err != nil {
		t.Fatal(err)
	}
	stopped := awaitState(t, service, "stopped")
	if stopped.DownloadedBytes != 100 || stopped.TotalBytes != 100 {
		t.Fatal("late progress replaced stopped facts", stopped)
	}
}

type bindingDriver struct {
	runs atomic.Int32
	sink *downloadSink
}

func (*bindingDriver) Installed() bool { return true }
func (d *bindingDriver) Run(ctx context.Context, _ string, _ runnerv1.BrowserPreviewCommand, _ func(int64, int64), ready func(Runtime)) error {
	d.runs.Add(1)
	ready(Runtime{BindDownloads: d.sink.bind, LastError: d.sink.errorCode})
	<-ctx.Done()
	return ctx.Err()
}
func TestOpeningExistingPreviewReusesChromeAndBindsFutureDownloads(t *testing.T) {
	sink := &downloadSink{}
	sink.errors.Store("")
	driver := &bindingDriver{sink: sink}
	service, err := New(Config{Context: t.Context(), Driver: driver})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	start := runnerv1.BrowserPreviewCommand{Action: "start", OperationID: "open-first", ExpectedRevision: 1, WorkspaceID: "w1", ConversationID: "c1"}
	if _, err := service.Apply(t.Context(), start); err != nil {
		t.Fatal(err)
	}
	running := awaitState(t, service, "running")
	// 下载开始后先冻结归属，再从另一会话继续使用同一人工浏览器。
	sink.pending = map[string]completedDownload{}
	sink.begin("download-original", "first.txt")
	next := runnerv1.BrowserPreviewCommand{Action: "start", OperationID: "open-next", ExpectedRevision: running.Revision, WorkspaceID: "w2", ConversationID: "c2"}
	reused, err := service.Apply(t.Context(), next)
	if err != nil {
		t.Fatal(err)
	}
	if driver.runs.Load() != 1 || reused.SessionID != running.SessionID || reused.Revision != running.Revision {
		t.Fatal("existing Chrome was replaced", reused)
	}
	sink.begin("download-next", "second.txt")
	first, ok := sink.finish("download-original", "completed")
	if !ok || first.binding != (downloadBinding{"w1", "c1"}) {
		t.Fatal(first)
	}
	second, ok := sink.finish("download-next", "completed")
	if !ok || second.binding != (downloadBinding{"w2", "c2"}) {
		t.Fatal(second)
	}
	// 原start重放不能重新绑定旧会话，也不能重启Chrome。
	if _, err := service.Apply(t.Context(), start); err != nil {
		t.Fatal(err)
	}
	sink.mu.Lock()
	binding := sink.binding
	sink.mu.Unlock()
	if binding != (downloadBinding{"w2", "c2"}) {
		t.Fatal("replay changed active download binding", binding)
	}
	sink.errors.Store("download_import_failed")
	if status := service.Status(); status.State != "running" || status.ErrorCode != "download_import_failed" {
		t.Fatal("download failure was hidden while preview remained usable", status)
	}
}

type lateReadyDriver struct{}

func (*lateReadyDriver) Installed() bool { return true }
func (*lateReadyDriver) Run(ctx context.Context, _ string, _ runnerv1.BrowserPreviewCommand, _ func(int64, int64), ready func(Runtime)) error {
	<-ctx.Done()
	ready(Runtime{})
	return ctx.Err()
}
func TestStopDuringStartupRejectsLateReadyAndDoesNotPublishView(t *testing.T) {
	service, err := New(Config{Context: t.Context(), Driver: &lateReadyDriver{}})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	starting, err := service.Apply(t.Context(), runnerv1.BrowserPreviewCommand{Action: "start", OperationID: "starting", ExpectedRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Apply(t.Context(), runnerv1.BrowserPreviewCommand{Action: "stop", OperationID: "cancel-start", ExpectedRevision: starting.Revision, SessionID: starting.SessionID})
	if err != nil {
		t.Fatal(err)
	}
	stopped := awaitState(t, service, "stopped")
	if stopped.SessionID != "" {
		t.Fatal("late ready restored revoked session", stopped)
	}
	if _, _, err := service.acquireView(starting.SessionID); !errors.Is(err, ErrConflict) {
		t.Fatal("revoked startup view became accessible", err)
	}
}

func TestStopResetsResizeSupported(t *testing.T) {
	driver := &fakeDriver{}
	service := newTestService(t, driver, time.Minute)
	status := startTestSession(t, service)
	if !status.ResizeSupported {
		t.Fatal("expected ResizeSupported=true while running")
	}
	if _, err := service.Apply(t.Context(), runnerv1.BrowserPreviewCommand{Action: "stop", OperationID: "stop-resize", ExpectedRevision: status.Revision, SessionID: status.SessionID}); err != nil {
		t.Fatal(err)
	}
	stopped := awaitState(t, service, "stopped")
	if stopped.ResizeSupported {
		t.Fatal("expected ResizeSupported=false after stop")
	}
}
