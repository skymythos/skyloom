package managed

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/workspacesync"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestManagedToolApproval(t *testing.T) {
	exerciseManagedToolApproval(t, NewMemoryStore())
}

func TestPostgresManagedToolApproval(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store := NewPostgresStore(pool)
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	exerciseManagedToolApproval(t, store)
}

func startApprovalRun(t *testing.T, store Store, policies *ToolPolicySet) RunRecord {
	t.Helper()
	_, _, err := store.CreateOrGetRun(t.Context(), RunSpec{
		WorkspaceID: "ws", RunID: "run", Domain: DomainSession, ClusterID: "c",
		WorkspaceScope: &workspacesync.TenantScope{OrgID: "org", WorkspaceID: "ws", UserID: "session"},
		Nodes:          []NodeSpec{{ID: "agent", ToolPolicies: policies}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return claimApprovalRun(t, store)
}

func claimApprovalRun(t *testing.T, store Store) RunRecord {
	t.Helper()
	rec, ok, err := store.ClaimNextRun(t.Context(), "worker", time.Minute, time.Now())
	if err != nil || !ok || rec.RunID != "run" {
		t.Fatalf("claim run: ok=%v run=%s err=%v", ok, rec.RunID, err)
	}
	return rec
}

func resolveApprovalRun(t *testing.T, store Store, rec RunRecord, pending *ToolApprovalRequest, approved bool) RunRecord {
	t.Helper()
	now := time.Now()
	if err := store.SuspendWaitingRun(t.Context(), "ws", "run", rec.WriterEpoch, SuspendParams{
		Result: rec.Result, WaitKind: WaitKindApproval, PendingApproval: pending, SuspendedAt: now, WaitExpiresAt: now.Add(time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	_, won, err := store.ResolveToolApproval(t.Context(), "ws", "run", pending.ApprovalID, rec.WaitRevision+1, ToolApprovalDecision{
		Approved: approved, ApprovalID: "spoofed", ToolName: "other:tool",
	})
	if err != nil || !won {
		t.Fatalf("resolve approval: won=%v err=%v", won, err)
	}
	resumed := claimApprovalRun(t, store)
	decision := resumed.Result.LastApprovalDecision
	if decision == nil || decision.ApprovalID != pending.ApprovalID || decision.ToolName != pending.ToolName || decision.Approved != approved {
		t.Fatalf("incorrect approval receipt: %+v", decision)
	}
	return resumed
}

func approvalOptions(t *testing.T, store Store, rec RunRecord, attempt int) RemoteACPOptions {
	t.Helper()
	orch := &Orchestrator{cfg: Config{Store: store}}
	return buildNodeACPOptions(t.Context(), orch, rec, nil, e2bclient.EnvdTarget{}, rec.Spec.Nodes[0], attempt, 0, "", newRunProgress(rec), &ModelUsage{})
}

func askPermission(opts RemoteACPOptions, target, arguments string) (string, *ToolApprovalRequest, error) {
	raw := fmt.Sprintf(`{"jsonrpc":"2.0","id":33,"method":"session/request_permission","params":{"sessionId":"s","toolCall":{"toolCallId":"t","title":%q,"rawInput":%s},"options":[{"kind":"allow_always","optionId":"always"},{"kind":"allow_once","optionId":"once"},{"kind":"reject_once","optionId":"no"}]}}`, target, arguments)
	var sent strings.Builder
	res, _, err := handleACPLine(&sent, opts, raw, NodeResult{}, acpStageAwaitPrompt, &acpOutputBuffer{}, nil)
	if err != nil {
		return "", nil, err
	}
	var reply struct {
		Result struct {
			Outcome struct {
				Option string `json:"optionId"`
			} `json:"outcome"`
		} `json:"result"`
	}
	err = json.Unmarshal([]byte(sent.String()), &reply)
	return reply.Result.Outcome.Option, res.PendingApproval, err
}

func exerciseManagedToolApproval(t *testing.T, store Store) {
	t.Helper()
	const target = "mcp__docs__write"
	const args = `{"item":9007199254740993,"data":[1,2]}`
	const reordered = `{"data":[1,2], "item":9007199254740993}`
	const different = `{"data":[1,2],"item":9007199254740992}`
	rec := startApprovalRun(t, store, &ToolPolicySet{Servers: map[string]*ToolPolicySet{
		"docs": {Default: ToolPolicyAsk}, "repo": {Default: ToolPolicyAsk},
	}})
	request := func(opts RemoteACPOptions, name, raw, want string) *ToolApprovalRequest {
		t.Helper()
		option, pending, err := askPermission(opts, name, raw)
		if err != nil || option != want || (pending == nil) != (want == "once") {
			t.Fatalf("ACP permission %q: option=%s pending=%v err=%v", name, option, pending, err)
		}
		return pending
	}
	pending := request(approvalOptions(t, store, rec, 1), target, args, "no")
	if pending.ArgumentsJSON != args {
		t.Fatalf("approval changed arguments: %s", pending.ArgumentsJSON)
	}
	rec = resolveApprovalRun(t, store, rec, pending, false)
	pending = request(approvalOptions(t, store, rec, 1), target, args, "no")
	rec = resolveApprovalRun(t, store, rec, pending, true)
	opts := approvalOptions(t, store, rec, 1)
	hash, err := api.ToolArgumentsHash(json.RawMessage(reordered))
	if err != nil {
		t.Fatal(err)
	}
	call := api.ManagedToolCall{WorkspaceID: "ws", SessionID: "session", ServerName: "docs", ToolName: "write", ArgumentsHash: hash, RequiresApproval: true}
	denied := func(attempt api.ManagedToolCall) {
		t.Helper()
		if ok, err := store.ConsumeMCPApproval(t.Context(), attempt); ok || err != nil {
			t.Fatalf("unexpected approval for %+v: ok=%v err=%v", attempt, ok, err)
		}
	}
	denied(call)
	request(opts, target, different, "no")
	request(opts, "mcp__repo__write", args, "no")
	request(approvalOptions(t, store, rec, 2), target, args, "no")
	wrongNode := opts.Node
	wrongNode.ID = "other-node"
	other := buildNodeACPOptions(t.Context(), &Orchestrator{cfg: Config{Store: store}}, rec, nil, e2bclient.EnvdTarget{}, wrongNode, 1, 0, "", newRunProgress(rec), &ModelUsage{})
	request(other, target, args, "no")
	oneWinner(t, func() (bool, error) {
		option, _, err := askPermission(opts, target, reordered)
		return option == "once", err
	})
	for _, change := range []func(*api.ManagedToolCall){
		func(c *api.ManagedToolCall) { c.WorkspaceID = "other" },
		func(c *api.ManagedToolCall) { c.SessionID = "other" },
		func(c *api.ManagedToolCall) { c.ServerName = "repo" },
		func(c *api.ManagedToolCall) { c.ToolName = "read" },
		func(c *api.ManagedToolCall) { c.ArgumentsHash = strings.Repeat("1", 64) },
	} {
		other := call
		change(&other)
		denied(other)
	}
	oneWinner(t, func() (bool, error) { return store.ConsumeMCPApproval(t.Context(), call) })
	denied(call)
	pending = request(approvalOptions(t, store, rec, 1), target, args, "no")
	rec = resolveApprovalRun(t, store, rec, pending, true)
	request(approvalOptions(t, store, rec, 1), target, args, "once")
	now := time.Now()
	if err := store.ParkSessionIdleWarm(t.Context(), "ws", "run", rec.WriterEpoch, SuspendParams{
		Result: rec.Result, SuspendedAt: now, WaitExpiresAt: now.Add(time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	denied(call)
	if _, err := store.AppendSessionTurn(t.Context(), "ws", "run", "next"); err != nil {
		t.Fatal(err)
	}
	rec = claimApprovalRun(t, store)
	request(approvalOptions(t, store, rec, 1), target, args, "no")
	denied(call)
	testExpiredApproval(t, store, rec)
}

func oneWinner(t *testing.T, run func() (bool, error)) {
	t.Helper()
	var wg sync.WaitGroup
	var wins atomic.Int32
	start := make(chan struct{})
	for range 8 {
		wg.Go(func() {
			<-start
			ok, err := run()
			if err != nil {
				t.Error(err)
			}
			if ok {
				wins.Add(1)
			}
		})
	}
	close(start)
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("got %d successful calls, want 1", wins.Load())
	}
}

func TestBridgeApprovalBoundToOneInvocationAcrossReplicas(t *testing.T) {
	store := NewMemoryStore()
	cfg := MCPBridgeConfig{InternalBaseURL: "https://internal.test", Store: store, SigningKey: []byte(strings.Repeat("s", 32))}
	bridge := NewMCPBridge(cfg)
	peer := NewMCPBridge(cfg)
	rec := startApprovalRun(t, store, &ToolPolicySet{Tools: map[string]ToolPolicy{"fusion_get_task": ToolPolicyAsk}})
	_, err := store.RecordInvocation(t.Context(), InvocationRecord{
		WorkspaceID: "ws", ParentRunID: "run", NodeID: "agent", Attempt: 1, IdempotencyKey: "id", ChildTaskID: "child", State: InvocationPending,
	})
	if err != nil {
		t.Fatal(err)
	}
	lease := func(rec RunRecord) string {
		opts := approvalOptions(t, store, rec, 1)
		opts.MCPBridge = bridge
		token, revoke, err := setupNodeLeases(&opts)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { revoke() })
		return token
	}
	invoke := func(handler http.Handler, token, child string) bool {
		body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"fusion_get_task","arguments":{"child_task_id":%q}}}`, child)
		r := httptest.NewRequest(http.MethodPost, cfg.InternalBaseURL+managedMCPRoutePrefix+token, strings.NewReader(body))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 200 || strings.Contains(w.Body.String(), `"error"`) {
			t.Fatalf("bridge error: %s", w.Body.String())
		}
		return !strings.Contains(w.Body.String(), "awaiting_approval")
	}
	first := lease(rec)
	if invoke(bridge, first, "child") {
		t.Fatal("bridge allowed unapproved call")
	}
	rec = resolveApprovalRun(t, store, rec, bridge.TakePendingApproval(first), true)
	token := lease(rec)
	if invoke(peer, token, "other") || !invoke(peer, token, "child") || invoke(bridge, token, "child") {
		t.Fatal("bridge failed to consume exactly one grant across replicas")
	}
}

func TestSessionRejectsLegacyGatewayLeaseAfterHydration(t *testing.T) {
	id := strings.Repeat("a", 64)
	for _, tc := range []struct {
		domain         Domain
		endpoint, auth string
		reject         bool
	}{
		{DomainSession, "/mcp/" + id, "Bearer " + id + ".123.signature", true},
		{DomainSession, "/mcp/" + id, "Bearer v2.payload.signature", true},
		{DomainSession, "/mcp/" + id, "Bearer v3.payload.signature", true},
		{DomainSession, "/mcp/" + id, "Bearer fph_placeholder", true},
		{DomainSession, "/mcp/" + id, "fph_placeholder", true},
		{DomainSession, "/mcp/" + id, "Bearer v4.payload.signature", false},
		{DomainTask, "/mcp/" + id, "Bearer v2.payload.signature", false},
		{DomainSession, "/mcp/other", "Bearer fph_placeholder", false},
	} {
		spec := RunSpec{WorkspaceID: "ws", RunID: "run", Domain: tc.domain, ClusterID: "c", Nodes: []NodeSpec{{ID: "agent", Materialize: &NodeMaterializationSpec{MCPServers: []MCPServerSpec{{
			Name: "docs", Type: "http", URL: "https://gateway.test" + tc.endpoint, Headers: map[string]string{"Authorization": tc.auth},
		}}}}}}
		secrets := &PostgresSecretStore{query: &fakeSecretPG{rows: make(map[string]storedSecretRow)}, cipher: newTestSecretCipher(t)}
		if err := secrets.SaveRunSecrets(t.Context(), spec); err != nil {
			t.Fatal(err)
		}
		redacted := spec.RedactedCopy()
		if err := secrets.HydrateRunSpec(t.Context(), &redacted); err != nil {
			t.Fatal(err)
		}
		rec := RunRecord{WorkspaceID: "ws", RunID: "run", Domain: tc.domain, Spec: redacted}
		opts := approvalOptions(t, NewMemoryStore(), rec, 1)
		_, revoke, err := setupNodeLeases(&opts)
		if revoke != nil {
			revoke()
		}
		if tc.reject != errors.Is(err, ErrInvalidSpec) || (!tc.reject && err != nil) {
			t.Fatalf("%s %s got err=%v, want rejection=%v", tc.domain, tc.endpoint, err, tc.reject)
		}
	}
}

func TestApprovalRequiresMaterializedServer(t *testing.T) {
	const alias = "mcp/docs@1.0.0"
	policy := &ToolPolicySet{Default: ToolPolicyAsk}
	node := NodeSpec{
		ID:           "agent",
		ToolPolicies: &ToolPolicySet{Servers: map[string]*ToolPolicySet{alias: policy, "docs": policy, "other": policy}},
		Materialize:  &NodeMaterializationSpec{MCPServers: []MCPServerSpec{{Name: "docs"}, {Name: "fusion-managed"}}},
	}
	check := func(name, want string) {
		t.Helper()
		response, pending, err := askPermission(RemoteACPOptions{Node: node}, name, "{}")
		if err != nil || response != "no" || (pending == nil) != (want == "") || (pending != nil && pending.ToolName != want) {
			t.Fatalf("target %s got %s pending=%v err=%v", name, response, pending, err)
		}
	}
	check("mcp__"+alias+"__write", "")
	check("mcp__docs__write", "docs:write")
	check("write", "docs:write")
	node.Materialize.MCPServers = append(node.Materialize.MCPServers, MCPServerSpec{Name: "other"})
	check("write", "")
}

func testExpiredApproval(t *testing.T, store Store, rec RunRecord) {
	t.Helper()
	now := time.Now()
	expired := &ToolApprovalRequest{ApprovalID: "expired", NodeID: "agent", ToolName: "docs:write", Attempt: 1}
	if err := store.SuspendWaitingRun(t.Context(), "ws", "run", rec.WriterEpoch, SuspendParams{
		Result: rec.Result, WaitKind: WaitKindApproval, PendingApproval: expired,
		SuspendedAt: now.Add(-time.Hour), WaitExpiresAt: now.Add(-time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	if _, won, err := store.ResolveToolApproval(t.Context(), "ws", "run", "expired", rec.WaitRevision+1, ToolApprovalDecision{Approved: true}); won || !errors.Is(err, ErrApprovalConflict) {
		t.Fatalf("expired approval won=%v err=%v", won, err)
	}
}
