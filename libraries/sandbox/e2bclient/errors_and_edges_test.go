package e2bclient_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
)

func TestDataProxyAddrAndGatewayHeaders(t *testing.T) {
	t.Parallel()

	var gotHost, gotSandboxID, gotPort, gotToken string
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHost = r.Host
		gotSandboxID = r.Header.Get("e2b-sandbox-id")
		gotPort = r.Header.Get("e2b-sandbox-port")
		gotToken = r.Header.Get("e2b-traffic-access-token")
		_, _ = w.Write([]byte("proxied-bytes"))
	}))
	defer proxySrv.Close()

	proxyAddr := strings.TrimPrefix(proxySrv.URL, "http://")
	client, err := e2bclient.NewClient(e2bclient.Config{
		APIURL:        "https://control.e2b.invalid",
		SandboxDomain: "nonexistent.e2b.local",
		DataScheme:    "http",
		DataProxyAddr: proxyAddr,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	data, err := client.ReadFile(t.Context(), e2bclient.EnvdTarget{
		SandboxID:          "sbx-proxy",
		TrafficAccessToken: "trf-123",
	}, "/workspace/README.md", "user")
	if err != nil {
		t.Fatalf("ReadFile via DataProxyAddr: %v", err)
	}
	if string(data) != "proxied-bytes" {
		t.Fatalf("unexpected body: %q", string(data))
	}
	if gotHost != "49983-sbx-proxy.nonexistent.e2b.local" || gotSandboxID != "sbx-proxy" || gotPort != "49983" || gotToken != "trf-123" {
		t.Fatalf("unexpected gateway headers: host=%q id=%q port=%q token=%q", gotHost, gotSandboxID, gotPort, gotToken)
	}
}

func TestAPIErrorFormattingAndStatusClassification(t *testing.T) {
	t.Parallel()

	statuses := []struct {
		path string
		code int
		want error
	}{
		{path: "/sandboxes/bad", code: http.StatusBadRequest, want: e2bclient.ErrInvalidArgument},
		{path: "/sandboxes/unauth", code: http.StatusUnauthorized, want: e2bclient.ErrUnauthorized},
		{path: "/sandboxes/conflict", code: http.StatusConflict, want: e2bclient.ErrConflict},
		{path: "/sandboxes/notfound", code: http.StatusNotFound, want: e2bclient.ErrNotFound},
		{path: "/sandboxes/servererr", code: http.StatusInternalServerError, want: nil},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, tc := range statuses {
			if r.URL.Path == tc.path {
				writeJSON(t, w, tc.code, map[string]string{"code": "err_code", "message": "failed op"})
				return
			}
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	client, err := e2bclient.NewClient(e2bclient.Config{APIURL: srv.URL})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	for _, tc := range statuses {
		id := strings.TrimPrefix(tc.path, "/sandboxes/")
		_, err := client.Get(t.Context(), id)
		if err == nil {
			t.Fatalf("expected error for %s", tc.path)
		}
		if tc.want != nil && !errors.Is(err, tc.want) {
			t.Fatalf("%s: expected %v, got %v", tc.path, tc.want, err)
		}
		var apiErr *e2bclient.APIError
		if !errors.As(err, &apiErr) || apiErr.StatusCode != tc.code || !strings.Contains(apiErr.Error(), "failed op") {
			t.Fatalf("%s: unexpected APIError %+v", tc.path, err)
		}
	}

	// Verify APIError.Error without Message branch as well.
	emptyMsg := (&e2bclient.APIError{Op: "Ping", StatusCode: 502, Code: "bad_gateway"}).Error()
	if !strings.Contains(emptyMsg, "status=502") {
		t.Fatalf("unexpected empty-message format: %q", emptyMsg)
	}
}

func TestConnectCodesAndEnvdURLResolution(t *testing.T) {
	t.Parallel()

	codes := []struct {
		code string
		want error
	}{
		{code: "invalid_argument", want: e2bclient.ErrInvalidArgument},
		{code: "unauthenticated", want: e2bclient.ErrUnauthorized},
		{code: "already_exists", want: e2bclient.ErrConflict},
		{code: "resource_exhausted", want: e2bclient.ErrRateLimited},
	}

	for _, tc := range codes {
		t.Run(tc.code, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				writeProcessFrames(t, w, nil, tc.code)
			}))
			defer srv.Close()

			client, err := e2bclient.NewClient(e2bclient.Config{APIURL: srv.URL})
			if err != nil {
				t.Fatalf("NewClient: %v", err)
			}
			stream, err := client.ConnectProcess(t.Context(), e2bclient.EnvdTarget{DirectURL: srv.URL}, e2bclient.ProcessSelector{Tag: "x"})
			if err != nil {
				t.Fatalf("ConnectProcess: %v", err)
			}
			defer stream.Close()
			if err := stream.Wait(); !errors.Is(err, tc.want) {
				t.Fatalf("expected %v for code %s, got %v", tc.want, tc.code, err)
			}
		})
	}

	// Verify derived subdomain URL construction (<port>-<sandboxID>.<domain>).
	var hitHost string
	client, err := e2bclient.NewClient(e2bclient.Config{
		APIURL:        "https://api.example.com",
		SandboxDomain: "e2b.internal",
		Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
			hitHost = r.URL.Host
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       http.NoBody,
				Header:     make(http.Header),
			}, nil
		}),
	})
	if err != nil {
		t.Fatalf("NewClient custom transport: %v", err)
	}
	if _, err := client.ReadFile(t.Context(), e2bclient.EnvdTarget{SandboxID: "sbx9", TrafficAccessToken: "ttok"}, "/etc/hosts", ""); err != nil {
		t.Fatalf("ReadFile custom transport: %v", err)
	}
	if hitHost != "49983-sbx9.e2b.internal" {
		t.Fatalf("expected derived envd host 49983-sbx9.e2b.internal, got %q", hitHost)
	}
}

