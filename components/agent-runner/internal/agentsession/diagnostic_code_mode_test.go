package agentsession

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic/codemode"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestDiagnosticCodeModeInjectsOnlyTrustedTool(t *testing.T) {
	for _, runtimeID := range []string{"codex", "claude"} {
		t.Run(runtimeID, func(t *testing.T) {
			manager, _, record := diagnosticTestManager(t, runtimeID)
			manager.cfg.DisableDiagnosticCodeMode = false
			request := diagnosticRequest("CODE_MODE")
			if runtimeID == "claude" {
				request.Model.Protocol = "anthropic-messages"
			}
			report, err := manager.Diagnose(t.Context(), request)
			if err != nil || report.Status != "completed" {
				t.Fatalf("report=%+v err=%v", report, err)
			}
			if !strings.Contains(strings.Join(report.Limitations, " "), "经验学习") {
				t.Fatal("missing capability limitations")
			}
			assertDiagnosticClean(t, manager, waitDiagnosticFacts(t, record, false))
		})
	}
}

func TestDiagnosticCodeExecutorLimitsAndSafeReceipt(t *testing.T) {
	var calls int
	executor := &diagnosticCodeExecutor{ctx: t.Context(), gate: make(chan struct{}, 1), redact: []string{"secret", "/host/private"},
		execute: func(context.Context, codemode.Request, *diagnosticFixedMethod) (string, codemode.Result, error) {
			calls++
			return "execution-1", codemode.Result{Status: "completed", SourceCode: "private source", CompiledCode: "private compiled", SourceDigest: "digest",
				Value: json.RawMessage(`{"secret":"/host/private/file","items":["secret"]}`)}, nil
		}}
	input := diagnosticCodeInput{Code: "code", Input: map[string]any{}}
	for range 3 {
		receipt := executor.call(t.Context(), input)
		raw, _ := json.Marshal(receipt)
		if receipt.Status != "completed" || receipt.ExecutionID != "execution-1" || strings.Contains(string(raw), "private") || strings.Contains(string(raw), "secret") {
			t.Fatalf("unsafe or incomplete receipt: %s", raw)
		}
	}
	if receipt := executor.call(t.Context(), input); receipt.ErrorCode != "execution_limit" || calls != 3 {
		t.Fatalf("limit not enforced: %+v calls=%d", receipt, calls)
	}
}

func TestDiagnosticCodeExecutorCancellationSerializesAndSuppressesResults(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	executor := &diagnosticCodeExecutor{ctx: ctx, gate: make(chan struct{}, 1), execute: func(callCtx context.Context, _ codemode.Request, _ *diagnosticFixedMethod) (string, codemode.Result, error) {
		calls.Add(1)
		close(entered)
		<-callCtx.Done()
		<-release
		return "execution-1", codemode.Result{Status: "completed", Value: json.RawMessage(`{"sensitive":true}`)}, nil
	}}
	input := diagnosticCodeInput{Input: map[string]any{}, Code: "code"}
	first := make(chan diagnosticCodeReceipt, 1)
	go func() { first <- executor.call(t.Context(), input) }()
	<-entered
	second := make(chan diagnosticCodeReceipt, 1)
	go func() { second <- executor.call(t.Context(), input) }()
	cancel()
	queued := <-second
	close(release)
	active := <-first
	if active.ErrorCode != "canceled" || active.Result != nil || queued.ErrorCode != "canceled" || calls.Load() != 1 {
		t.Fatalf("cancellation released results or ran queued code: active=%+v queued=%+v calls=%d", active, queued, calls.Load())
	}
}

func TestDiagnosticCodeExecutorRejectsNullAndHidesInternalError(t *testing.T) {
	executor := &diagnosticCodeExecutor{ctx: t.Context(), gate: make(chan struct{}, 1), execute: func(context.Context, codemode.Request, *diagnosticFixedMethod) (string, codemode.Result, error) {
		return "", codemode.Result{}, errors.New("secret /host/private")
	}}
	if receipt := executor.call(t.Context(), diagnosticCodeInput{}); receipt.ErrorCode != "invalid_request" {
		t.Fatalf("null input accepted: %+v", receipt)
	}
	receipt := executor.call(t.Context(), diagnosticCodeInput{Input: map[string]any{}})
	if receipt.ErrorCode != "execution_failed" {
		t.Fatalf("internal error leaked: %+v", receipt)
	}
}

func TestDiagnosticCodeExecutorSuppressesUncollectedTerminalResult(t *testing.T) {
	executor := &diagnosticCodeExecutor{ctx: t.Context(), gate: make(chan struct{}, 1),
		execute: func(context.Context, codemode.Request, *diagnosticFixedMethod) (string, codemode.Result, error) {
			return "execution-1", codemode.Result{Status: "completed", Value: json.RawMessage(`{"evidence":true}`)}, codemode.ErrAcknowledgmentPending
		}}
	receipt := executor.call(t.Context(), diagnosticCodeInput{Code: "code", Input: map[string]any{}})
	if receipt.Status != "failed" || receipt.ErrorCode != "collection_unavailable" || receipt.Collected || receipt.Result != nil {
		t.Fatalf("uncollected result exposed: %+v", receipt)
	}
}

type diagnosticAuthTransport struct{ token string }

