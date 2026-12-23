package developmentenvironment

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	contract "github.com/SkyMythos-ai/fusion-harness/libraries/platform/developmentmetrics"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestMetricsTargetsOwnedRuntimeFiltersWindowAndPreservesStoppedDiskCache(t *testing.T) {
	now := time.Date(2026, 12, 3, 0, 30, 0, 0, time.UTC)
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true, PodIP: "10.0.0.8", ObservedGeneration: 4}}
	service := newPersonalService(t, repository, provider, &now)
	owner := identity.Principal{SubjectID: "user-a"}
	created, err := service.Create(t.Context(), owner, CreateRequest{Name: "workspace"})
	if err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	var runtimeStatus atomic.Int32
	runtimeStatus.Store(http.StatusOK)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != contract.InternalPath || r.Header.Get("X-Forwarded-User") != owner.SubjectID || r.Header.Get("X-Fusion-Runtime-Generation") != "4" {
			t.Errorf("unexpected runtime request: %s user=%s gen=%s", r.URL.Path, r.Header.Get("X-Forwarded-User"), r.Header.Get("X-Fusion-Runtime-Generation"))
		}
		if code := int(runtimeStatus.Load()); code != http.StatusOK {
			w.WriteHeader(code)
			return
		}
		snap := contract.RuntimeSnapshot{
			SampledAt:        now,
			StorageUsedBytes: 3 * gibBytes,
			Points: []contract.RuntimePoint{
				{Timestamp: now.Add(-30 * time.Minute), CPUUsedMillis: 100, MemoryUsedBytes: 256 * mibBytes},
				{Timestamp: now.Add(-5 * time.Minute), CPUUsedMillis: 500, MemoryUsedBytes: 1024 * mibBytes},
			},
		}
		_ = json.NewEncoder(w).Encode(snap)
	}))
	defer server.Close()
	target, _ := url.Parse(server.URL)
	service.artifactInstallationClient = &http.Client{Transport: artifactRoundTripper(func(r *http.Request) (*http.Response, error) {
		r.URL.Scheme, r.URL.Host = target.Scheme, target.Host
		return http.DefaultTransport.RoundTrip(r)
	})}

	if _, err := service.Metrics(t.Context(), owner, "", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty id err = %v, want ErrInvalid", err)
	}
	if _, err := service.Metrics(t.Context(), owner, created.ID, "24h"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid window err = %v, want ErrInvalid", err)
	}
	if _, err := service.Metrics(t.Context(), identity.Principal{SubjectID: "other"}, created.ID, "15m"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign user err = %v, want ErrNotFound", err)
	}
	if calls.Load() != 0 {
		t.Fatalf("invalid/foreign queries hit runtime %d times", calls.Load())
	}

	got15m, err := service.Metrics(t.Context(), owner, created.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if got15m.State != contract.StateRunning || got15m.Window != contract.Window15m || len(got15m.Points) != 1 || got15m.StorageUsedBytes != 3*gibBytes {
		t.Fatalf("unexpected 15m metrics: %+v", got15m)
	}

	got1h, err := service.Metrics(t.Context(), owner, created.ID, contract.Window1h)
	if err != nil {
		t.Fatal(err)
	}
	if got1h.Window != contract.Window1h || len(got1h.Points) != 2 {
		t.Fatalf("unexpected 1h metrics: %+v", got1h)
	}

	// 旧镜像返回 404 时应降级为 unsupported 而非抛 503 错误。
	runtimeStatus.Store(http.StatusNotFound)
	unsupported, err := service.Metrics(t.Context(), owner, created.ID, "15m")
	if err != nil || unsupported.State != contract.StateUnsupported {
		t.Fatalf("unsupported metrics = %+v err=%v", unsupported, err)
	}

	// 停止后不再请求运行时且保留磁盘快照。
	callsBeforeStop := calls.Load()
	if _, err := service.Stop(t.Context(), owner, created.ID); err != nil {
		t.Fatal(err)
	}
	stopped, err := service.Metrics(t.Context(), owner, created.ID, "15m")
	if err != nil {
		t.Fatal(err)
	}
	if stopped.State != contract.StateStopped || len(stopped.Points) != 0 || stopped.StorageUsedBytes != 3*gibBytes || calls.Load() != callsBeforeStop {
		t.Fatalf("stopped metrics = %+v calls=%d/%d", stopped, calls.Load(), callsBeforeStop)
	}
}
