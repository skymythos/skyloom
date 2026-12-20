package flowplanner

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceeino "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/eino"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
)

type diagnosticToolError string

func (e diagnosticToolError) Error() string                 { return "private-storage-message" }
func (e diagnosticToolError) PlanningFailureReason() string { return string(e) }

// 通过真实 RPC/Eino 工具回调，验证远端的通用失败不会覆盖控制面已取得的安全原因。
func TestPlanningToolFailureDiagnosticsSurviveRemoteRuntime(t *testing.T) {
	for _, reason := range []string{"asset_digest_changed", "asset_not_found", "invalid_asset_reference", "asset_access_denied", "private-unknown-reason"} {
		t.Run(reason, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				writePlanningOpenAIResponsesToolStream(w, "call-1", "worknode_get__v1", "{}")
			}))
			defer server.Close()
			runtime, err := workspaceeino.NewOpenAIResponses()
			if err != nil {
				t.Fatal(err)
			}
			session := newPlanningBudgetSession(newGenerationDiscoveryTestSession(func(agentruntime.RuntimeToolCall) (json.RawMessage, error) { return nil, diagnosticToolError(reason) }), "workspace-a", 0)
			request := runtimeAgentRequest().Request
			turn := &planningTurn{agent: &RuntimeAgent{runtime: remotePlanningRuntime(t, runtime)}, request: request, tools: session, model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: server.URL, APIKey: "fixture-secret", Model: "fixture-model", Capabilities: modelv1.Capabilities{MaxOutputTokens: 8192}}}
			_, err = turn.run(context.Background(), "generation", "generate", request, nil, session)
			want := reason
			if strings.HasPrefix(reason, "private-") {
				want = "tool_invocation_failed"
			}
			if !errors.Is(err, ErrPlanningFailed) || !strings.Contains(err.Error(), "worknode_get__v1") || !strings.Contains(err.Error(), want) {
				t.Fatalf("lost tool diagnostic: %v", err)
			}
			if strings.Contains(err.Error(), "private-") || strings.Contains(err.Error(), "fixture-secret") {
				t.Fatalf("sensitive tool error leaked: %v", err)
			}
		})
	}
}
