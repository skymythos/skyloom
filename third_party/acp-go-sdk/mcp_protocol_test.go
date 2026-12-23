package acp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"
)

func TestMCPOutcome_OfficialCarrierSemantics(t *testing.T) {
	for _, tc := range []struct {
		wire string
		want string
	}{
		{`{"result":null}`, `{"result":null}`},
		{`{"result":{"n":9007199254740993}}`, `{"result":{"n":9007199254740993}}`},
		{`{"error":{"code":-32000,"message":"failed","extra":{"retry":false}}}`, `{"error":{"code":-32000,"message":"failed","extra":{"retry":false}}}`},
		{`{"result":false,"error":null,"_meta":"bad"}`, `{"result":false}`},
		{`{"result":null,"_meta":{"trace":"x"}}`, `{"_meta":{"trace":"x"},"result":null}`},
	} {
		t.Run(tc.wire, func(t *testing.T) {
			var response UnstableMessageMcpResponse
			if err := json.Unmarshal([]byte(tc.wire), &response); err != nil {
				t.Fatal(err)
			}
			got, err := json.Marshal(response)
			if err != nil || string(got) != tc.want {
				t.Fatalf("round trip = %s, %v; want %s", got, err, tc.want)
			}
		})
	}
	for _, wire := range []string{`{}`, `null`, `[]`, `{"error":null}`, `{"error":{}}`, `{"error":{"code":null,"message":"x"}}`, `{"error":{"code":1,"message":null}}`, `{`} {
		var response UnstableMessageMcpResponse
		if err := json.Unmarshal([]byte(wire), &response); err == nil {
			t.Errorf("accepted invalid outcome %s", wire)
		}
	}
	for _, response := range []UnstableMessageMcpResponse{{}, {Result: json.RawMessage(`null`), Error: json.RawMessage(`{}`)}, {Result: json.RawMessage(`bad`)}} {
		if _, err := json.Marshal(response); err == nil {
			t.Errorf("accepted invalid outgoing outcome %+v", response)
		}
	}
}

type mcpProvider struct{ clientFuncs }

func (*mcpProvider) UnstableMessageMcp(_ context.Context, request UnstableMessageMcpRequest) (UnstableMessageMcpResponse, error) {
	if request.ServerId != "tools" || request.RequestId != "request-1" || request.Method != "tools/list" {
		return UnstableMessageMcpResponse{}, NewInvalidParams(nil)
	}
	return UnstableMessageMcpResponse{Result: json.RawMessage(`{"tools":[],"n":9007199254740993}`)}, nil
}

type mcpConsumer struct {
	agentFuncs
	updates chan UnstableMessageMcpNotification
}

func (a *mcpConsumer) UnstableMessageMcp(_ context.Context, notification UnstableMessageMcpNotification) error {
	a.updates <- notification
	return nil
}

// 官方快照的请求由 Agent 发往声明 server 的 Client；通知按反方向返回。
func TestMCPMessage_RequestAndNotificationOverWire(t *testing.T) {
	clientReader, agentWriter := io.Pipe()
	agentReader, clientWriter := io.Pipe()
	t.Cleanup(func() {
		_ = clientReader.Close()
		_ = agentWriter.Close()
		_ = agentReader.Close()
		_ = clientWriter.Close()
	})
	consumer := &mcpConsumer{updates: make(chan UnstableMessageMcpNotification, 1)}
	client := NewClientSideConnection(&mcpProvider{}, clientWriter, clientReader)
	agent := NewAgentSideConnection(consumer, agentWriter, agentReader)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	response, err := agent.UnstableMessageMcp(ctx, UnstableMessageMcpRequest{ServerId: "tools", RequestId: "request-1", Method: "tools/list"})
	if err != nil || !bytes.Contains(response.Result, []byte(`9007199254740993`)) {
		t.Fatalf("MCP result lost or request failed: %s, %v", response.Result, err)
	}
	if err := client.UnstableMessageMcp(ctx, UnstableMessageMcpNotification{ServerId: "tools", RequestId: "request-1", Method: "notifications/progress"}); err != nil {
		t.Fatal(err)
	}
	select {
	case notification := <-consumer.updates:
		if notification.ServerId != "tools" || notification.RequestId != "request-1" {
			t.Fatalf("incorrect notification routing: %+v", notification)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func TestMCPServerDeclaration_RoundTrip(t *testing.T) {
	wire := []byte(`{"type":"acp","name":"tools","serverId":"server-1","_meta":{"trace":"x"}}`)
	var server McpServer
	if err := json.Unmarshal(wire, &server); err != nil {
		t.Fatal(err)
	}
	if server.Acp == nil || server.Acp.ServerId != "server-1" {
		t.Fatalf("ACP declaration missing: %+v", server)
	}
	encoded, err := json.Marshal(server)
	if err != nil || !bytes.Contains(encoded, []byte(`"serverId":"server-1"`)) || !bytes.Contains(encoded, []byte(`"_meta"`)) {
		t.Fatalf("declaration round trip = %s, %v", encoded, err)
	}
}

func TestMCPEnvelope_ValidatesRoutingAndMetaTolerance(t *testing.T) {
	for _, wire := range []string{
		`{"serverId":"s1","requestId":"r1","method":"tools/list","_meta":42}`,
		`{"serverId":"s1","requestId":"r1","method":"tools/list","_meta":{"trace":"x"}}`,
	} {
		var request UnstableMessageMcpRequest
		if err := json.Unmarshal([]byte(wire), &request); err != nil {
			t.Fatal(err)
		}
		if err := request.Validate(); err != nil {
			t.Fatal(err)
		}
	}
	for _, wire := range []string{`null`, `[]`, `{`, `{"method":"tools/list","connectionId":"legacy"}`, `{"serverId":"s","method":"tools/list"}`, `{"serverId":"s","requestId":"r"}`, `{"serverId":"s","requestId":"r","method":"tools/list","params":42}`} {
		var request UnstableMessageMcpRequest
		if err := json.Unmarshal([]byte(wire), &request); err == nil && request.Validate() == nil {
			t.Errorf("accepted invalid MCP request %s", wire)
		}
	}
	var notification UnstableMessageMcpNotification
	if err := json.Unmarshal([]byte(`null`), &notification); err == nil {
		t.Fatal("accepted null MCP notification")
	}
}
