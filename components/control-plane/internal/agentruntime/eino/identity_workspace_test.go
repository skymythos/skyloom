package eino

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
)

func TestRuntimeToolWorkspaceFollowsAllRegisteredScopes(t *testing.T) {
	definition := agentruntime.RuntimeToolDefinition{Kind: agentruntime.RuntimeToolQuery, Name: "identity_query", Version: "v1", Scope: agentruntime.RuntimeToolScopeIdentity, Description: "query", InputSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 1024}
	tools, err := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{definition}, agentruntime.RuntimeToolExecutorFunc(func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		return json.RawMessage(`{}`), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	workspace := definition
	workspace.Scope = ""
	for _, test := range []struct {
		name    string
		request agentruntime.RuntimeRequest
		want    bool
	}{
		{"local identity", agentruntime.RuntimeRequest{AdditionalTools: tools}, true},
		{"remote identity", agentruntime.RuntimeRequest{ToolDefinitions: []agentruntime.RuntimeToolDefinition{definition}}, true},
		{"remote mixed scopes", agentruntime.RuntimeRequest{ToolDefinitions: []agentruntime.RuntimeToolDefinition{definition, workspace}}, false},
		{"local plus remote workspace", agentruntime.RuntimeRequest{AdditionalTools: tools, ToolDefinitions: []agentruntime.RuntimeToolDefinition{workspace}}, false},
		{"bound workspace", agentruntime.RuntimeRequest{WorkspaceID: "workspace", ToolDefinitions: []agentruntime.RuntimeToolDefinition{workspace}}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := validToolWorkspace(test.request); got != test.want {
				t.Fatalf("got=%v want=%v", got, test.want)
			}
		})
	}
}
