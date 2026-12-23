package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/mcp-gateway/internal/storage"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type countingStore struct {
	*storage.Memory
	mu   sync.Mutex
	keys map[string]bool
}

func newCountingStore() *countingStore {
	return &countingStore{Memory: storage.NewMemory(), keys: make(map[string]bool)}
}

func (s *countingStore) Put(ctx context.Context, key string, value json.RawMessage, version uint64) error {
	s.mu.Lock()
	s.keys[key] = true
	s.mu.Unlock()
	return s.Memory.Put(ctx, key, value, version)
}

func (s *countingStore) bindingCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	count := 0
	for k := range s.keys {
		if strings.HasPrefix(k, "binding:") {
			count++
		}
	}
	return count
}

type authRoundTripper struct {
	base   http.RoundTripper
	header string
}

func (rt authRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	cloned := req.Clone(req.Context())
	cloned.Header.Set("Authorization", rt.header)
	return rt.base.RoundTrip(cloned)
}

func TestGroupCollabBuiltinURLStatelessConcurrentRunsAndAllowPlaintextFalse(t *testing.T) {
	t.Parallel()
	mgmtToken := strings.Repeat("m", 40)
	signingKey := []byte(strings.Repeat("s", 32))

	var mu sync.Mutex
	seenRuns := make(map[string]string)

	cpMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+mgmtToken {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		scope, err := api.DecodeGroupRuntimeScopeHeader(r.Header.Get(api.GroupRuntimeScopeHeader))
		if err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == api.BuiltinGroupRosterPath:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"groupId": scope.GroupID,
				"runId":   scope.RunID,
			})
		case r.Method == http.MethodPost && r.URL.Path == api.BuiltinGroupStagedMemoriesPath:
			var body struct {
				Title string `json:"title"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			seenRuns[body.Title] = scope.RunID
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"runId": scope.RunID, "ok": true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer cpMock.Close()

	store := newCountingStore()
	strictPolicy := mcpendpoint.Policy{AllowPlaintext: false}

	gwMock := httptest.NewServer(nil)
	gwService, err := New(Config{
		Store:           store,
		ManagementToken: mgmtToken,
		BuiltinURL:      cpMock.URL + api.BuiltinPolicyPath,
		SigningKey:      signingKey,
		BaseURL:         gwMock.URL,
		Policy:          strictPolicy,
	})
	if err != nil {
		t.Fatal(err)
	}
	gwMock.Config.Handler = gwService.Handler()
	defer gwMock.Close()

	makeBinding := func(sessionID, runID, triggerMode string, allowedTools []string) api.BindingRequest {
		return api.BindingRequest{
			OwnerUserID:   "agent:fin-bot",
			WorkspaceID:   "ws-1",
			EnvironmentID: "group:grp-1",
			AssetID:       api.GroupCollabServerName,
			Version:       "1.0.0",
			Source: api.Source{
				Type:      "remote_mcp",
				URL:       "https://builtin.skymythos.internal/group-collab",
				Transport: "streamable-http",
				Auth:      api.Authentication{Type: api.AuthTypeBuiltinGroupCollab},
			},
			ScopedAllowedTools: allowedTools,
			ManagedScope: &api.ManagedToolScope{
				WorkspaceID:   "ws-1",
				SessionID:     sessionID,
				ServerName:    api.GroupCollabServerName,
				DefaultPolicy: "allow",
				GroupRuntimeScope: &api.GroupRuntimeScope{
					WorkspaceID: "ws-1",
					GroupID:     "grp-1",
					AgentKind:   "managed_agent",
					AgentID:     "fin-bot",
					RunID:       runID,
					TraceID:     "trace-" + runID,
					TriggerMode: triggerMode,
				},
			},
		}
	}

	interactiveTools := []string{api.ToolGroupRosterList, api.ToolGroupDelegateTask, api.ToolGroupDelegationStatus, api.ToolGroupSchedulePropose}
	scheduledTools := []string{api.ToolGroupRosterList, api.ToolGroupDelegationStatus, api.ToolGroupScheduleStageMemory}

	discInteractive, err := gwService.Discover(t.Context(), makeBinding("sess-i", "run-i", "interactive", interactiveTools))
	if err != nil || len(discInteractive.Tools) != 4 {
		t.Fatalf("interactive Discover = (%+v, %v)", discInteractive, err)
	}
	for _, tl := range discInteractive.Tools {
		if tl.Name == api.ToolGroupScheduleStageMemory {
			t.Fatal("stage_memory tool leaked into interactive group turn")
		}
	}

	prepAlpha, err := gwService.Prepare(t.Context(), makeBinding("sess-a", "run-alpha", "scheduled", scheduledTools))
	if err != nil {
		t.Fatal(err)
	}
	prepBeta, err := gwService.Prepare(t.Context(), makeBinding("sess-b", "run-beta", "scheduled", scheduledTools))
	if err != nil {
		t.Fatal(err)
	}
	if prepAlpha.ConnectionID != prepBeta.ConnectionID {
		t.Fatalf("expected single static connection ID per (workspace,agent,group), got %s vs %s", prepAlpha.ConnectionID, prepBeta.ConnectionID)
	}
	if store.bindingCount() != 1 {
		t.Fatalf("expected exactly 1 persisted binding row, got %d", store.bindingCount())
	}

	callStage := func(prep api.Prepared, title string) {
		client := &http.Client{Transport: authRoundTripper{base: http.DefaultTransport, header: prep.Headers["Authorization"]}}
		transport := &mcp.StreamableClientTransport{
			Endpoint:             prep.URL,
			HTTPClient:           client,
			DisableStandaloneSSE: true,
		}
		mcpSess, cErr := mcp.NewClient(&mcp.Implementation{Name: "runner", Version: "1"}, nil).Connect(t.Context(), transport, nil)
		if cErr != nil {
			t.Errorf("connect MCP: %v", cErr)
			return
		}
		defer func() { _ = mcpSess.Close() }()
		res, callErr := mcpSess.CallTool(t.Context(), &mcp.CallToolParams{
			Name:      api.ToolGroupScheduleStageMemory,
			Arguments: map[string]any{"title": title, "body": "summary"},
		})
		if callErr != nil || res.IsError {
			t.Errorf("CallTool(%s) = (%+v, %v)", title, res, callErr)
		}
	}

	var wg sync.WaitGroup
	wg.Go(func() { callStage(prepAlpha, "alpha-note") })
	wg.Go(func() { callStage(prepBeta, "beta-note") })
	wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	if seenRuns["alpha-note"] != "run-alpha" || seenRuns["beta-note"] != "run-beta" {
		t.Fatalf("concurrent run scopes raced or mismatched: %+v", seenRuns)
	}
}
