package observability

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
)

func TestStartPprofServerRejectsNonLoopbackByDefault(t *testing.T) {
	t.Parallel()

	_, stop, err := StartPprofServer(t.Context(), "0.0.0.0:0", false)
	defer stop()
	if !errors.Is(err, ErrUnsafePprofAddr) {
		t.Fatalf("expected ErrUnsafePprofAddr for 0.0.0.0, got %v", err)
	}
}

func TestStartPprofServerServesLoopbackAndStopsCleanly(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	addr, stop, err := StartPprofServer(ctx, "127.0.0.1:0", false)
	if err != nil {
		t.Fatalf("StartPprofServer err = %v", err)
	}
	defer stop()

	resp, err := safehttp.New(5 * time.Second).Get("http://" + addr + "/debug/pprof/")
	if err != nil {
		t.Fatalf("GET /debug/pprof/ err = %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := safeio.ReadAllLimit(resp.Body, safeio.DefaultMaxBodyBytes)
	if err != nil || resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "goroutine") {
		t.Fatalf("unexpected pprof response status=%d err=%v", resp.StatusCode, err)
	}

	cancel()
	stop()
}

func TestStartPprofFromEnvDisabledByDefault(t *testing.T) {
	t.Setenv("FUSION_PPROF_ENABLED", "")
	stop, err := StartPprofFromEnv(t.Context())
	if err != nil {
		t.Fatalf("disabled pprof returned error: %v", err)
	}
	stop()
}
