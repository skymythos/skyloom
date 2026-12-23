package lifecycle

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

type stubTouchActivity struct {
	touches atomic.Int64
}

func (s *stubTouchActivity) Touch() {
	s.touches.Add(1)
}

func TestPostRestoreAuthAndValidation(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "creds")
	activity := &stubTouchActivity{}
	handler := NewPostRestoreHandler(PostRestoreConfig{
		OwnerID:       "user-a",
		Generation:    7,
		CredentialDir: dir,
		Activity:      activity,
	})

	// Method not allowed.
	req := httptest.NewRequest(http.MethodGet, PostRestorePath, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d, want 405", rec.Code)
	}

	// Auth failure cases -> 403.
	authCases := []struct {
		name string
		user string
		gen  string
	}{
		{"wrong user", "user-b", "7"},
		{"missing user", "", "7"},
		{"wrong generation", "user-a", "6"},
		{"invalid generation", "user-a", "abc"},
		{"missing generation", "user-a", ""},
	}
	for _, tc := range authCases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, PostRestorePath, bytes.NewBufferString(`{"restoreEpoch":1}`))
			if tc.user != "" {
				r.Header.Set("X-Forwarded-User", tc.user)
			}
			if tc.gen != "" {
				r.Header.Set("X-Fusion-Runtime-Generation", tc.gen)
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403", w.Code)
			}
		})
	}

	// Bad payload cases -> 400.
	badPayloads := []struct {
		name string
		body string
	}{
		{"empty body", ""},
		{"invalid json", "{bad"},
		{"trailing json", `{"restoreEpoch":1}{"restoreEpoch":2}`},
		{"unknown field", `{"restoreEpoch":1,"extra":true}`},
		{"zero epoch", `{"restoreEpoch":0,"credentials":{"FOO":"bar"}}`},
		{"invalid credential key", `{"restoreEpoch":1,"credentials":{"../bad":"val"}}`},
		{"lowercase credential key", `{"restoreEpoch":1,"credentials":{"lower":"val"}}`},
	}
	for _, tc := range badPayloads {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, PostRestorePath, bytes.NewBufferString(tc.body))
			r.Header.Set("X-Forwarded-User", "user-a")
			r.Header.Set("X-Fusion-Runtime-Generation", "7")
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body=%s)", w.Code, w.Body.String())
			}
		})
	}
	if activity.touches.Load() != 0 {
		t.Fatalf("unexpected activity touches: %d", activity.touches.Load())
	}
}

func TestPostRestoreIdempotencyConflictAndTransportCleanup(t *testing.T) {
	t.Parallel()
	// Start an HTTP keep-alive backend to verify CloseIdleConnections closes idle conns.
	var closedCount atomic.Int64
	backend := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	backend.Config.ConnState = func(_ netConn, state http.ConnState) {
		if state == http.StateClosed {
			closedCount.Add(1)
		}
	}
	backend.Start()
	defer backend.Close()

	regTransport := &http.Transport{}
	client := &http.Client{Transport: regTransport}
	resp, err := client.Get(backend.URL)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	dir := filepath.Join(t.TempDir(), "creds")
	activity := &stubTouchActivity{}
	clock := time.Date(2026, 11, 25, 12, 0, 0, 123456789, time.UTC)
	handler := NewPostRestoreHandler(PostRestoreConfig{
		OwnerID:       "user-a",
		Generation:    5,
		CredentialDir: dir,
		Activity:      activity,
		Transports:    []*http.Transport{regTransport},
		Now: func() time.Time {
			return clock
		},
	})

	doPost := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, PostRestorePath, bytes.NewBufferString(body))
		r.Header.Set("X-Forwarded-User", "user-a")
		r.Header.Set("X-Fusion-Runtime-Generation", "5")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}

	// Epoch 2 succeeds, writes credentials, closes idle connections, touches activity.
	w := doPost(`{"restoreEpoch":2,"credentials":{"API_KEY":"secret-v2"}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("epoch 2 status = %d: %s", w.Code, w.Body.String())
	}
	var got PostRestoreResponse
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Status != "ok" || got.RestoreEpoch != 2 || got.RestoredAt != clock.Format(time.RFC3339Nano) {
		t.Fatalf("unexpected response: %+v", got)
	}
	data, err := os.ReadFile(filepath.Join(dir, "API_KEY"))
	if err != nil || string(data) != "secret-v2" {
		t.Fatalf("credential read = %q, %v", string(data), err)
	}
	if activity.touches.Load() != 1 {
		t.Fatalf("touches = %d, want 1", activity.touches.Load())
	}
	// Wait briefly for backend ConnState StateClosed callback.
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	for closedCount.Load() == 0 {
		select {
		case <-deadline.C:
			t.Fatal("expected registered transport idle connection to be closed")
		case <-ticker.C:
		}
	}

	// Duplicate epoch 2 -> idempotent 200 OK with same RestoredAt and no extra Touch.
	clock = clock.Add(5 * time.Minute)
	wDup := doPost(`{"restoreEpoch":2,"credentials":{"API_KEY":"secret-v2"}}`)
	if wDup.Code != http.StatusOK {
		t.Fatalf("duplicate epoch 2 status = %d", wDup.Code)
	}
	var dupResp PostRestoreResponse
	if err := json.Unmarshal(wDup.Body.Bytes(), &dupResp); err != nil {
		t.Fatal(err)
	}
	if dupResp.RestoredAt != got.RestoredAt || activity.touches.Load() != 1 {
		t.Fatalf("duplicate response not idempotent: %+v, touches=%d", dupResp, activity.touches.Load())
	}

	// Smaller epoch 1 -> 409 Conflict.
	wConflict := doPost(`{"restoreEpoch":1,"credentials":{"API_KEY":"stale"}}`)
	if wConflict.Code != http.StatusConflict {
		t.Fatalf("stale epoch status = %d, want 409", wConflict.Code)
	}
	data, _ = os.ReadFile(filepath.Join(dir, "API_KEY"))
	if string(data) != "secret-v2" {
		t.Fatalf("stale epoch modified credential: %q", string(data))
	}

	// Higher epoch 3 -> 200 OK, updates credential and touches activity.
	w3 := doPost(`{"restoreEpoch":3,"credentials":{"API_KEY":"secret-v3"}}`)
	if w3.Code != http.StatusOK {
		t.Fatalf("epoch 3 status = %d", w3.Code)
	}
	data, _ = os.ReadFile(filepath.Join(dir, "API_KEY"))
	if string(data) != "secret-v3" || activity.touches.Load() != 2 {
		t.Fatalf("epoch 3 state mismatch: data=%q touches=%d", string(data), activity.touches.Load())
	}
}
