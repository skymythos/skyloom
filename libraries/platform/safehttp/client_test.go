package safehttp

import (
	"errors"
	"net/http"
	"testing"
	"time"
)

type stubRoundTripper struct{}

func (stubRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("unused")
}

func TestNewAndNewStreamingDefaults(t *testing.T) {
	client := New(0)
	if client.Timeout != DefaultTimeout {
		t.Fatalf("Timeout = %v, want %v", client.Timeout, DefaultTimeout)
	}
	tr, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("Transport type = %T, want *http.Transport", client.Transport)
	}
	if tr.TLSHandshakeTimeout != 10*time.Second || tr.ResponseHeaderTimeout != DefaultTimeout || tr.MaxIdleConnsPerHost != 16 {
		t.Fatalf("unexpected transport bounds: %+v", tr)
	}

	fast := New(5 * time.Second)
	if fast.Timeout != 5*time.Second {
		t.Fatalf("fast Timeout = %v, want 5s", fast.Timeout)
	}
	if fastTr := fast.Transport.(*http.Transport); fastTr.ResponseHeaderTimeout != 5*time.Second {
		t.Fatalf("fast ResponseHeaderTimeout = %v, want 5s", fastTr.ResponseHeaderTimeout)
	}

	streaming := NewStreaming()
	if streaming.Timeout != 0 {
		t.Fatalf("streaming Timeout = %v, want 0", streaming.Timeout)
	}
	if streamTr := streaming.Transport.(*http.Transport); streamTr.ResponseHeaderTimeout != DefaultTimeout {
		t.Fatalf("streaming ResponseHeaderTimeout = %v, want %v", streamTr.ResponseHeaderTimeout, DefaultTimeout)
	}
}

func TestCloneWithTimeout(t *testing.T) {
	fromNil := CloneWithTimeout(nil, 15*time.Second, true)
	if fromNil.Timeout != 15*time.Second {
		t.Fatalf("fromNil Timeout = %v, want 15s", fromNil.Timeout)
	}
	if err := fromNil.CheckRedirect(nil, nil); !errors.Is(err, http.ErrUseLastResponse) {
		t.Fatalf("expected ErrUseLastResponse, got %v", err)
	}

	custom := &http.Client{Timeout: 60 * time.Second, Transport: stubRoundTripper{}}
	clamped := CloneWithTimeout(custom, 10*time.Second, false)
	if clamped == custom {
		t.Fatal("CloneWithTimeout must return a distinct copy")
	}
	if clamped.Timeout != 10*time.Second {
		t.Fatalf("clamped Timeout = %v, want 10s", clamped.Timeout)
	}
	if _, ok := clamped.Transport.(stubRoundTripper); !ok {
		t.Fatalf("expected custom Transport preserved, got %T", clamped.Transport)
	}
}

func TestNewDirectAndNewUnix(t *testing.T) {
	direct := NewDirect(5 * time.Second)
	if direct.Timeout != 5*time.Second {
		t.Fatalf("direct Timeout = %v, want 5s", direct.Timeout)
	}
	if err := direct.CheckRedirect(nil, nil); !errors.Is(err, http.ErrUseLastResponse) {
		t.Fatalf("expected ErrUseLastResponse, got %v", err)
	}
	tr, ok := direct.Transport.(*http.Transport)
	if !ok || tr.Proxy != nil {
		t.Fatalf("expected direct transport with nil Proxy, got %#v", direct.Transport)
	}

	unixClient := NewUnix("/tmp/nonexistent-daemon.sock", 3*time.Second)
	if unixClient.Timeout != 3*time.Second {
		t.Fatalf("unix Timeout = %v, want 3s", unixClient.Timeout)
	}
}

func TestNewWithTransportAndStreamingWithTransport(t *testing.T) {
	stub := stubRoundTripper{}
	bounded := NewWithTransport(stub, 7*time.Second, true)
	if bounded.Timeout != 7*time.Second {
		t.Fatalf("bounded Timeout = %v, want 7s", bounded.Timeout)
	}
	if _, ok := bounded.Transport.(stubRoundTripper); !ok {
		t.Fatalf("expected stubRoundTripper, got %T", bounded.Transport)
	}
	if err := bounded.CheckRedirect(nil, nil); !errors.Is(err, http.ErrUseLastResponse) {
		t.Fatalf("expected ErrUseLastResponse, got %v", err)
	}

	fallback := NewWithTransport(nil, 0, false)
	if fallback.Timeout != DefaultTimeout {
		t.Fatalf("fallback Timeout = %v, want %v", fallback.Timeout, DefaultTimeout)
	}
	if _, ok := fallback.Transport.(*http.Transport); !ok {
		t.Fatalf("expected *http.Transport fallback, got %T", fallback.Transport)
	}
	if fallback.CheckRedirect != nil {
		t.Fatal("expected nil CheckRedirect when noRedirect=false")
	}

	streaming := NewStreamingWithTransport(stub)
	if streaming.Timeout != 0 {
		t.Fatalf("streaming Timeout = %v, want 0", streaming.Timeout)
	}
	if _, ok := streaming.Transport.(stubRoundTripper); !ok {
		t.Fatalf("expected stubRoundTripper on streaming, got %T", streaming.Transport)
	}

	streamingFallback := NewStreamingWithTransport(nil)
	if streamingFallback.Timeout != 0 {
		t.Fatalf("streamingFallback Timeout = %v, want 0", streamingFallback.Timeout)
	}
	if _, ok := streamingFallback.Transport.(*http.Transport); !ok {
		t.Fatalf("expected *http.Transport on streamingFallback, got %T", streamingFallback.Transport)
	}
}
