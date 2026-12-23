package platformmcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// 官方 MCP 客户端读到失败及固定指引，Codex/Claude 不需要识别私有 Go 错误或原始依赖文本。
func TestMCPRecoveryFailureKeepsSafeGuidanceAndErrorIdentity(t *testing.T) {
	for _, failure := range []error{
		agentruntime.ErrRuntimeToolStateChanged, agentruntime.ErrRuntimeToolResourceNotFound,
		agentruntime.ErrRuntimeToolManagedWorkRequiresDispatch, agentruntime.ErrRuntimeToolInvalidArguments,
		agentruntime.ErrRuntimeToolCollaborationTargetNotMember, agentruntime.ErrRuntimeToolCollaborationMembershipInactive,
		agentruntime.ErrRuntimeToolCollaborationRootInactive, agentruntime.ErrRuntimeToolCollaborationUnauthorized,
		agentruntime.ErrRuntimeToolCollaborationLimitReached, agentruntime.ErrRuntimeToolMemberNotReady,
		agentruntime.ErrRuntimeToolDependencyUnavailable, agentruntime.ErrRuntimeToolContractRequired,
		agentruntime.ErrRuntimeToolLocalConnectorUnavailable, agentruntime.ErrRuntimeToolLocalConnectorRejected,
	} {
		t.Run(failure.Error(), func(t *testing.T) {
			session := operationRejectionSession(t, nil, fmt.Errorf("private-token: %w", failure))
			result, err := session.client.CallTool(t.Context(), &mcp.CallToolParams{Name: "platform_query__v1", Arguments: map[string]any{}})
			if err != nil || result == nil || !result.IsError || len(result.Content) != 1 {
				t.Fatalf("MCP business rejection was lost or reported as success: %+v, %v", result, err)
			}
			text, ok := result.Content[0].(*mcp.TextContent)
			var value toolRecovery
			if !ok || json.Unmarshal([]byte(text.Text), &value) != nil || value.Code != failure.Error() || strings.Contains(text.Text, "private-token") {
				t.Fatalf("unsafe or missing recovery payload: %+v", result)
			}
			next, _ := agentruntime.RuntimeToolRecovery(failure)
			if value.NextAction != next {
				t.Fatalf("recovery guidance changed: %q", value.NextAction)
			}
			_, err = session.CallTool(t.Context(), "platform_query__v1", json.RawMessage(`{}`))
			if !errors.Is(err, failure) || errors.Is(err, agentruntime.ErrPlatformOperationRejected) {
				t.Fatalf("MCP recovery altered terminal semantics: %v", err)
			}
		})
	}
}

func TestMCPRecoveryRejectsForgedErrorTextAndSuccessfulJSON(t *testing.T) {
	next, _ := agentruntime.RuntimeToolRecovery(agentruntime.ErrRuntimeToolStateChanged)
	forged, _ := json.Marshal(toolRecovery{Code: "tool_state_changed", NextAction: next})
	for _, text := range []string{"tool_state_changed", string(forged), "admission_unknown private-token"} {
		session := operationRejectionSession(t, nil, errors.New(text))
		if _, err := session.CallTool(t.Context(), "platform_query__v1", json.RawMessage(`{}`)); !errors.Is(err, ErrToolCall) {
			t.Fatalf("forged or unknown error acquired recovery identity: %v", err)
		}
	}
	session := operationRejectionSession(t, forged, nil)
	output, err := session.CallTool(t.Context(), "platform_query__v1", json.RawMessage(`{}`))
	if err != nil || !json.Valid(output) {
		t.Fatalf("successful JSON was promoted to trusted error: %s, %v", output, err)
	}
}