func TestCapabilitiesAndValidationEdgeCases(t *testing.T) {
	t.Parallel()

	caps := e2bclient.Capabilities{SupportsPauseResume: false, SupportsTemplateBuildV2: false, IsolationRuntime: "kata"}
	client, err := e2bclient.NewClient(e2bclient.Config{APIURL: "https://api.example.com", Capabilities: caps})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if client.Capabilities() != caps {
		t.Fatalf("Capabilities mismatch: %+v", client.Capabilities())
	}
	if _, err := client.RequestTemplateBuild(t.Context(), e2bclient.TemplateBuildRequest{FromImage: "img"}); !errors.Is(err, e2bclient.ErrUnsupportedCapability) {
		t.Fatalf("expected ErrUnsupportedCapability on v2 build, got %v", err)
	}
	if err := client.StartTemplateBuild(t.Context(), e2bclient.TemplateBuildTicket{TemplateID: "t", BuildID: "b"}, e2bclient.StartTemplateBuildRequest{FromImage: "img"}); !errors.Is(err, e2bclient.ErrUnsupportedCapability) {
		t.Fatalf("expected ErrUnsupportedCapability on StartTemplateBuild, got %v", err)
	}
	if _, err := client.GetTemplateBuildStatus(t.Context(), e2bclient.TemplateBuildTicket{}); !errors.Is(err, e2bclient.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for empty ticket, got %v", err)
	}
	if _, err := client.StartProcess(t.Context(), e2bclient.EnvdTarget{}, e2bclient.StartProcessRequest{}); !errors.Is(err, e2bclient.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for empty process cmd, got %v", err)
	}
	if err := client.SendProcessInput(t.Context(), e2bclient.EnvdTarget{}, e2bclient.ProcessSelector{}, []byte("x")); !errors.Is(err, e2bclient.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for empty selector in SendProcessInput, got %v", err)
	}
	if err := client.SendProcessSignal(t.Context(), e2bclient.EnvdTarget{}, e2bclient.ProcessSelector{}, e2bclient.SignalSIGTERM); !errors.Is(err, e2bclient.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for empty selector in SendProcessSignal, got %v", err)
	}
	if _, err := client.Connect(t.Context(), "", time.Second); !errors.Is(err, e2bclient.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for empty sandboxID in Connect, got %v", err)
	}
	if err := client.SetTimeout(t.Context(), "sb", 0); !errors.Is(err, e2bclient.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for zero timeout in SetTimeout, got %v", err)
	}
	if err := client.Delete(t.Context(), ""); !errors.Is(err, e2bclient.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for empty sandboxID in Delete, got %v", err)
	}
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}
