package e2bclient_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
)

func TestLifecycleOperationsAndMetadataDeduplication(t *testing.T) {
	t.Parallel()

	var createCalls atomic.Int32
	var deleteCalls atomic.Int32
	var connectCalls atomic.Int32
	var timeoutSeconds atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != "api-secret" {
			writeJSON(t, w, http.StatusUnauthorized, map[string]string{"message": "missing key"})
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/sandboxes":
			// Simulate backend returning both an older stale incarnation and a healthy target incarnation.
			items := []e2bclient.SandboxInfo{
				{
					SandboxID: "sb-old",
					State:     e2bclient.StateRunning,
					Metadata: map[string]string{
						"fusion.installation_id": "inst-1",
						"fusion.run_id":          "run-1",
						"fusion.incarnation":     "1",
					},
				},
				{
					SandboxID: "sb-cur",
					State:     e2bclient.StatePaused,
					Metadata: map[string]string{
						"fusion.installation_id": "inst-1",
						"fusion.run_id":          "run-1",
						"fusion.incarnation":     "2",
					},
				},
			}
			writeJSON(t, w, http.StatusOK, items)
		case r.Method == http.MethodDelete && r.URL.Path == "/sandboxes/sb-old":
			deleteCalls.Add(1)
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes/sb-cur/connect":
			connectCalls.Add(1)
			writeJSON(t, w, http.StatusOK, e2bclient.Sandbox{
				SandboxID:          "sb-cur",
				TemplateID:         "tpl-task",
				EnvdAccessToken:    "envd-tok",
				TrafficAccessToken: "traffic-tok",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			createCalls.Add(1)
			writeJSON(t, w, http.StatusCreated, e2bclient.Sandbox{
				SandboxID:       "sb-new",
				TemplateID:      "tpl-task",
				EnvdAccessToken: "new-envd-tok",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes/sb-cur/timeout":
			var body struct {
				Timeout int `json:"timeout"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode timeout body: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			timeoutSeconds.Store(int32(body.Timeout))
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes/sb-cur/pause":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/sandboxes/sb-cur":
			writeJSON(t, w, http.StatusOK, e2bclient.SandboxInfo{
				SandboxID:  "sb-cur",
				TemplateID: "tpl-task",
				State:      e2bclient.StatePaused,
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/sandboxes/sb-missing":
			writeJSON(t, w, http.StatusNotFound, map[string]string{"message": "not found"})
		default:
			writeJSON(t, w, http.StatusNotFound, map[string]string{"message": "unexpected route"})
		}
	}))
	defer srv.Close()

	client, err := e2bclient.NewClient(e2bclient.Config{
		APIURL:        srv.URL,
		APIKey:        "api-secret",
		SandboxDomain: "sandbox.internal",
		Capabilities:  e2bclient.Capabilities{SupportsPauseResume: true, IsolationRuntime: "firecracker"},
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	// EnsureSandbox should clean up incarnation 1 and reuse incarnation 2.
	key := e2bclient.IdempotencyKey{InstallationID: "inst-1", RunID: "run-1", SandboxIncarnation: 2}
	sb, reused, err := client.EnsureSandbox(t.Context(), key, e2bclient.CreateRequest{TemplateID: "tpl-task"})
	if err != nil {
		t.Fatalf("EnsureSandbox reuse: %v", err)
	}
	if !reused || sb.SandboxID != "sb-cur" || sb.Domain != "sandbox.internal" {
		t.Fatalf("unexpected reused sandbox: reused=%v sb=%+v", reused, sb)
	}
	if deleteCalls.Load() != 1 || connectCalls.Load() != 1 || createCalls.Load() != 0 {
		t.Fatalf("unexpected call counts: delete=%d connect=%d create=%d", deleteCalls.Load(), connectCalls.Load(), createCalls.Load())
	}

	// Redacted copy must strip tokens while preserving IDs and metadata.
	redacted := sb.Redacted()
	if redacted.EnvdAccessToken != "" || redacted.TrafficAccessToken != "" || redacted.SandboxID != "sb-cur" {
		t.Fatalf("Redacted did not strip tokens properly: %+v", redacted)
	}

	if err := client.SetTimeout(t.Context(), "sb-cur", 180*time.Second); err != nil {
		t.Fatalf("SetTimeout: %v", err)
	}
	if timeoutSeconds.Load() != 180 {
		t.Fatalf("expected timeout 180, got %d", timeoutSeconds.Load())
	}
	if err := client.Pause(t.Context(), "sb-cur"); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	info, err := client.Get(t.Context(), "sb-cur")
	if err != nil || info.State != e2bclient.StatePaused {
		t.Fatalf("Get: info=%+v err=%v", info, err)
	}
	if err := client.DeleteIgnoreNotFound(t.Context(), "sb-missing"); err != nil {
		t.Fatalf("DeleteIgnoreNotFound: %v", err)
	}

	// EnsureSandbox with new incarnation 3 cleans up stale entries and creates fresh instance.
	fresh, reusedFresh, err := client.EnsureSandbox(
		t.Context(),
		e2bclient.IdempotencyKey{InstallationID: "inst-1", RunID: "run-1", SandboxIncarnation: 3},
		e2bclient.CreateRequest{TemplateID: "tpl-task"},
	)
	if err != nil || reusedFresh || fresh.SandboxID != "sb-new" || fresh.Metadata["fusion.incarnation"] != "3" {
		t.Fatalf("EnsureSandbox create fresh failed: fresh=%+v reused=%v err=%v", fresh, reusedFresh, err)
	}
}

func TestPauseCapabilityCheckAndControlTimeoutIsolation(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sandboxes/slow":
			select {
			case <-time.After(2500 * time.Millisecond):
			case <-r.Context().Done():
				return
			}
			writeJSON(t, w, http.StatusOK, e2bclient.SandboxInfo{SandboxID: "slow"})
		case "/sandboxes/err":
			writeJSON(t, w, http.StatusTooManyRequests, map[string]string{"code": "rate_limit", "message": "slow down"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client, err := e2bclient.NewClient(e2bclient.Config{
		APIURL:         srv.URL,
		ControlTimeout: 1000 * time.Millisecond,
		Capabilities:   e2bclient.Capabilities{SupportsPauseResume: false, IsolationRuntime: "gvisor"},
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	if err := client.Pause(t.Context(), "sb-1"); !errors.Is(err, e2bclient.ErrUnsupportedCapability) {
		t.Fatalf("expected ErrUnsupportedCapability, got %v", err)
	}
	if _, err := client.Get(t.Context(), "slow"); err == nil {
		t.Fatalf("expected control timeout error on slow endpoint")
	}
	if _, err := client.Get(t.Context(), "err"); !errors.Is(err, e2bclient.ErrRateLimited) {
		t.Fatalf("expected ErrRateLimited, got %v", err)
	}
	if err := (e2bclient.IdempotencyKey{}).Validate(); !errors.Is(err, e2bclient.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument on empty key, got %v", err)
	}
}

func TestValidationErrors(t *testing.T) {
	t.Parallel()

	if _, err := e2bclient.NewClient(e2bclient.Config{}); !errors.Is(err, e2bclient.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for empty config, got %v", err)
	}
	if _, err := e2bclient.NewClient(e2bclient.Config{APIURL: "https://api.example.com", EnvdPort: 70000}); !errors.Is(err, e2bclient.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for bad port, got %v", err)
	}
	client, err := e2bclient.NewClient(e2bclient.Config{APIURL: "https://api.example.com"})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if _, err := client.Create(t.Context(), e2bclient.CreateRequest{}); !errors.Is(err, e2bclient.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for empty template, got %v", err)
	}
	target := e2bclient.Sandbox{SandboxID: "sb-1", EnvdAccessToken: "secret-tok"}.EnvdTarget("")
	_, err = client.ReadFile(t.Context(), target, "/tmp/x", "")
	if !errors.Is(err, e2bclient.ErrInvalidArgument) || strings.Contains(err.Error(), "secret-tok") {
		t.Fatalf("expected sanitized ErrInvalidArgument when domain missing, got %v", err)
	}
}

func TestListFallsBackToV2SandboxesAndCachesPreference(t *testing.T) {
	t.Parallel()

	var v1Calls, v2Calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/sandboxes":
			v1Calls.Add(1)
			writeJSON(t, w, http.StatusMethodNotAllowed, map[string]string{"message": "Method Not Allowed"})
		case r.Method == http.MethodGet && r.URL.Path == "/v2/sandboxes":
			v2Calls.Add(1)
			writeJSON(t, w, http.StatusOK, []e2bclient.SandboxInfo{{
				SandboxID: "sb-v2-1",
				State:     e2bclient.StateRunning,
				Metadata:  map[string]string{"k": "v"},
			}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client, err := e2bclient.NewClient(e2bclient.Config{APIURL: srv.URL, APIKey: "k"})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	for range 2 {
		items, err := client.List(t.Context(), map[string]string{"k": "v"})
		if err != nil || len(items) != 1 || items[0].SandboxID != "sb-v2-1" {
			t.Fatalf("List = %+v err=%v", items, err)
		}
	}
	if v1Calls.Load() != 1 || v2Calls.Load() != 2 {
		t.Fatalf("expected 1 v1 probe and 2 v2 calls, got v1=%d v2=%d", v1Calls.Load(), v2Calls.Load())
	}
}

func TestListV2FallbackPreservesAuthAndServerErrors(t *testing.T) {
	t.Parallel()

	t.Run("v2 unauthorized is not masked by v1 405", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/sandboxes":
				writeJSON(t, w, http.StatusMethodNotAllowed, map[string]string{"message": "Method Not Allowed"})
			case r.Method == http.MethodGet && r.URL.Path == "/v2/sandboxes":
				writeJSON(t, w, http.StatusUnauthorized, map[string]string{"message": "invalid api key"})
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer srv.Close()

		client, err := e2bclient.NewClient(e2bclient.Config{APIURL: srv.URL, APIKey: "bad-key"})
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}
		_, err = client.List(t.Context(), nil)
		if !errors.Is(err, e2bclient.ErrUnauthorized) {
			t.Fatalf("expected ErrUnauthorized, got %v", err)
		}
		var apiErr *e2bclient.APIError
		if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected APIError status 401, got %v", err)
		}
	})

	t.Run("v2 404 keeps original v1 405 probe error", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/sandboxes":
				writeJSON(t, w, http.StatusMethodNotAllowed, map[string]string{"message": "Method Not Allowed"})
			case r.Method == http.MethodGet && r.URL.Path == "/v2/sandboxes":
				writeJSON(t, w, http.StatusNotFound, map[string]string{"message": "Not Found"})
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer srv.Close()

		client, err := e2bclient.NewClient(e2bclient.Config{APIURL: srv.URL, APIKey: "k"})
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}
		_, err = client.List(t.Context(), nil)
		var apiErr *e2bclient.APIError
		if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("expected original APIError status 405, got %v", err)
		}
	})
}

func writeJSON(t *testing.T, w http.ResponseWriter, status int, v any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		t.Errorf("encode response json: %v", err)
	}
}
