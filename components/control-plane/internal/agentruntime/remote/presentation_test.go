package remote

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/agentbot/v1"
)

type presentationRuntime struct{ failed bool }

func (r presentationRuntime) Run(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	result := agentruntime.RuntimeResult{Text: "answer", Presentation: agentruntime.RuntimePresentation{Reasoning: "public summary", TraceIDs: []string{"trace-123"}, ReasoningTruncated: true}}
	if r.failed {
		result.Presentation.FailureReason = "invalid_tool_arguments"
		result.Presentation.ToolArgumentFailure = &agentruntime.ToolArgumentFailure{ToolName: "write_file", Issue: "invalid_json", ArgumentBytes: 91, JSONOffset: 48}
		return result, errors.New("failed")
	}
	return result, nil
}
func TestPresentationCrossesActualRemoteStream(t *testing.T) {
	for _, failed := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "failure"}[failed], func(t *testing.T) {
			client, closeServer := startTestServerWithRuntime(t, testToken, testToken, presentationRuntime{failed: failed})
			defer closeServer()
			result, err := client.Run(t.Context(), agentruntime.RuntimeRequest{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://gateway.invalid/v1", APIKey: "secret", Model: "test", TurnID: "turn-1", WorkspaceID: "workspace-1", UserMessage: "help", Budget: agentruntime.RuntimeBudget{Timeout: time.Second, MaxModelCalls: 1}})
			if (err != nil) != failed || result.Presentation.Reasoning != "public summary" || len(result.Presentation.TraceIDs) != 1 || result.Presentation.TraceIDs[0] != "trace-123" || !result.Presentation.ReasoningTruncated || (failed && (result.Presentation.FailureReason != "invalid_tool_arguments" || result.Presentation.ToolArgumentFailure == nil || result.Presentation.ToolArgumentFailure.ToolName != "write_file" || result.Presentation.ToolArgumentFailure.Issue != "invalid_json" || result.Presentation.ToolArgumentFailure.ArgumentBytes != 91 || result.Presentation.ToolArgumentFailure.JSONOffset != 48)) {
				t.Fatalf("result=%#v err=%v", result, err)
			}
		})
	}
}

func TestToolArgumentFailurePresentationCompatibility(t *testing.T) {
	for _, tc := range []struct {
		name  string
		proto *agentbotv1.RuntimePresentation
		want  *agentruntime.ToolArgumentFailure
	}{
		{name: "nil presentation"},
		{name: "old presentation without field", proto: &agentbotv1.RuntimePresentation{FailureReason: "rate_limited"}},
		{name: "zero argument bytes", proto: encodePresentation(agentruntime.RuntimePresentation{ToolArgumentFailure: &agentruntime.ToolArgumentFailure{ToolName: "write_file", Issue: "empty", ArgumentBytes: 0}}), want: &agentruntime.ToolArgumentFailure{ToolName: "write_file", Issue: "empty", ArgumentBytes: 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := decodePresentation(tc.proto).ToolArgumentFailure; !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("tool argument failure=%#v want=%#v", got, tc.want)
			}
		})
	}
}
