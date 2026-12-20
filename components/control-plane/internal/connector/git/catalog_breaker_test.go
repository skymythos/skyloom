package gitconnector

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/resilience"
)

func TestWithCircuitBreakerTripsOnUpstream5xxAndRecovers(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	var failUpstream atomic.Bool
	failUpstream.Store(true)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		if failUpstream.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	var clock atomic.Int64
	clock.Store(time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC).UnixNano())
	client := WithCircuitBreaker(resilience.BreakerConfig{
		FailureThreshold:  2,
		ResetTimeout:      15 * time.Second,
		HalfOpenMaxProbes: 1,
		Now:               func() time.Time { return time.Unix(0, clock.Load()).UTC() },
	}, srv.Client())

	doReq := func() (*http.Response, error) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/repos", nil)
		if err != nil {
			t.Fatal(err)
		}
		return client.Do(req)
	}

	for range 2 {
		resp, err := doReq()
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		if err == nil || errors.Is(err, resilience.ErrCircuitOpen) {
			t.Fatalf("expected upstream 503 error before trip, got resp=%v err=%v", resp, err)
		}
	}

	if openResp, err := doReq(); !errors.Is(err, resilience.ErrCircuitOpen) {
		if openResp != nil && openResp.Body != nil {
			_ = openResp.Body.Close()
		}
		t.Fatalf("expected ErrCircuitOpen after threshold, got %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected circuit open to skip upstream call, calls=%d", calls.Load())
	}

	failUpstream.Store(false)
	clock.Add(int64(20 * time.Second))

	resp, err := doReq()
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("expected half-open recovery 200, got resp=%v err=%v", resp, err)
	}
	_ = resp.Body.Close()

	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			r, rErr := doReq()
			if rErr == nil && r != nil {
				_ = r.Body.Close()
			}
		})
	}
	wg.Wait()
}

func TestNoRedirectHTTPClientPreservesBreakerAndBlocksRedirects(t *testing.T) {
	t.Parallel()

	var targetHits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		targetHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	var redirectorCalls atomic.Int32
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := redirectorCalls.Add(1)
		if n <= 2 {
			http.Redirect(w, r, target.URL, http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer redirector.Close()

	if _, ok := noRedirectHTTPClient(nil); ok {
		t.Fatal("expected nil HTTPClient to be rejected")
	}
	if _, ok := noRedirectHTTPClient((*breakerHTTPClient)(nil)); ok {
		t.Fatal("expected nil breakerHTTPClient to be rejected")
	}

	wrapped := WithCircuitBreaker(resilience.BreakerConfig{FailureThreshold: 2, ResetTimeout: time.Minute}, redirector.Client())
	noRedirect, ok := noRedirectHTTPClient(wrapped)
	if !ok {
		t.Fatal("expected breakerHTTPClient to unwrap cleanly")
	}

	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, redirector.URL+"/oauth", nil)
			if err != nil {
				t.Error(err)
				return
			}
			resp, err := noRedirect.Do(req)
			if err != nil {
				t.Errorf("unexpected error on 302: %v", err)
				return
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != http.StatusFound {
				t.Errorf("expected 302 without redirect follow, got %d", resp.StatusCode)
			}
		})
	}
	wg.Wait()

	if targetHits.Load() != 0 {
		t.Fatalf("redirect target should never be hit, hits=%d", targetHits.Load())
	}

	// Verify breaker state is shared with the parent breakerHTTPClient.
	for range 2 {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, redirector.URL+"/fail", nil)
		resp, _ := noRedirect.Do(req)
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
	}
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, redirector.URL+"/open", nil)
	if resp, err := wrapped.Do(req); !errors.Is(err, resilience.ErrCircuitOpen) {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		t.Fatalf("expected shared breaker to be open, got err=%v", err)
	}
}
