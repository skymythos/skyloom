package developmentenvironment

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestNetworkManagedServiceProberUsesManagedServiceProtocols(t *testing.T) {
	prober := newNetworkManagedServiceProber()

	httpServer := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/healthz" {
			http.NotFound(writer, request)
			return
		}
		writer.WriteHeader(http.StatusOK)
	}))
	defer httpServer.Close()

	websocketServer := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		connection, err := websocket.Accept(writer, request, &websocket.AcceptOptions{Subprotocols: []string{terminalHealthSubprotocol}})
		if err != nil {
			return
		}
		defer connection.CloseNow()
	}))
	defer websocketServer.Close()

	for _, test := range []struct {
		name     string
		protocol string
		address  string
	}{
		{name: "http", protocol: "http", address: httpServer.URL},
		{name: "websocket", protocol: "websocket", address: websocketServer.URL},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := prober.Probe(t.Context(), probeTarget(test.protocol, test.address)); err != nil {
				t.Fatalf("Probe() error = %v", err)
			}
		})
	}
}

func TestWebSocketProbeDoesNotWaitForPeerClose(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		connection, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{terminalHealthSubprotocol}})
		if err != nil {
			return
		}
		defer connection.CloseNow()
		<-release
	}))
	defer server.Close()
	defer close(release)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	started := time.Now()
	err := newNetworkManagedServiceProber().Probe(ctx, probeTarget("websocket", server.URL))
	if err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("probe waited for peer close: %v", elapsed)
	}
}

func TestNetworkManagedServiceProberClassifiesSafeFailures(t *testing.T) {
	prober := newNetworkManagedServiceProber()

	t.Run("connection refused", func(t *testing.T) {
		listener := newProbeListener(t, func(net.Conn) {})
		address := listener.Addr().String()
		if err := listener.Close(); err != nil {
			t.Fatal(err)
		}
		err := prober.Probe(t.Context(), probeTarget("http", address))
		if err != errManagedServiceConnectionRefused || managedServiceProbeCode(err) != "connection_refused" {
			t.Fatalf("Probe() error = %v, code = %q", err, managedServiceProbeCode(err))
		}
	})

	for _, status := range []int{http.StatusForbidden, http.StatusNotFound, http.StatusMethodNotAllowed} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				writer.WriteHeader(status)
			}))
			defer server.Close()
			err := prober.Probe(t.Context(), probeTarget("websocket", server.URL))
			if err != errManagedServiceHealthEndpointUnavailable || managedServiceProbeCode(err) != "health_endpoint_unavailable" {
				t.Fatalf("Probe() error = %v, code = %q", err, managedServiceProbeCode(err))
			}
		})
	}

	t.Run("unsupported protocol", func(t *testing.T) {
		err := prober.Probe(t.Context(), probeTarget("unsupported", "127.0.0.1:1234"))
		if err != errManagedServiceProtocolMismatch || managedServiceProbeCode(err) != "protocol_mismatch" {
			t.Fatalf("Probe() error = %v, code = %q", err, managedServiceProbeCode(err))
		}
	})

	t.Run("timeout", func(t *testing.T) {
		blockDone := make(chan struct{})
		t.Cleanup(func() { close(blockDone) })
		listener := newProbeListener(t, func(net.Conn) { <-blockDone })
		defer listener.Close()
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
		defer cancel()
		err := prober.Probe(ctx, probeTarget("http", listener.Addr().String()))
		if err != errManagedServiceTimeout || managedServiceProbeCode(err) != "timeout" {
			t.Fatalf("Probe() error = %v, code = %q", err, managedServiceProbeCode(err))
		}
	})

	t.Run("websocket protocol mismatch", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			writer.WriteHeader(http.StatusBadGateway)
		}))
		defer server.Close()
		err := prober.Probe(t.Context(), probeTarget("websocket", server.URL))
		if err != errManagedServiceProtocolMismatch || managedServiceProbeCode(err) != "protocol_mismatch" {
			t.Fatalf("Probe() error = %v, code = %q", err, managedServiceProbeCode(err))
		}
	})

	t.Run("probe failed", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			writer.WriteHeader(http.StatusInternalServerError)
		}))
		defer server.Close()
		err := prober.Probe(t.Context(), probeTarget("http", server.URL))
		if err != errManagedServiceProbeFailed || managedServiceProbeCode(err) != "probe_failed" {
			t.Fatalf("Probe() error = %v, code = %q", err, managedServiceProbeCode(err))
		}
	})
}

func probeTarget(protocol, rawAddress string) ManagedServiceProbeTarget {
	parsed, err := url.Parse(rawAddress)
	if err == nil && parsed.Host != "" {
		rawAddress = parsed.Host
	}
	host, port, err := net.SplitHostPort(rawAddress)
	if err != nil {
		panic(err)
	}
	value, err := strconv.Atoi(port)
	if err != nil {
		panic(err)
	}
	return ManagedServiceProbeTarget{Service: ManagedService{Protocol: protocol}, Host: host, Port: int32(value)}
}

func newProbeListener(t *testing.T, handler func(net.Conn)) net.Listener {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			connection, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			go func() {
				defer connection.Close()
				handler(connection)
			}()
		}
	}()
	return listener
}
