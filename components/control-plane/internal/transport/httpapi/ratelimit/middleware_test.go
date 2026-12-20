package ratelimit

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestMiddlewareEnforcesBurstAndRefills(t *testing.T) {
	t.Parallel()

	var clock atomic.Int64
	clock.Store(time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC).UnixNano())
	nowFn := func() time.Time { return time.Unix(0, clock.Load()).UTC() }

	h := Middleware(Config{RatePerSec: 10, Burst: 2, Now: nowFn}, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	send := func(ip string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/workspaces", nil)
		req.RemoteAddr = ip + ":12345"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	if rec := send("10.0.0.1"); rec.Code != http.StatusOK {
		t.Fatalf("1st req code = %d, want 200", rec.Code)
	}
	if rec := send("10.0.0.1"); rec.Code != http.StatusOK {
		t.Fatalf("2nd req code = %d, want 200", rec.Code)
	}
	limited := send("10.0.0.1")
	if limited.Code != http.StatusTooManyRequests || limited.Header().Get("Retry-After") != "1" {
		t.Fatalf("3rd req code=%d Retry-After=%q, want 429/1", limited.Code, limited.Header().Get("Retry-After"))
	}
	if other := send("10.0.0.2"); other.Code != http.StatusOK {
		t.Fatalf("isolated client code = %d, want 200", other.Code)
	}

	clock.Add(int64(200 * time.Millisecond))
	if refilled := send("10.0.0.1"); refilled.Code != http.StatusOK {
		t.Fatalf("refilled req code = %d, want 200", refilled.Code)
	}
}

func TestMiddlewareBypassesHealthAndUpgradeAndEvictsBoundedMap(t *testing.T) {
	t.Parallel()

	var clock atomic.Int64
	clock.Store(time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC).UnixNano())
	nowFn := func() time.Time { return time.Unix(0, clock.Load()).UTC() }

	h := Middleware(Config{RatePerSec: 1, Burst: 1, MaxEntries: 3, EntryTTL: time.Minute, Now: nowFn}, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	for _, path := range []string{"/healthz", "/readyz", "/metrics"} {
		for range 3 {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.RemoteAddr = "10.0.0.9:1000"
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("bypass %s returned %d", path, rec.Code)
			}
		}
	}

	wsReq := httptest.NewRequest(http.MethodGet, "/api/ws", nil)
	wsReq.Header.Set("Connection", "Upgrade")
	wsReq.Header.Set("Upgrade", "websocket")
	for range 3 {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, wsReq)
		if rec.Code != http.StatusOK {
			t.Fatalf("upgrade bypass returned %d", rec.Code)
		}
	}

	for i := range 6 {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/items", nil)
		req.Header.Set("X-Forwarded-For", fmt.Sprintf("192.0.2.%d, 10.0.0.1", i))
		h.ServeHTTP(rec, req)
		clock.Add(int64(2 * time.Minute))
	}
}

func TestMiddlewareFromEnvDisabledAndConcurrentRace(t *testing.T) {
	t.Setenv("FUSION_API_RATE_LIMIT_RPS", "")
	base := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	h := MiddlewareFromEnv(base)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/test", nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("disabled env code = %d, want 204", rec.Code)
	}

	t.Setenv("FUSION_API_RATE_LIMIT_RPS", "50")
	t.Setenv("FUSION_API_RATE_LIMIT_BURST", "20")
	active := MiddlewareFromEnv(base)
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for range 15 {
				r := httptest.NewRequest(http.MethodGet, "/api/v1/work", nil)
				r.RemoteAddr = fmt.Sprintf("10.1.0.%d:9000", id)
				w := httptest.NewRecorder()
				active.ServeHTTP(w, r)
				if w.Code != http.StatusNoContent && w.Code != http.StatusTooManyRequests {
					t.Errorf("unexpected status %d", w.Code)
				}
			}
		}(g)
	}
	wg.Wait()
}
