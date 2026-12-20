package acpdriver

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	runner "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/cliaccess"
	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	agentbot "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestTaskCLIUsesOnlySelectedLeaseAndRedactsEvents(t *testing.T) {
	connection := agentbot.LarkCLIConnection{ID: "conn-a", Provider: "lark", AppID: "app-a", ExternalSubject: "user-a", ExternalTenantID: "tenant-a", URL: "https://cp.example.test/cli/lease", Token: "cli-lease-private", GrantedScopes: []string{"docx:document:readonly"}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var scope runner.TaskCLIRequest
		if err := json.NewDecoder(r.Body).Decode(&scope); err != nil {
			t.Error(err)
		}
		if connection.Token == "fresh-followup-token" && (scope.SessionID != "old" || scope.MessageID != "followup") {
			t.Error("continuation lost queue scope")
		}
		_ = json.NewEncoder(w).Encode([]agentbot.LarkCLIConnection{connection})
	}))
	defer server.Close()
	d := &Driver{config: Config{TaskCLI: &cliaccess.Client{Endpoint: server.URL, Bearer: "parent-only", ConnectionID: connection.ID, WorkspaceID: "ws"}}}
	request := dagrun.StageRequest{TaskID: "task", Stage: dagrun.Stage{ID: "read"}, Attempt: 1, RuntimeGeneration: 2, ExecutionGeneration: 3}
	home := t.TempDir()
	env, err := d.taskCLIEnvironment(t.Context(), request, "pi", []string{"HOME=" + home})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(env, "\n"), "FUSION_LARK_CLI_CONNECTION_ID="+connection.ID) {
		t.Fatal("selection missing")
	}
	if _, err := os.Stat(filepath.Join(home, ".pi", "agent", "skills", "skymythos-connector-authorization", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, ".pi", "agent", "skills", "lark-doc", "SKILL.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("lark-doc must not be materialized on disk: err=%v", err)
	}
	event := d.sanitizeCLIEvent(dagrun.Event{Message: connection.Token, Summary: connection.URL, Data: json.RawMessage(`{"token":"` + connection.Token + `"}`)})
	encoded, _ := json.Marshal(event)
	if strings.Contains(string(encoded), connection.Token) || strings.Contains(string(encoded), connection.URL) || !json.Valid(event.Data) {
		t.Fatal("lease escaped event redaction")
	}
	if strings.Contains(d.SanitizeDiagnosticLog(connection.Token), connection.Token) {
		t.Fatal("lease escaped diagnostic redaction")
	}
	request.Continuation = &dagrun.SessionContinuation{NativeSessionID: "old"}
	request.SessionMessageID = "followup"
	oldToken := connection.Token
	connection.Token = "fresh-followup-token"
	env, err = d.taskCLIEnvironment(t.Context(), request, "pi", env)
	if err != nil || strings.Contains(strings.Join(env, "\n"), oldToken) || !strings.Contains(strings.Join(env, "\n"), connection.Token) {
		t.Fatalf("continuation must obtain a fresh selected lease: %v", err)
	}
	d.config.TaskCLI = nil
	env, err = d.taskCLIEnvironment(t.Context(), request, "pi", nil)
	if err != nil || strings.Contains(strings.Join(env, "\n"), connection.Token) {
		t.Fatal("unselected task inherited credential")
	}
}

func TestTaskCLIDiscoversPersonalConnectionsWithoutSelection(t *testing.T) {
	rows := []agentbot.LarkCLIConnection{{ID: "conn-a", Provider: "lark", AppID: "app-a", ExternalSubject: "user-a", ExternalTenantID: "tenant-a", URL: "https://cp.example.test/cli/lease", Token: "cli-lease-private", GrantedScopes: []string{"docx:document:readonly"}}}
	other := rows[0]
	other.ID = "another"
	rows = append(rows, other)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(rows) }))
	defer server.Close()
	d := &Driver{config: Config{TaskCLI: &cliaccess.Client{Endpoint: server.URL, Bearer: "parent", WorkspaceID: "ws"}}}
	request := dagrun.StageRequest{TaskID: "task", Stage: dagrun.Stage{ID: "read"}, Attempt: 1, RuntimeGeneration: 1, ExecutionGeneration: 1}
	home := t.TempDir()
	env, err := d.taskCLIEnvironment(t.Context(), request, "pi", []string{"HOME=" + home, "FUSION_LARK_CLI_CONNECTION_ID=other-user"})
	if err != nil {
		t.Fatal(err)
	}
	if got := envValue(env, "FUSION_LARK_CLI_CONNECTION_ID"); got != "" {
		t.Fatalf("implicit choice = %s", got)
	}
	if !strings.Contains(envValue(env, "FUSION_LARK_CLI_CONNECTIONS"), "another") {
		t.Fatal("personal connections missing")
	}
	rows = nil
	env, err = d.taskCLIEnvironment(t.Context(), request, "pi", env)
	if err != nil || envValue(env, "FUSION_LARK_CLI_CONNECTIONS") != "" {
		t.Fatal("unconnected task inherited a lease", err)
	}
}

func envValue(environment []string, name string) string {
	for _, entry := range environment {
		if value, ok := strings.CutPrefix(entry, name+"="); ok {
			return value
		}
	}
	return ""
}
