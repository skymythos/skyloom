package eino

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
)

func TestResponsesCarriesProviderCallIDToRuntimeTool(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(plannerToolResponse(modelconfig.ModelProtocolOpenAIResponses, "flow_candidate_finalize__v1", `{}`, calls)))
	}))
	defer server.Close()
	var received agentruntime.RuntimeToolCall
	executor := agentruntime.RuntimeToolExecutorFunc(func(_ context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		received = call
		return json.RawMessage(plannerCommitOutput), nil
	})
	runtime, _ := New()
	_, err := runtime.Run(t.Context(), plannerPolicyRequest(server.URL, modelconfig.ModelProtocolOpenAIResponses, executor))
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || received.SourceCallID != "call-1" || received.TurnID != "turn-1" || received.WorkspaceID != "workspace-1" {
		t.Fatalf("calls=%d received=%#v", calls, received)
	}
}
