package conversation

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func flowCompletionView(c FlowCompletion, base string) *imgateway.FlowCompletionView {
	view := &imgateway.FlowCompletionView{RunID: c.RunID, Status: c.Status, Title: "流程",
		RunURL: FlowRunLink(base, c.WorkspaceID, c.RunID), Duration: flowDuration(c.ActiveMillis), Cost: flowCost(c.Usage)}
	if name := strings.TrimSpace(c.FlowName); name != "" {
		view.Title = "流程「" + name + "」"
	}
	switch c.Status {
	case "succeeded":
		view.Result, view.Truncated = strings.TrimSpace(c.Conclusion), c.ConclusionTruncated
	case "failed":
		view.Failure = boundedFlowText(SanitizeFailureMessage(c.Failure))
	}
	for index, file := range c.Artifacts {
		if index == flowArtifactLimit {
			break
		}
		link := ""
		if view.RunURL != "" {
			link = view.RunURL + "?artifact=" + url.QueryEscape(file.URI)
		}
		view.Artifacts = append(view.Artifacts, imgateway.FlowCompletionArtifact{Name: file.Name, URL: link})
	}
	return view
}

func flowDuration(millis *int64) string {
	if millis == nil || *millis < 0 {
		return "未记录"
	}
	ms := *millis
	switch {
	case ms < 1000:
		return fmt.Sprintf("%dms", ms)
	case ms < 10_000:
		return fmt.Sprintf("%.1fs", float64(ms)/1000)
	case ms < 60_000:
		return fmt.Sprintf("%.0fs", float64(ms)/1000)
	default:
		seconds := int64((time.Duration(ms) * time.Millisecond).Round(time.Second) / time.Second)
		return fmt.Sprintf("%dm %ds", seconds/60, seconds%60)
	}
}

func flowCost(usage *automation.Usage) string {
	if usage == nil || usage.CostMicros < 0 || !usage.CostKnown && usage.CostMicros == 0 {
		return "未记录"
	}
	usd := float64(usage.CostMicros) / 1_000_000
	if !usage.CostKnown {
		return fmt.Sprintf("≥ US$%.6f（部分调用未计价）", usd)
	}
	if usd > 0 && usd < 0.01 {
		return "< US$0.01"
	}
	return fmt.Sprintf("US$%.2f", usd)
}
