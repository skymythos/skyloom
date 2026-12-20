package e2bpool_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
)

func TestSandboxRoundTripperRoutesWithoutPodIPAndBlocksEnvdControlPort(t *testing.T) {
	t.Parallel()

	var seenHost string
	var seenPath string
	dataProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenHost = r.Host
		seenPath = r.URL.Path
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("proxied-via-e2b"))
	}))
	defer dataProxy.Close()
	proxyURL, _ := url.Parse(dataProxy.URL)

	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "c-dev",
		ClientConfig: e2bclient.Config{
			APIURL:        dataProxy.URL,
			SandboxDomain: "e2b.local",
			DataProxyAddr: proxyURL.Host,
			DataScheme:    "http",
		},
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}

	rt := e2bpool.NewSandboxRoundTripper(pool, false)
	httpClient := &http.Client{Transport: rt}

	// Control port 49983 must be blocked when AllowControlPort=false.
	ctrlURL := e2bpool.BuildSandboxPortURL("c-dev", "sb-42", 49983, "/files")
	ctrlResp, err := httpClient.Get(ctrlURL)
	if ctrlResp != nil {
		_ = ctrlResp.Body.Close()
	}
	if !errors.Is(err, e2bpool.ErrControlPortForbidden) {
		t.Fatalf("expected ErrControlPortForbidden for envd:49983, got %v", err)
	}

	// Ordinary app port routes cleanly through E2B data proxy without needing any PodIP!
	appURL := e2bpool.BuildSandboxPortURL("c-dev", "sb-42", 8081, "/internal/v1/runtime-activity")
	resp, err := httpClient.Get(appURL)
	if err != nil {
		t.Fatalf("RoundTrip app port: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || string(body) != "proxied-via-e2b" || seenPath != "/internal/v1/runtime-activity" || seenHost == "" {
		t.Fatalf("unexpected response status=%d body=%q host=%q path=%q", resp.StatusCode, string(body), seenHost, seenPath)
	}
}
