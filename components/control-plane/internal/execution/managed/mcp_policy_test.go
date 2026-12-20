package managed_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
)

type rpcResp struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func callMCPRPC(ctx context.Context, t *testing.T, url, bearer string, body any) rpcResp {
	t.Helper()
	resp := postMCPRPC(ctx, t, url, bearer, body)
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read MCP response: %v", err)
	}
	var out rpcResp
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode MCP response %q: %v", string(raw), err)
	}
	return out
}

func newTestPolicyBridgeServer(t *testing.T, signingKey []byte) (*managed.MCPBridge, *stubMCPDispatcher, *httptest.Server) {
	t.Helper()
	store := managed.NewMemoryStore()
	dispatcher := &stubMCPDispatcher{}
	var bridge *managed.MCPBridge
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bridge.ServeHTTP(w, r)
	}))
	bridge = managed.NewMCPBridge(managed.MCPBridgeConfig{
		InternalBaseURL: srv.URL,
		Store:           store,
		Dispatcher:      dispatcher,
		SigningKey:      signingKey,
	})
	t.Cleanup(srv.Close)
	return bridge, dispatcher, srv
}

func TestToolPolicySetEvaluate(t *testing.T) {
	t.Parallel()

	var nilSet *managed.ToolPolicySet
	if got := nilSet.Evaluate("any"); got != managed.ToolPolicyAllow {
		t.Fatalf("nil ToolPolicySet.Evaluate = %q, want allow", got)
	}
	ps := &managed.ToolPolicySet{
		Default: managed.ToolPolicy("invalid"),
		Tools: map[string]managed.ToolPolicy{
			"fusion_create_task": managed.ToolPolicyAsk,
			"fusion_get_task":    managed.ToolPolicyDeny,
		},
	}
	if got := ps.Evaluate("fusion_create_task"); got != managed.ToolPolicyAsk {
		t.Fatalf("explicit ask = %q", got)
	}
	if got := ps.Evaluate("fusion_get_task"); got != managed.ToolPolicyDeny {
		t.Fatalf("explicit deny = %q", got)
	}
	if got := ps.Evaluate("unknown_tool"); got != managed.ToolPolicyAllow {
		t.Fatalf("invalid default fallback = %q, want allow", got)
	}
	ps.Default = managed.ToolPolicyDeny
	if got := ps.Evaluate("unknown_tool"); got != managed.ToolPolicyDeny {
		t.Fatalf("valid default fallback = %q, want deny", got)
	}
}

func TestMCPBridgeToolPolicyAllowAskDenyGates(t *testing.T) {
	t.Parallel()

	bridge, dispatcher, _ := newTestPolicyBridgeServer(t, nil)
	policies := &managed.ToolPolicySet{
		Default: managed.ToolPolicyAllow,
		Tools: map[string]managed.ToolPolicy{
			"fusion_create_task": managed.ToolPolicyAsk,
			"fusion_get_task":    managed.ToolPolicyDeny,
		},
	}
	url, tok, err := bridge.MintLeaseWithPolicy("ws", "run-pol", "n1", 1, policies)
	if err != nil {
		t.Fatalf("MintLeaseWithPolicy: %v", err)
	}

	// 1) tools/list hides ToolPolicyDeny tools.
	listResp := callMCPRPC(t.Context(), t, url, tok, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	if listResp.Error != nil {
		t.Fatalf("tools/list error: %+v", listResp.Error)
	}
	var listPayload struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(listResp.Result, &listPayload); err != nil {
		t.Fatalf("unmarshal tools/list: %v", err)
	}
	if len(listPayload.Tools) != 1 || listPayload.Tools[0].Name != "fusion_create_task" {
		t.Fatalf("tools/list = %+v, want only fusion_create_task", listPayload.Tools)
	}

	// 2) tools/call blocks denied tool with -32003.
	denyResp := callMCPRPC(t.Context(), t, url, tok, map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "tools/call",
		"params": map[string]any{"name": "fusion_get_task", "arguments": map[string]any{"child_task_id": "c1"}},
	})
	if denyResp.Error == nil || denyResp.Error.Code != -32003 {
		t.Fatalf("denied tool error = %+v, want -32003", denyResp.Error)
	}

	// 3) tools/call on Ask records PendingApproval and requests park without executing.
	askResp := callMCPRPC(t.Context(), t, url, tok, map[string]any{
		"jsonrpc": "2.0", "id": 3, "method": "tools/call",
		"params": map[string]any{"name": "fusion_create_task", "arguments": map[string]any{"prompt": "refund order #3220"}},
	})
	if askResp.Error != nil {
		t.Fatalf("ask tool unexpected error: %+v", askResp.Error)
	}
	if !bridge.TakeParkSignal(tok) {
		t.Fatal("expected TakeParkSignal=true for Ask tool")
	}
	pending := bridge.TakePendingApproval(tok)
	if pending == nil || pending.ToolName != "fusion_create_task" || pending.ApprovalID == "" {
		t.Fatalf("TakePendingApproval = %#v", pending)
	}
	if len(dispatcher.created) != 0 {
		t.Fatalf("expected 0 dispatched child tasks on Ask, got %d", len(dispatcher.created))
	}

	approvedURL, approvedTok, err := bridge.MintLeaseWithPolicy("ws", "run-pol", "n1", 2, policies)
	if err != nil {
		t.Fatalf("MintLeaseWithPolicy on retry: %v", err)
	}
	okResp := callMCPRPC(t.Context(), t, approvedURL, approvedTok, map[string]any{
		"jsonrpc": "2.0", "id": 4, "method": "tools/call",
		"params": map[string]any{"name": "fusion_create_task", "arguments": map[string]any{"prompt": "refund order #3220"}},
	})
	if okResp.Error != nil {
		t.Fatalf("retried tool error: %+v", okResp.Error)
	}
	if bridge.TakePendingApproval(approvedTok) == nil || len(dispatcher.created) != 0 {
		t.Fatalf("fresh lease inherited an approval, created=%d", len(dispatcher.created))
	}
}

func TestMCPBridgeCrossReplicaSignedLeasePreservesPolicies(t *testing.T) {
	t.Parallel()

	key := []byte("0123456789abcdef0123456789abcdef")
	bridgeA, _, srvA := newTestPolicyBridgeServer(t, key)
	var bridgeB *managed.MCPBridge
	srvB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bridgeB.ServeHTTP(w, r)
	}))
	defer srvB.Close()
	bridgeB = managed.NewMCPBridge(managed.MCPBridgeConfig{
		InternalBaseURL: srvB.URL,
		Store:           managed.NewMemoryStore(),
		Dispatcher:      &stubMCPDispatcher{},
		SigningKey:      key,
	})

	policies := &managed.ToolPolicySet{
		Default: managed.ToolPolicyAllow,
		Tools:   map[string]managed.ToolPolicy{"fusion_get_task": managed.ToolPolicyDeny},
	}
	_, tok, err := bridgeA.MintLeaseWithPolicy("ws", "run-sig", "n1", 1, policies)
	if err != nil {
		t.Fatalf("MintLeaseWithPolicy: %v", err)
	}
	_ = srvA
	urlB := srvB.URL + "/internal/managed-mcp/" + tok
	resp := callMCPRPC(t.Context(), t, urlB, tok, map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "fusion_get_task", "arguments": map[string]any{"child_task_id": "x"}},
	})
	if resp.Error == nil || resp.Error.Code != -32003 {
		t.Fatalf("replica B deny check = %+v, want -32003", resp.Error)
	}
}
