package agentsession

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic/codemode"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestDiagnosticCodeModeRedactsFileAndPlatformEvidenceBeforeJournal(t *testing.T) {
	manager, cwd, _ := diagnosticTestManager(t, "codex")
	manager.cfg.DisableDiagnosticCodeMode = false
	request := diagnosticRequest("inspect")
	request.Origin = diagnosticArtifactRequest().Origin
	request.Queries = diagnosticQueryFixture(t, func(context.Context, string, map[string]any) (map[string]any, error) {
		return map[string]any{"state": "failed", "note": "secret bridge-private-token"}, nil
	})
	if err := os.WriteFile(filepath.Join(cwd, "evidence.txt"), []byte("secret bridge-private-token"), 0600); err != nil {
		t.Fatal(err)
	}
	input, _, err := manager.prepareDiagnostic(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	servers, cleanup, err := manager.prepareDiagnosticCodeMode(t.Context(), request, input, cwd)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	session := connectDiagnosticCodeMCP(t, servers[0].URL, servers[0].Headers[0].Value)
	stopCollection := startDiagnosticArtifactCollection(t, manager, request)
	defer stopCollection()
	code := `export default async function(input, diagnostic) {
 const state = await diagnostic.inspectTask({});
 const logs = await diagnostic.taskLogs({source: "attempt_error"});
 const file = await diagnostic.readFile({path: "evidence.txt"});
 return {state, logs, file};
}`
	receipt := callDiagnosticProgram(t, session, code)
	if receipt.Status != "completed" {
		t.Fatalf("program failed: %+v", receipt)
	}
	assertDiagnosticJournalHasNoSecrets(t, manager, receipt.ExecutionID, request.Queries.URL)
	encoded, _ := json.Marshal(receipt)
	if strings.Contains(string(encoded), "secret") || strings.Contains(string(encoded), "bridge-private-token") || !strings.Contains(string(encoded), "[REDACTED]") {
		t.Fatalf("unredacted receipt: %s", encoded)
	}
	if !strings.Contains(diagnosticCodePrompt(request.Queries), "diagnostic.inspectTask") || strings.Contains(diagnosticCodePrompt(request.Queries), request.Queries.URL) {
		t.Fatal("SDK projection is missing or includes grant metadata")
	}
}

func TestDiagnosticCodeModeRejectsCredentialSourceAndRedactsComputedResult(t *testing.T) {
	manager, cwd, _ := diagnosticTestManager(t, "codex")
	manager.cfg.DisableDiagnosticCodeMode = false
	request := diagnosticRequest("inspect")
	request.Origin = diagnosticArtifactRequest().Origin
	input, _, err := manager.prepareDiagnostic(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	servers, cleanup, err := manager.prepareDiagnosticCodeMode(t.Context(), request, input, cwd)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	session := connectDiagnosticCodeMCP(t, servers[0].URL, servers[0].Headers[0].Value)
	stopCollection := startDiagnosticArtifactCollection(t, manager, request)
	defer stopCollection()
	denied := callDiagnosticProgram(t, session, `export default async function() { return "secret"; }`)
	if denied.Status != "failed" || denied.ExecutionID != "" {
		t.Fatalf("credential source was persisted: %+v", denied)
	}
	receipt := callDiagnosticProgram(t, session, `export default async function() { return ["sec", "ret"].join(""); }`)
	if receipt.Status != "completed" || receipt.Result != "[REDACTED]" {
		t.Fatalf("computed credential result exposed: %+v", receipt)
	}
	assertDiagnosticJournalHasNoSecrets(t, manager, receipt.ExecutionID, "")
}

func callDiagnosticProgram(t *testing.T, session *mcp.ClientSession, source string) diagnosticCodeReceipt {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	out, err := session.CallTool(ctx, &mcp.CallToolParams{Name: diagnosticExecuteTool,
		Arguments: diagnosticCodeInput{Code: source, Input: map[string]any{}}})
	if err != nil || out.IsError {
		t.Fatalf("program tool call failed: %+v %v", out, err)
	}
	raw, _ := json.Marshal(out.StructuredContent)
	var receipt diagnosticCodeReceipt
	if err := json.Unmarshal(raw, &receipt); err != nil {
		t.Fatal(err)
	}
	return receipt
}

func assertDiagnosticJournalHasNoSecrets(t *testing.T, manager *Manager, id, endpoint string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(manager.cfg.Root, "diagnostic-executions", id+".json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"secret", "bridge-private-token", endpoint} {
		if secret != "" && strings.Contains(string(raw), secret) {
			t.Fatalf("credential stored in journal: %s", raw)
		}
	}
}

func TestSanitizedFileQueryRemovesCredentialPrefixAtTruncation(t *testing.T) {
	_, cwd, _ := diagnosticTestManager(t, "codex")
	if err := os.WriteFile(filepath.Join(cwd, "logs"), []byte("visible secret"), 0600); err != nil {
		t.Fatal(err)
	}
	tools, cleanup, err := diagnosticCodeTools(t.Context(), diagnosticRequest("inspect"), cwd, []string{"secret"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	raw, err := tools["readFile"](t.Context(), json.RawMessage(`{"path":"logs","limit":10}`))
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Path      string `json:"path"`
		Text      string `json:"text"`
		Truncated bool   `json:"truncated"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	if !result.Truncated || result.Text != "visible " || result.Path != "logs" {
		t.Fatalf("credential prefix survived bounded query: %s", raw)
	}
}

func TestSanitizedDiagnosticQueryStopsOnCancellationAndHidesErrors(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	query := sanitizedDiagnosticTools(codemode.Tools{"readFile": func(context.Context, json.RawMessage) (json.RawMessage, error) {
		cancel()
		return json.RawMessage(`{"data":"secret"}`), nil
	}}, []string{"secret"})
	if result, err := query["readFile"](ctx, json.RawMessage(`{}`)); err == nil || result != nil {
		t.Fatal("canceled query published data")
	}
	request := diagnosticRequest("secret bridge-private-token")
	request.Queries = &sandboxdiagnostic.QueryBridge{URL: "http://127.0.0.1/private", Headers: map[string]string{"Authorization": "Bearer bridge-private-token"}}
	manager, _, _ := diagnosticTestManager(t, "codex")
	input, _, err := manager.prepareDiagnostic(t.Context(), request)
	if err != nil || strings.Contains(input.Prompt, "bridge-private-token") || strings.Contains(input.Prompt, request.Queries.URL) || strings.Contains(input.Prompt, "secret") {
		t.Fatalf("grant metadata entered prompt: %s %v", input.Prompt, err)
	}
}
