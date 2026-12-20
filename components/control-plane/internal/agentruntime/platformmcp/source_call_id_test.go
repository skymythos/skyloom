package platformmcp

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestSourceCallIDAcrossTransports(t *testing.T) {
	for _, transportName := range []string{"inmemory", "channel"} {
		t.Run(transportName, func(t *testing.T) {
			var received agentruntime.RuntimeToolCall
			tools, err := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{{Kind: agentruntime.RuntimeToolQuery, Name: "identity_test", Version: "v1", Description: "test", InputSchema: json.RawMessage(`{"type":"object","properties":{"sourceCallId":{"type":"string"}},"additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 1024}}, agentruntime.RuntimeToolExecutorFunc(func(_ context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
				received = call
				return json.RawMessage(`{}`), nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			server, err := NewServer("turn-host", "workspace-host", tools)
			if err != nil {
				t.Fatal(err)
			}
			var clientTransport, serverTransport mcp.Transport
			if transportName == "inmemory" {
				clientTransport, serverTransport = mcp.NewInMemoryTransports()
			} else {
				var clientChannel, serverChannel *ChannelTransport
				clientChannel, err = NewChannelTransport(func(ctx context.Context, data []byte) error { return serverChannel.Deliver(ctx, data) })
				if err != nil {
					t.Fatal(err)
				}
				serverChannel, err = NewChannelTransport(func(ctx context.Context, data []byte) error { return clientChannel.Deliver(ctx, data) })
				if err != nil {
					t.Fatal(err)
				}
				clientTransport, serverTransport = clientChannel, serverChannel
			}
			serverSession, err := server.Connect(t.Context(), serverTransport, nil)
			if err != nil {
				t.Fatal(err)
			}
			client, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "v1"}, nil).Connect(t.Context(), clientTransport, nil)
			if err != nil {
				t.Fatal(err)
			}
			session := &Session{client: client, server: serverSession}
			t.Cleanup(func() {
				if err := session.Close(); err != nil {
					t.Error(err)
				}
			})
			_, err = session.CallToolWithSourceID(t.Context(), "identity_test__v1", json.RawMessage(`{"sourceCallId":"spoofed"}`), "provider-call-id")
			if err != nil {
				t.Fatal(err)
			}
			if received.SourceCallID != "provider-call-id" || received.TurnID != "turn-host" || received.WorkspaceID != "workspace-host" {
				t.Fatalf("received = %#v", received)
			}
			_, err = session.CallTool(t.Context(), "identity_test__v1", json.RawMessage(`{"sourceCallId":"spoofed"}`))
			if err != nil {
				t.Fatal(err)
			}
			if received.SourceCallID != "" {
				t.Fatalf("model arguments spoofed source ID: %#v", received)
			}
		})
	}
}
