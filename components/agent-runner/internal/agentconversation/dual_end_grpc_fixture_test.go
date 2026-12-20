package agentconversation

import (
	"context"
	"fmt"
	"net"
	"os"
	"testing"

	recordstest "github.com/SkyMythos-ai/fusion-harness/libraries/testkit/records"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc"
)

// TestDualEndFixtureServer 提供与控制面相同的 gRPC 会话。回合由本地执行器完成，不调用模型。
func TestDualEndFixtureServer(t *testing.T) {
	if os.Getenv("FUSION_DUAL_END_SERVER") != "1" {
		t.Skip("dual-end fixture server is started by the control-plane test")
	}
	owner := os.Getenv("FUSION_DUAL_END_OWNER")
	if owner == "" {
		owner = "owner"
	}
	store, err := Open(fixtureDataDirectory(t), owner)
	if err != nil {
		t.Fatal(err)
	}
	backend, _ := recordstest.New(recordstest.Config{Root: t.TempDir()})
	store.SetProjectMemoryBackend(backend)
	t.Cleanup(func() { _ = store.Close() })
	server, err := NewServer(context.Background(), store, 7, localRunner{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	rpc := grpc.NewServer()
	api.Register(rpc, server)
	go func() { _ = rpc.Serve(listener) }()
	t.Cleanup(rpc.Stop)
	fmt.Fprintf(os.Stderr, "FUSION_DUAL_END_READY %s\n", listener.Addr().String())
	<-t.Context().Done()
}

func fixtureDataDirectory(t *testing.T) string {
	t.Helper()
	dir := os.Getenv("FUSION_CONVERSATION_FIXTURE_DIR")
	if dir == "" {
		t.Fatal("parent-owned fixture directory is required")
	}
	return dir
}
