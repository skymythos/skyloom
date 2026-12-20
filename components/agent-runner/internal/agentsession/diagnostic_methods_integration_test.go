package agentsession

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic/codemode"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestDiagnosticFixedMethodReusedAcrossIndependentSessions(t *testing.T) {
	manager, cwd, _ := diagnosticTestManager(t, "codex")
	manager.cfg.DisableDiagnosticCodeMode = false
	script := diagnosticTestFixedMethod()
	previousID := ""
	for _, delegation := range []string{"diagnosis-1", "diagnosis-2"} {
		request := diagnosticArtifactRequest()
		request.Model = diagnosticRequest("inspect").Model
		request.Question = "inspect"
		request.DelegationID = delegation
		request.Methods = []sandboxdiagnostic.ExecutableScript{script}
		receipt := executeDiagnosticFixedMethod(t, manager, request, cwd, script.ID)
		if receipt.Status != "completed" || !receipt.Collected || receipt.MethodID != script.ID || receipt.MethodRevision != script.Revision || !strings.Contains(string(mustDiagnosticJSON(t, receipt.Result)), "real target evidence") {
			t.Fatalf("fixed method not actually reused: %+v", receipt)
		}
		if receipt.ExecutionID == previousID {
			t.Fatal("method reuse repeated an old execution identity")
		}
		previousID = receipt.ExecutionID
		raw, err := os.ReadFile(filepath.Join(manager.cfg.Root, "diagnostic-executions", receipt.ExecutionID+".json"))
		if err != nil {
			t.Fatal(err)
		}
		var record codemode.Record
		if json.Unmarshal(raw, &record) != nil || record.Request.Code != script.Code || record.Execution.SourceDigest != script.SourceDigest {
			t.Fatal("executed source differs from selected revision")
		}
		var identity diagnosticArtifactIdentity
		if json.Unmarshal([]byte(record.Identity), &identity) != nil || identity.MethodID != script.ID || identity.MethodRevision != script.Revision || identity.MethodSourceDigest != script.SourceDigest {
			t.Fatalf("actual adoption proof missing: %s", record.Identity)
		}
		if string(identity.InputSchema) != string(script.InputSchema) || !slices.Equal(identity.RequiredTools, script.RequiredTools) {
			t.Fatalf("actual method contract missing: %s", record.Identity)
		}
	}
}

func executeDiagnosticFixedMethod(t *testing.T, manager *Manager, request sandboxdiagnostic.Request, cwd, methodID string) diagnosticCodeReceipt {
	t.Helper()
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
	defer func() { _ = session.Close() }()
	stopCollection := startDiagnosticArtifactCollection(t, manager, request)
	defer stopCollection()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for _, invalid := range []diagnosticCodeInput{
		{MethodID: methodID, Code: `export default()=>"replacement"`, Input: map[string]any{"path": "evidence.txt"}},
		{MethodID: methodID, Input: map[string]any{"path": 7}},
	} {
		denied, err := session.CallTool(ctx, &mcp.CallToolParams{Name: diagnosticExecuteTool, Arguments: invalid})
		if err != nil || denied.IsError {
			t.Fatalf("invalid method call failed at transport: %+v %v", denied, err)
		}
		var receipt diagnosticCodeReceipt
		if json.Unmarshal(mustDiagnosticJSON(t, denied.StructuredContent), &receipt) != nil || receipt.ErrorCode != "invalid_request" || receipt.ExecutionID != "" {
			t.Fatalf("invalid method executed: %+v", receipt)
		}
	}
	out, err := session.CallTool(ctx, &mcp.CallToolParams{Name: diagnosticExecuteTool, Arguments: diagnosticCodeInput{MethodID: methodID, Input: map[string]any{"path": "evidence.txt"}}})
	if err != nil || out.IsError {
		t.Fatalf("fixed method MCP call failed: %+v %v", out, err)
	}
	var receipt diagnosticCodeReceipt
	if err := json.Unmarshal(mustDiagnosticJSON(t, out.StructuredContent), &receipt); err != nil {
		t.Fatal(err)
	}
	return receipt
}

func mustDiagnosticJSON(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
