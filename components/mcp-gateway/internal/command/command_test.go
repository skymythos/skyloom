package command

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func TestCommandHelpAndInvalidArgumentsHaveNoSideEffects(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"serve", "--help"}, {"serve", "--unknown"}, {"serve", "extra"}, {"serve"}} {
		cmd := NewCommand(func(string) string { return "" })
		var output bytes.Buffer
		cmd.SetOut(&output)
		cmd.SetErr(&output)
		cmd.SetArgs(args)
		err := cmd.ExecuteContext(t.Context())
		if args[len(args)-1] == "--help" {
			if err != nil || !strings.Contains(output.String(), "serve") {
				t.Fatal(output.String(), err)
			}
		} else if err == nil {
			t.Fatal("invalid command accepted", args)
		}
	}
	cmd := NewCommand(func(key string) string {
		if key == "FUSION_MCP_ALLOW_PLAINTEXT" {
			return "bad"
		}
		return ""
	})
	cmd.SetArgs([]string{"serve"})
	if err := cmd.ExecuteContext(t.Context()); err == nil {
		t.Fatal("invalid policy accepted")
	}
}

func TestServerGracefulShutdown(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }), ReadHeaderTimeout: time.Second}
	done := make(chan error, 1)
	go func() { done <- serveHTTP(ctx, server, listener) }()
	res, err := http.Get("http://" + listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	cancel()
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	closed, _ := net.Listen("tcp", "127.0.0.1:0")
	_ = closed.Close()
	if err = serveHTTP(t.Context(), &http.Server{ReadHeaderTimeout: time.Second}, closed); err == nil {
		t.Fatal("closed listener accepted")
	}
}

func TestRunValidationAndPostgresStartup(t *testing.T) {
	if err := run(t.Context(), options{}); err == nil {
		t.Fatal("empty configuration")
	}
	o := options{listen: "127.0.0.1:0", baseURL: "http://gateway.test", builtinURL: "http://control-plane.test/internal/v1/builtin-mcp-policy", databaseURL: "invalid://db", managementToken: strings.Repeat("m", 32), encryptionKey: strings.Repeat("ab", 32)}
	if err := run(t.Context(), o); err == nil {
		t.Fatal("invalid database accepted")
	}
	dsn := os.Getenv("FUSION_MCP_GATEWAY_TEST_DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("FUSION_TEST_DATABASE_URL")
	}
	if dsn == "" {
		t.Skip("requires isolated Gateway test PostgreSQL")
	}
	o.databaseURL = dsn
	reservation, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	o.listen = reservation.Addr().String()
	_ = reservation.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- run(ctx, o) }()
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case err := <-done:
			t.Fatal("early stop", err)
		case <-deadline.C:
			t.Fatal("Gateway did not become ready")
		case <-tick.C:
			res, e := http.Get("http://" + o.listen + "/readyz")
			if e != nil {
				continue
			}
			_ = res.Body.Close()
			if res.StatusCode != 200 {
				continue
			}
			cancel()
			if e = <-done; e != nil && !errors.Is(e, context.Canceled) {
				t.Fatal(e)
			}
			return
		}
	}
}

func TestGatewayRequiresLiveEnterprisePolicyEndpoint(t *testing.T) {
	for _, value := range []string{"", "  "} {
		err := run(t.Context(), options{builtinURL: value, databaseURL: "invalid://must-not-open"})
		if err == nil || !strings.Contains(err.Error(), "FUSION_MCP_BUILTIN_URL") {
			t.Fatal("missing policy endpoint accepted", err)
		}
	}
}