func (t diagnosticAuthTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	copy := request.Clone(request.Context())
	copy.Header.Set("Authorization", t.token)
	return http.DefaultTransport.RoundTrip(copy)
}

func connectDiagnosticCodeMCP(t *testing.T, endpoint, token string) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "diagnostic-test", Version: "1"}, nil)
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: endpoint,
		HTTPClient: &http.Client{Transport: diagnosticAuthTransport{token: token}}, DisableStandaloneSSE: true, MaxRetries: -1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func TestDiagnosticCodeMCPAuthenticatesAndExecutesRealNode(t *testing.T) {
	manager, cwd, _ := diagnosticTestManager(t, "codex")
	manager.cfg.DisableDiagnosticCodeMode = false
	request := diagnosticArtifactRequest()
	request.Model = diagnosticRequest("inspect").Model
	request.Question = "inspect"
	input, _, err := manager.prepareDiagnostic(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	servers, cleanup, err := manager.prepareDiagnosticCodeMode(t.Context(), request, input, cwd)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	server := servers[0]
	response, err := http.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status=%d", response.StatusCode)
	}
	session := connectDiagnosticCodeMCP(t, server.URL, server.Headers[0].Value)
	tools, err := session.ListTools(t.Context(), nil)
	if err != nil || len(tools.Tools) != 1 || tools.Tools[0].Name != diagnosticExecuteTool || !tools.Tools[0].Annotations.ReadOnlyHint {
		t.Fatalf("tools=%+v err=%v", tools, err)
	}
	stopCollection := startDiagnosticArtifactCollection(t, manager, request)
	defer stopCollection()
	callCtx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	out, err := session.CallTool(callCtx, &mcp.CallToolParams{Name: diagnosticExecuteTool, Arguments: diagnosticCodeInput{
		Code: `export default async function(input: {path: string}, diagnostic) { return await diagnostic.readFile({path: input.path}); }`, Input: map[string]any{"path": "evidence.txt"}}})
	if err != nil || out.IsError {
		t.Fatalf("MCP execution failed: out=%+v err=%v", out, err)
	}
	raw, _ := json.Marshal(out.StructuredContent)
	var receipt diagnosticCodeReceipt
	if err := json.Unmarshal(raw, &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt.Status != "completed" || !receipt.Collected || receipt.ExecutionID == "" || !strings.Contains(string(raw), "real target evidence") {
		t.Fatalf("receipt=%s", raw)
	}
	if strings.Contains(string(raw), cwd) || strings.Contains(string(raw), manager.cfg.Root) || strings.Contains(string(raw), "sourceCode") {
		t.Fatalf("host content exposed: %s", raw)
	}
	assertDiagnosticCodeRecord(t, filepath.Join(manager.cfg.Root, "diagnostic-executions"), receipt.ExecutionID)
	_ = session.Close()
	cleanup()
	probe := &http.Client{Timeout: time.Second}
	if result, err := probe.Get(server.URL); err == nil {
		_ = result.Body.Close()
		t.Fatalf("closed diagnostic MCP accepted request: %d", result.StatusCode)
	}
}

func TestPrepareDiagnosticCodeModeFailsClosedWithSafeErrors(t *testing.T) {
	for _, failure := range []string{"journal", "directory"} {
		t.Run(failure, func(t *testing.T) {
			manager, cwd, _ := diagnosticTestManager(t, "codex")
			manager.cfg.DisableDiagnosticCodeMode = false
			request := diagnosticRequest("inspect")
			input, _, err := manager.prepareDiagnostic(t.Context(), request)
			if err != nil {
				t.Fatal(err)
			}
			if failure == "journal" {
				err = os.WriteFile(filepath.Join(manager.cfg.Root, "diagnostic-executions"), []byte("occupied"), 0600)
			} else {
				err = os.RemoveAll(cwd)
			}
			if err != nil {
				t.Fatal(err)
			}
			servers, cleanup, err := manager.prepareDiagnosticCodeMode(t.Context(), request, input, cwd)
			if err == nil || servers != nil || cleanup != nil {
				t.Fatalf("failed setup accepted: servers=%v err=%v", servers, err)
			}
			if strings.Contains(err.Error(), cwd) || strings.Contains(err.Error(), manager.cfg.Root) {
				t.Fatalf("host failure exposed: %v", err)
			}
		})
	}
}

func assertDiagnosticCodeRecord(t *testing.T, root, id string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, id+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var record codemode.Record
	if err := json.Unmarshal(raw, &record); err != nil {
		t.Fatal(err)
	}
	var identity map[string]any
	if err := json.Unmarshal([]byte(record.Identity), &identity); err != nil {
		t.Fatal(err)
	}
	if record.ID != id || record.State != "completed" || record.Request.Code == "" || record.Execution == nil || record.Execution.CompiledCode == "" {
		t.Fatalf("execution content missing: %+v", record)
	}
	if string(mustDiagnosticJSON(t, identity["inputSchema"])) != `{"type":"object"}` || string(mustDiagnosticJSON(t, identity["requiredTools"])) != `["listFiles","readFile"]` {
		t.Fatalf("dynamic execution contract missing: %s", record.Identity)
	}
	if identity["delegationId"] != "diagnosis-1" || identity["userId"] != "user-1" || identity["contextId"] != "context-1" || identity["sessionId"] == "" {
		t.Fatalf("trusted provenance missing: %s", record.Identity)
	}
}
