package agentsservice

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func TestRemoteToolSyncUsesRunScopedAuthenticatedCursor(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/automation/runs/run/tools" || r.URL.Query().Get("workspaceId") != "w" || r.URL.Query().Get("after") != "17" || r.Header.Get("Authorization") != "Bearer worker-token" {
			t.Error(r.URL, r.Header.Get("Authorization"))
			w.WriteHeader(400)
			return
		}
		_ = json.NewEncoder(w).Encode(automation.ToolSyncPage{Calls: []automation.ToolCall{{ID: "call", Sequence: 18}}, Next: 18})
	}))
	defer server.Close()
	worker := RemoteWorker{Endpoints: map[string]WorkerEndpoint{"w": {URL: server.URL, Token: "worker-token"}}, Client: server.Client()}
	page, err := worker.ToolCalls(t.Context(), "w", "run", 17)
	if err != nil || page.Next != 18 || len(page.Calls) != 1 {
		t.Fatal(page, err)
	}
	if _, err = worker.ToolCalls(t.Context(), "other", "run", 0); err == nil {
		t.Fatal("unknown workspace")
	}
}
