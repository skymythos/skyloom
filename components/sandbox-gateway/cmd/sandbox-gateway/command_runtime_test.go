package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	impb "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/imtransport/v1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway/transport"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func gatewayCommandEnvironment(t *testing.T) {
	t.Helper()
	t.Setenv("FUSION_SANDBOX_ACCESS_KEY", base64.RawURLEncoding.EncodeToString(make([]byte, 32)))
	t.Setenv("FUSION_SANDBOX_GATEWAY_RESOLVER_TOKEN", "resolver-test-token")
	t.Setenv("FUSION_IM_TRANSPORT_ADDRESS", "")
	t.Setenv("FUSION_IM_TRANSPORT_TOKEN", "")
}

func gatewayTestListener(t *testing.T) net.Listener {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return listener
}

// 保留到所有地址均已分配，避免同一次命令的多个服务选中同一个临时端口。
func gatewayCommandAddresses(t *testing.T) (string, string, string) {
	t.Helper()
	listeners := []net.Listener{gatewayTestListener(t), gatewayTestListener(t), gatewayTestListener(t)}
	addresses := []string{listeners[0].Addr().String(), listeners[1].Addr().String(), listeners[2].Addr().String()}
	for _, listener := range listeners {
		if err := listener.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return addresses[0], addresses[1], addresses[2]
}

func launchGatewayCommand(t *testing.T, args []string) (context.CancelFunc, <-chan error) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	command := newCommand()
	command.SetArgs(args)
	done := make(chan error, 1)
	go func() { done <- command.ExecuteContext(ctx); close(done) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(8 * time.Second):
			t.Error("Gateway command did not stop")
		}
	})
	return cancel, done
}

func waitGatewayHTTP(t *testing.T, address string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 200 * time.Millisecond}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+"/healthz", nil)
		if err != nil {
			t.Fatal(err)
		}
		response, err := client.Do(request)
		if err == nil {
			body, readErr := io.ReadAll(response.Body)
			_ = response.Body.Close()
			if readErr != nil || response.StatusCode != http.StatusOK || !strings.Contains(string(body), `"status":"ok"`) {
				t.Fatalf("health=%s status=%d error=%v", body, response.StatusCode, readErr)
			}
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("Gateway HTTP did not start: %v", err)
		case <-ticker.C:
		}
	}
}

func awaitGatewayStopped(t *testing.T, cancel context.CancelFunc, done <-chan error, addresses ...string) {
	t.Helper()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("cancelled command returned error: %v", err)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("Gateway cancellation did not close active services")
	}
	for _, address := range addresses {
		listener, err := net.Listen("tcp", address)
		if err != nil {
			t.Fatalf("Gateway retained listen address %s: %v", address, err)
		}
		_ = listener.Close()
	}
}

type commandReplyCheckpoint struct{ replies chan imgateway.Reply }

func (s commandReplyCheckpoint) SaveReplyDelivery(_ context.Context, reply imgateway.Reply, delivery json.RawMessage) error {
	var checkpoint struct {
		MessageID string `json:"messageId"`
	}
	if json.Unmarshal(delivery, &checkpoint) != nil || checkpoint.MessageID != "command-sent" {
		return imgateway.ErrInvalid
	}
	s.replies <- reply
	return nil
}

func TestCommandStartsHTTPRunnerAndAuthenticatedIMAndClosesActiveStream(t *testing.T) {
	gatewayCommandEnvironment(t)
	t.Setenv("FUSION_IM_TRANSPORT_TOKEN", "command-im-token")
	address, runnerAddress, imAddress := gatewayCommandAddresses(t)
	// 同时验证环境变量默认值接入Cobra，而不是只测试独立IM Register函数。
	t.Setenv("FUSION_IM_TRANSPORT_ADDRESS", imAddress)
	cancel, done := launchGatewayCommand(t, []string{"--address", address, "--runner-address", runnerAddress, "--control-plane-resolver", "http://127.0.0.1:1", "--frame-ancestor", "https://console.example.test", "--insecure-cookie"})
	waitGatewayHTTP(t, address)
	response, err := http.Get("http://" + address + "/_auth")
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK || !strings.Contains(response.Header.Get("Content-Security-Policy"), "frame-ancestors 'self' https://console.example.test") {
		t.Fatalf("Cobra frame ancestor not applied: status=%d headers=%v", response.StatusCode, response.Header)
	}

	connection, err := grpc.NewClient(runnerAddress, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = connection.Close() }()
	ctx, release := context.WithTimeout(t.Context(), 3*time.Second)
	defer release()
	if _, err = runnerv1.NewRunnerServiceClient(connection).Health(ctx, &runnerv1.HealthRequest{}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("Runner relay not registered or authentication bypassed: %v", err)
	}

	imConnection, err := grpc.NewClient(imAddress, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = imConnection.Close() }()
	unauthorized := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer wrong-token")
	stream, err := impb.NewIMTransportServiceClient(imConnection).Connect(unauthorized)
	if err != nil {
		t.Fatal(err)
	}
	if err = stream.Send(&impb.ConnectRequest{Body: &impb.ConnectRequest_Open{Open: &impb.Open{SchemaVersion: 1}}}); err != nil && !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	if _, err = stream.Recv(); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("IM endpoint accepted wrong token or was not registered: %v", err)
	}

	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/open-apis/auth/v3/tenant_access_token/internal":
			_, _ = io.WriteString(w, `{"code":0,"tenant_access_token":"vendor-fixture-token","expire":7200}`)
		case "/open-apis/im/v1/messages/command-root/reply":
			_, _ = io.WriteString(w, `{"code":0,"data":{"message_id":"command-sent"}}`)
		default:
			t.Errorf("unexpected provider request: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer provider.Close()
	checkpoint := commandReplyCheckpoint{replies: make(chan imgateway.Reply, 1)}
	config := imgateway.AdapterConfig{Provider: "feishu", TenantID: "command-tenant", AppID: "command-app", AppSecret: "fixture-secret", Domain: provider.URL, BotReplies: checkpoint, HandleInbound: func(context.Context, imgateway.InboundEvent) error { return nil }, AuthorizeDelivery: func(context.Context, imgateway.Outbox) error { return nil }}
	adapter, err := transport.Open(t.Context(), "http://"+imAddress, "command-im-token", config)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = adapter.Stop(t.Context()) }()
	reply := imgateway.Reply{ID: "command-durable-reply", Provider: config.Provider, TenantID: config.TenantID, ChatID: "command-chat", ReplyTo: "command-root", PlainText: true, Text: "actual command transport", LeaseToken: "command-lease", Revision: 7}
	if err = adapter.SendBotReply(t.Context(), reply); err != nil {
		t.Fatal(err)
	}
	select {
	case saved := <-checkpoint.replies:
		if saved.LeaseToken != reply.LeaseToken || saved.Revision != reply.Revision {
			t.Fatalf("durable callback lost identity: %+v", saved)
		}
	default:
		t.Fatal("command send returned before checkpoint callback")
	}
	// 保留双向流，证明取消会在有限时间内关闭连接，而不会被GracefulStop永久阻塞。
	awaitGatewayStopped(t, cancel, done, address, runnerAddress, imAddress)
	if err = adapter.SendBotReply(t.Context(), reply); err == nil {
		t.Fatal("IM transport continued after command shutdown")
	}
}

