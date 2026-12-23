package development

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/runtimeactivity"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/runtimefeature"
	contract "github.com/SkyMythos-ai/fusion-harness/libraries/harness/runtimefeature"
)

type optionalFeatureDriver struct{ started chan struct{} }

func (*optionalFeatureDriver) Version() string { return "test" }
func (*optionalFeatureDriver) Installed() bool { return false }
func (d *optionalFeatureDriver) Install(ctx context.Context, _ func(int64, int64)) error {
	close(d.started)
	<-ctx.Done()
	return ctx.Err()
}
func (*optionalFeatureDriver) Run(context.Context, string, func()) error {
	return errors.New("not installed")
}
func (*optionalFeatureDriver) Uninstall() error { return nil }

func featureRequest() *http.Request {
	request := httptest.NewRequest(http.MethodGet, runtimefeature.Prefix, nil)
	request.Header.Set("X-Forwarded-User", "owner")
	request.Header.Set("X-Fusion-Runtime-Generation", "7")
	return request
}

func TestOptionalFeatureFailureStaysInsideItsOwnRoute(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	close := configureRuntimeFeatureHandler(t.Context(), mux, "owner", 7, runtimeactivity.New(), t.TempDir(), func(context.Context, string) (*runtimefeature.Manager, error) {
		return nil, errors.New("corrupt optional cache")
	})
	defer close()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) })
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, featureRequest())
	if w.Code != 503 {
		t.Fatal("optional failure was hidden")
	}
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if w.Code != 200 {
		t.Fatal("optional failure blocked core service")
	}
}

func TestOptionalDownloadIsActivityButDefaultDoesNotDownload(t *testing.T) {
	t.Parallel()
	driver := &optionalFeatureDriver{started: make(chan struct{})}
	root := t.TempDir()
	activity := runtimeactivity.New()
	mux := http.NewServeMux()
	var manager *runtimefeature.Manager
	close := configureRuntimeFeatureHandler(t.Context(), mux, "owner", 7, activity, root, func(ctx context.Context, path string) (*runtimefeature.Manager, error) {
		var err error
		manager, err = runtimefeature.Open(ctx, path, driver)
		return manager, err
	})
	defer close()
	if active, _, err := activity.Snapshot(); err != nil || active {
		t.Fatal("default feature reports activity")
	}
	if _, err := manager.Apply(contract.Command{Action: "enable", OperationID: "one", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-driver.started:
	case <-time.After(3 * time.Second):
		t.Fatal("download not started")
	}
	if active, _, err := activity.Snapshot(); err != nil || !active {
		t.Fatal("download activity missing")
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, featureRequest())
	if w.Code != 200 {
		t.Fatal("feature route not wired")
	}
}
