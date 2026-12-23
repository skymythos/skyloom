package eino

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestToolArgumentDiagnosticsAtRuntimeBoundary(t *testing.T) {
	const toolName = "get_task_status__v1"
	const privateValue = "private-argument-value"
	for _, test := range []struct {
		name, tool, arguments, issue string
		offset                       bool
	}{
		{"empty", toolName, "", "empty", false},
		{"too large", toolName, `{"secret":"` + strings.Repeat(privateValue, 2048) + `"}`, "too_large", false},
		{"invalid JSON", toolName, `{"secret":"` + privateValue + `",}`, "invalid_json", true},
		{"wrong object shape", toolName, `["` + privateValue + `"]`, "schema_mismatch", false},
		{"unknown name is not retained", privateValue, "{", "", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{"id": "resp_tool", "object": "response", "output": []any{map[string]any{"id": "fc_1", "type": "function_call", "status": "completed", "call_id": "call_1", "name": test.tool, "arguments": test.arguments}}})
			}))
			defer server.Close()
			executor := &queryToolExecutor{}
			runtime, _ := New()
			result, err := runtime.Run(t.Context(), queryRuntimeRequest(t, server.URL, executor, 2, 1, 1024, time.Second))
			if len(executor.calls) != 0 {
				t.Fatal("invalid arguments reached executor")
			}
			if test.issue == "" {
				if !errors.Is(err, ErrToolUnavailable) || result.Presentation.ToolArgumentFailure != nil {
					t.Fatalf("unexpected unknown tool failure: %#v %v", result.Presentation, err)
				}
			} else {
				d := result.Presentation.ToolArgumentFailure
				if !errors.Is(err, ErrInvalidRequest) || d == nil {
					t.Fatalf("missing diagnostics: %#v %v", result.Presentation, err)
				}
				if d.ToolName != toolName || d.Issue != test.issue || d.ArgumentBytes != len(test.arguments) || (d.JSONOffset > 0) != test.offset {
					t.Fatalf("diagnostics=%#v", d)
				}
				if result.Presentation.FailureReason != "invalid_tool_arguments" || result.Presentation.FailureStage != "tool_execution" {
					t.Fatalf("lost legacy boundary: %#v", result.Presentation)
				}
			}
			data, err := json.Marshal(result.Presentation)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(data), privateValue) {
				t.Fatal("private argument/name entered presentation")
			}
			if test.issue == "empty" && !strings.Contains(string(data), `"argumentBytes":0`) {
				t.Fatal("zero byte length omitted")
			}
		})
	}
}

func TestFailureReplacementClearsToolArgumentDiagnostics(t *testing.T) {
	p := toolArgumentFailure("registered__v1", "empty", 0, 0)
	p.Append("display reasoning", "trace-1")
	setFailure(&p, failurePresentation("model_request", "timeout", 0, "模型请求超时"))
	if p.ToolArgumentFailure != nil || p.Reasoning != "display reasoning" || len(p.TraceIDs) != 1 {
		t.Fatalf("presentation=%#v", p)
	}
}