func TestCommandCanRunWithoutIMAndCancelBeforeStartup(t *testing.T) {
	for _, alreadyCancelled := range []bool{false, true} {
		t.Run(map[bool]string{false: "running", true: "cancelled-before-execute"}[alreadyCancelled], func(t *testing.T) {
			gatewayCommandEnvironment(t)
			address, runnerAddress, _ := gatewayCommandAddresses(t)
			command := newCommand()
			command.SetArgs([]string{"--address", address, "--runner-address", runnerAddress, "--control-plane-resolver", "http://127.0.0.1:1"})
			ctx, cancel := context.WithCancel(t.Context())
			if alreadyCancelled {
				cancel()
			}
			done := make(chan error, 1)
			go func() { done <- command.ExecuteContext(ctx); close(done) }()
			t.Cleanup(cancel)
			if !alreadyCancelled {
				waitGatewayHTTP(t, address)
			}
			awaitGatewayStopped(t, cancel, done, address, runnerAddress)
		})
	}
}

func TestCommandStartupErrorsRejectConfigurationAndReleaseEarlierListeners(t *testing.T) {
	for _, test := range []struct {
		name      string
		configure func(*testing.T, string, string, string) []string
		want      string
	}{
		{"invalid-access-key", func(t *testing.T, a, r, i string) []string {
			t.Setenv("FUSION_SANDBOX_ACCESS_KEY", "invalid")
			return nil
		}, "FUSION_SANDBOX_ACCESS_KEY"},
		{"invalid-resolver", func(t *testing.T, a, r, i string) []string {
			return []string{"--control-plane-resolver", "https://resolver.example/path"}
		}, "resolver origin"},
		{"missing-resolver-token", func(t *testing.T, a, r, i string) []string {
			t.Setenv("FUSION_SANDBOX_GATEWAY_RESOLVER_TOKEN", "")
			return nil
		}, "resolver origin"},
		{"unsafe-frame-origin", func(t *testing.T, a, r, i string) []string {
			return []string{"--frame-ancestor", "javascript:alert(1)"}
		}, "frame ancestors"},
		{"runner-address-busy", func(t *testing.T, a, r, i string) []string {
			return []string{"--runner-address", gatewayTestListener(t).Addr().String()}
		}, "address already in use"},
		{"im-address-busy", func(t *testing.T, a, r, i string) []string {
			t.Setenv("FUSION_IM_TRANSPORT_TOKEN", "test-token")
			return []string{"--im-address", gatewayTestListener(t).Addr().String()}
		}, "address already in use"},
		{"http-address-busy", func(t *testing.T, a, r, i string) []string {
			return []string{"--address", gatewayTestListener(t).Addr().String()}
		}, "address already in use"},
	} {
		t.Run(test.name, func(t *testing.T) {
			gatewayCommandEnvironment(t)
			address, runnerAddress, imAddress := gatewayCommandAddresses(t)
			args := []string{"--address", address, "--runner-address", runnerAddress, "--control-plane-resolver", "http://127.0.0.1:1"}
			args = append(args, test.configure(t, address, runnerAddress, imAddress)...)
			command := newCommand()
			command.SetArgs(args)
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			if err := command.ExecuteContext(ctx); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("startup error=%v want=%q", err, test.want)
			}
			listener, err := net.Listen("tcp", runnerAddress)
			if err != nil {
				t.Fatalf("failed startup leaked Runner listener: %v", err)
			}
			_ = listener.Close()
		})
	}
}

func TestRuntimeRegistrationFailureAndClosedHTTPReturnCleanly(t *testing.T) {
	runtime := &gatewayRuntime{http: &http.Server{Addr: "127.0.0.1:0"}}
	unavailable := errors.New("IM plugin registry unavailable")
	if err := runtime.addGRPC("127.0.0.1:0", func(*grpc.Server) error { return unavailable }); !errors.Is(err, unavailable) {
		t.Fatalf("registration failure hidden: %v", err)
	}
	if err := runtime.http.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := runtime.serve(ctx); err != nil {
		t.Fatalf("normal HTTP closure treated as failure: %v", err)
	}
	runtime.close(t.Context())
}
