package e2bclient_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
)

func TestKeepAliveRenewerPeriodicRefreshAndCleanStop(t *testing.T) {
	t.Parallel()

	var renewals atomic.Int32
	renewed := make(chan struct{}, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/sandboxes/sb-ka/timeout" {
			renewals.Add(1)
			select {
			case renewed <- struct{}{}:
			default:
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.URL.Path == "/sandboxes/sb-fail/timeout" {
			writeJSON(t, w, http.StatusNotFound, map[string]string{"message": "gone"})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	client, err := e2bclient.NewClient(e2bclient.Config{APIURL: srv.URL})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	if _, err := client.StartKeepAlive(t.Context(), "", 10*time.Millisecond, time.Second, nil); !errors.Is(err, e2bclient.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for empty sandboxID, got %v", err)
	}
	if _, err := client.StartKeepAlive(t.Context(), "sb-ka", time.Second, 500*time.Millisecond, nil); !errors.Is(err, e2bclient.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument when ttl <= interval, got %v", err)
	}

	renewer, err := client.StartKeepAlive(t.Context(), "sb-ka", 15*time.Millisecond, 60*time.Second, nil)
	if err != nil {
		t.Fatalf("StartKeepAlive: %v", err)
	}
	for range 2 {
		select {
		case <-renewed:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for keepalive renewal")
		}
	}
	renewer.Stop()
	// Calling Stop twice must be safe and idempotent.
	renewer.Stop()

	countAtStop := renewals.Load()
	if countAtStop < 2 {
		t.Fatalf("expected at least 2 renewals, got %d", countAtStop)
	}
	time.Sleep(40 * time.Millisecond)
	if renewals.Load() != countAtStop {
		t.Fatalf("renewals continued after Stop: before=%d after=%d", countAtStop, renewals.Load())
	}

	errCh := make(chan error, 4)
	errRenewer, err := client.StartKeepAlive(t.Context(), "sb-fail", 15*time.Millisecond, 60*time.Second, func(e error) {
		select {
		case errCh <- e:
		default:
		}
	})
	if err != nil {
		t.Fatalf("StartKeepAlive error probe: %v", err)
	}
	defer errRenewer.Stop()

	select {
	case gotErr := <-errCh:
		if !errors.Is(gotErr, e2bclient.ErrNotFound) {
			t.Fatalf("expected ErrNotFound callback, got %v", gotErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for KeepAlive onError callback")
	}
}
