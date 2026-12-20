package agentconversation

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func callScopedMCPRequest(t *testing.T, endpoint native.MCPServer, tool string, arguments any, spoof string) {
	t.Helper()
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 42, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": arguments}})
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, endpoint.URL, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	request.Header.Set("MCP-Protocol-Version", "2025-03-26")
	request.Header.Set("X-Fusion-MCP-Request-ID", spoof)
	for _, header := range endpoint.Headers {
		request.Header.Set(header.Name, header.Value)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if e := response.Body.Close(); e != nil {
			t.Error(e)
		}
	}()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || strings.Contains(string(data), `"isError":true`) || strings.Contains(string(data), `"error":`) {
		t.Fatalf("MCP response: %d %s", response.StatusCode, data)
	}
}

func TestLocalSessionRequestIDsScopedByEndpoint(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	_, parent, _ := threadFixture(t, store)
	turn := parentThreadSource(t, store, parent)
	var allowed atomic.Bool
	allowed.Store(true)
	run := native.RunRequest{WorkspaceID: parent.WorkspaceID, ConversationID: parent.ID, TurnID: turn.ID, RuntimeGeneration: 7, SessionTools: &native.SessionTools{Version: native.SessionToolsProjectVersion, Tools: []string{native.SessionToolPresentUI, native.SessionToolProjectMemoryRecall}, Authorization: sessionToolAuthorization(t, &allowed)}}
	server := &Server{store: store, generation: 7}
	request, closeTools, err := server.openLocalSessionTools(t.Context(), run)
	if err != nil {
		t.Fatal(err)
	}
	defer closeTools()
	endpoints := map[string]native.MCPServer{}
	for _, endpoint := range request.MCPServers {
		endpoints[endpoint.Name] = endpoint
	}
	if len(endpoints) != 2 {
		t.Fatalf("endpoints: %+v", endpoints)
	}
	presentation := map[string]any{"schemaVersion": "fusion.ui/1", "catalogVersion": "fusion.console/1", "spec": map[string]any{"root": map[string]any{"component": "Summary", "key": "root", "props": map[string]any{"title": "Title", "text": "Text"}}}}
	callScopedMCPRequest(t, endpoints[native.SessionToolsServerName], native.SessionToolPresentUI, presentation, "spoof-first")
	callScopedMCPRequest(t, endpoints[projectSessionServerName], native.SessionToolProjectMemoryRecall, map[string]any{}, "spoof-first")
	callScopedMCPRequest(t, endpoints[native.SessionToolsServerName], native.SessionToolPresentUI, presentation, "spoof-other")
	events, err := store.Events(t.Context(), parent.WorkspaceID, parent.ID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	type counts struct{ start, end int }
	calls := map[string]counts{}
	for _, event := range events {
		if event.Type != api.RuntimeUsageEventType {
			continue
		}
		var usage native.RuntimeUsageEvent
		if err = json.Unmarshal(event.Data, &usage); err != nil {
			t.Fatal(err)
		}
		c := calls[usage.CallID]
		switch usage.Kind {
		case native.RuntimeUsageMCPStart:
			c.start++
		case native.RuntimeUsageMCPEnd:
			c.end++
		}
		calls[usage.CallID] = c
	}
	if len(calls) != 2 {
		t.Fatalf("same request ID produced incorrect call IDs: %+v", calls)
	}
	seen := map[counts]bool{}
	for id, c := range calls {
		if id == "" {
			t.Fatal("empty call ID")
		}
		seen[c] = true
	}
	if !seen[counts{2, 2}] || !seen[counts{1, 1}] {
		t.Fatalf("unstable IDs or unmatched usage events: %+v", calls)
	}
}
