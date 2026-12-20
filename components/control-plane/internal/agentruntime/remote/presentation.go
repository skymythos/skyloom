package remote

import (
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/agentbot/v1"
)

func encodePresentation(value agentruntime.RuntimePresentation) *agentbotv1.RuntimePresentation {
	result := &agentbotv1.RuntimePresentation{Reasoning: value.Reasoning, TraceIds: value.TraceIDs, ReasoningTruncated: value.ReasoningTruncated, FailureReason: value.FailureReason, FailureStage: value.FailureStage, FailureStatusCode: int32(value.FailureStatusCode), FailureTransportCode: value.FailureTransportCode, FailureMessage: value.FailureMessage}
	if value.ToolArgumentFailure != nil {
		result.ToolArgumentFailure = &agentbotv1.ToolArgumentFailure{ToolName: value.ToolArgumentFailure.ToolName, Issue: value.ToolArgumentFailure.Issue, ArgumentBytes: int64(value.ToolArgumentFailure.ArgumentBytes), JsonOffset: value.ToolArgumentFailure.JSONOffset}
	}
	return result
}
func decodePresentation(value *agentbotv1.RuntimePresentation) agentruntime.RuntimePresentation {
	result := agentruntime.RuntimePresentation{}
	result.Append(value.GetReasoning(), "")
	for _, id := range value.GetTraceIds() {
		result.Append("", id)
	}
	result.ReasoningTruncated = result.ReasoningTruncated || value.GetReasoningTruncated()
	result.FailureReason = value.GetFailureReason()
	result.FailureStage = value.GetFailureStage()
	result.FailureStatusCode = int(value.GetFailureStatusCode())
	result.FailureTransportCode = value.GetFailureTransportCode()
	result.FailureMessage = value.GetFailureMessage()
	if failure := value.GetToolArgumentFailure(); failure != nil {
		result.ToolArgumentFailure = &agentruntime.ToolArgumentFailure{ToolName: failure.GetToolName(), Issue: failure.GetIssue(), ArgumentBytes: int(failure.GetArgumentBytes()), JSONOffset: failure.GetJsonOffset()}
	}
	return result
}
