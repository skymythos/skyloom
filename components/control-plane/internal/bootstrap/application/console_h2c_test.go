package application

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"
	"time"

	sandboxaccess "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/access"
	sandboxaccessv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/sandboxaccess/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

// startConsole 在随机端口上运行 Console 服务器，测试结束时关闭。
func startConsole(t *testing.T, handler http.Handler, unencryptedHTTP2 bool) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := newConsoleServer(listener.Addr().String(), handler, unencryptedHTTP2)
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	t.Cleanup(func() {
		_ = server.Close()
		if err := <-done; !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("serve: %v", err)
		}
	})
	return listener.Addr().String()
}

// resolveRoute 用不加密的 gRPC 客户端（直接以 HTTP/2 开始）调用 ResolveRoute，返回状态码。
func resolveRoute(t *testing.T, address string) codes.Code {
	t.Helper()
	connection, err := grpc.NewClient("passthrough:///"+address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = sandboxaccessv1.NewSandboxAccessServiceClient(connection).ResolveRoute(ctx, &sandboxaccessv1.ResolveRouteRequest{})
	return status.Code(err)
}

func TestConsoleServesGRPCOverUnencryptedHTTP2(t *testing.T) {
	app := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	handler, grpcServer, err := newServerHandler(app, "", &sandboxaccess.Service{})
	if err != nil || grpcServer == nil {
		t.Fatalf("server handler = %v, gRPC = %v", err, grpcServer)
	}
	address := startConsole(t, handler, true)

	// 零值 Service 拒绝没有凭据的请求。返回 Unauthenticated 说明请求经过 HTTP/2 到达了 gRPC 服务。
	if code := resolveRoute(t, address); code != codes.Unauthenticated {
		t.Fatalf("ResolveRoute code = %v, want Unauthenticated from the Sandbox access service", code)
	}
	response, err := http.Get("http://" + address + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusTeapot || response.ProtoMajor != 1 {
		t.Fatalf("HTTP/1.1 request = %d over HTTP/%d, want the application handler over HTTP/1", response.StatusCode, response.ProtoMajor)
	}
}

func TestConsoleRejectsUnencryptedHTTP2WithoutSandboxAccess(t *testing.T) {
	app := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	address := startConsole(t, app, false)
	if code := resolveRoute(t, address); code != codes.Unavailable {
		t.Fatalf("ResolveRoute code = %v, want Unavailable when unencrypted HTTP/2 is off", code)
	}
}
