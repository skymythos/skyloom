package transport

import (
	"context"
	"net"
	"testing"

	pb "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/imtransport/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

func TestAuthenticationRejectsBeforePluginConstruction(t *testing.T) {
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	service, err := NewServer("expected", func(imgateway.AdapterConfig) (imgateway.Adapter, error) {
		t.Error("unauthenticated caller opened plugin")
		return nil, imgateway.ErrInvalid
	})
	if err != nil {
		t.Fatal(err)
	}
	pb.RegisterIMTransportServiceServer(server, service)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { server.Stop(); _ = listener.Close() })
	connection, err := grpc.NewClient("passthrough:///test", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = connection.Close() }()
	for _, auth := range [][]string{nil, {"Bearer wrong"}, {"Bearer expected", "Bearer wrong"}} {
		ctx := t.Context()
		for _, value := range auth {
			ctx = metadata.AppendToOutgoingContext(ctx, "authorization", value)
		}
		stream, err := pb.NewIMTransportServiceClient(connection).Connect(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, err = stream.Recv()
		if status.Code(err) != codes.Unauthenticated {
			t.Fatalf("authentication accepted: %v", err)
		}
	}
}

func TestHandshakeRejectsUnsupportedVersionCapabilitiesAndProvider(t *testing.T) {
	valid := func() *pb.Open {
		return &pb.Open{SchemaVersion: schemaVersion, SessionId: "0123456789abcdef0123456789abcdef", Config: &pb.AdapterConfig{Provider: "feishu", TenantId: "tenant", AppId: "app", AppSecret: "secret"}, Callbacks: callbacks(baseConfig())}
	}
	for _, change := range []func(*pb.Open){
		func(o *pb.Open) { o.SchemaVersion++ },
		func(o *pb.Open) { o.SessionId = "" },
		func(o *pb.Open) { o.Config.Provider = "slack" },
		func(o *pb.Open) { o.Config.TenantId = "" },
		func(o *pb.Open) { o.Callbacks = nil },
		func(o *pb.Open) { o.Callbacks = append(o.Callbacks, pb.Operation_OPERATION_START) },
		func(o *pb.Open) { o.Callbacks = append(o.Callbacks, pb.Operation_OPERATION_CARD_MESSAGE_ID) },
		func(o *pb.Open) { o.Callbacks = append(o.Callbacks, o.Callbacks[0]) },
	} {
		open := valid()
		change(open)
		if _, _, err := validateOpen(open); err == nil {
			t.Fatalf("invalid handshake accepted: %+v", open)
		}
	}
	if _, _, err := validateOpen(valid()); err != nil {
		t.Fatal(err)
	}
	if _, err := NewServer("", func(imgateway.AdapterConfig) (imgateway.Adapter, error) { return nil, nil }); err == nil {
		t.Fatal("empty token accepted")
	}
}

func TestClientRejectsRoleAndInvalidEndpointWithoutConnecting(t *testing.T) {
	for _, endpoint := range []string{"", "im:123", "ftp://host", "http://user:secret@host", "http://host/path", "http://host?token=secret"} {
		if _, _, err := endpointCredentials(endpoint); err == nil {
			t.Fatalf("invalid endpoint: %s", endpoint)
		}
	}
	cfg := baseConfig()
	cfg.RoleIngress.ConnectionID = "role"
	if validConfig(cfg) {
		t.Fatal("role config accepted")
	}
	cfg = baseConfig()
	cfg.HandleInbound = nil
	if validConfig(cfg) {
		t.Fatal("missing handler accepted")
	}
	for _, endpoint := range []string{"http://localhost:8085", "https://gateway.example:443/"} {
		if _, _, err := endpointCredentials(endpoint); err != nil {
			t.Fatalf("valid endpoint rejected: %v", err)
		}
	}
}
