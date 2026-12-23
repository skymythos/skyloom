package cliaccess

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	agentbot "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func TestTaskCLIClientBindsSelectionAndRejectsResponses(t *testing.T) {
	scope := runnerv1.TaskCLIRequest{TaskID: "task", WorkNodeID: "read", Attempt: 2, RuntimeGeneration: 3, ExecutionGeneration: 4}
	connection := agentbot.LarkCLIConnection{ID: "selected", Provider: "lark", AppID: "app", ExternalSubject: "owner", ExternalTenantID: "tenant", URL: "https://proxy.test/lease", Token: "lease-private", GrantedScopes: []string{"docx:document:readonly"}}
	for _, mode := range []string{"ok", "wrong-connection", "redirect", "denied", "oversize", "trailing-json", "unknown-field"} {
		t.Run(mode, func(t *testing.T) {
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("redirect leaked parent bearer") }))
			defer target.Close()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var got runnerv1.TaskCLIRequest
				if json.NewDecoder(r.Body).Decode(&got) != nil || got.WorkspaceID != "workspace" || got.TaskID != scope.TaskID || got.Attempt != 2 || r.Header.Get("Authorization") != "Bearer parent-only" {
					t.Error("execution identity lost")
				}
				c := connection
				switch mode {
				case "redirect":
					http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
					return
				case "denied":
					http.Error(w, "parent-only", http.StatusForbidden)
					return
				case "oversize":
					_, _ = w.Write([]byte(strings.Repeat("x", 65537)))
					return
				case "wrong-connection":
					c.ID = "other"
				case "unknown-field":
					_, _ = w.Write([]byte(`[{"unknown":"parent-only"}]`))
					return
				}
				_ = json.NewEncoder(w).Encode([]agentbot.LarkCLIConnection{c})
				if mode == "trailing-json" {
					_, _ = w.Write([]byte(`{}`))
				}
			}))
			defer server.Close()
			client := Client{Endpoint: server.URL, Bearer: "parent-only", ConnectionID: "selected", WorkspaceID: "workspace"}
			rows, err := client.Resolve(t.Context(), scope)
			if mode == "ok" {
				if err != nil || len(rows) != 1 || rows[0].Token != "lease-private" {
					t.Fatalf("valid lease rejected: %v", err)
				}
			} else if err == nil || strings.Contains(err.Error(), "parent-only") {
				t.Fatal("unsafe response accepted or secret exposed")
			}
		})
	}
}

func TestPersonalConnectionsResponse(t *testing.T) {
	connection := agentbot.LarkCLIConnection{ID: "one", Provider: "feishu", AppID: "app", ExternalSubject: "owner", ExternalTenantID: "tenant", URL: "https://proxy.test/lease", Token: "lease", GrantedScopes: []string{"docx:document:readonly"}}
	other := connection
	other.ID = "two"
	for _, rows := range [][]agentbot.LarkCLIConnection{{}, {connection}, {connection, other}} {
		raw, _ := json.Marshal(rows)
		got, err := decodeConnections(strings.NewReader(string(raw)), "")
		if err != nil || len(got) != len(rows) {
			t.Fatalf("personal connections = %v, %v", got, err)
		}
		if len(rows) != 1 {
			if _, err := decodeConnections(strings.NewReader(string(raw)), "one"); err == nil {
				t.Fatal("legacy selection accepted another set")
			}
		}
	}
	for _, rows := range [][]agentbot.LarkCLIConnection{{connection, connection}, {{ID: "bad"}}} {
		raw, _ := json.Marshal(rows)
		if _, err := decodeConnections(strings.NewReader(string(raw)), ""); err == nil {
			t.Fatal("invalid connections accepted")
		}
	}
}
