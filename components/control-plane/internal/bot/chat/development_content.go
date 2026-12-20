package workspaceagent

import (
	"context"
	"strings"
	"time"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

func (w *Worker) captureNativeEvent(ctx context.Context, capture *observability.ContentCapture, sessionID string, event agentbotv1.Event) {
	if !w.config.CaptureObservationContent || capture == nil {
		return
	}
	at := time.Now().UTC()
	switch event.Kind {
	case "message", "thought", "completed", "failed":
		capture.Record(ctx, observability.ContentInput{Role: "response", Source: "assistant_history", SessionID: sessionID, MessageID: event.ToolID, ContentType: event.Kind, Body: event.Text, At: at})
	case "tool":
		body := strings.TrimSpace(string(event.Data))
		if body == "" {
			body = event.Text
		}
		if body == "" {
			body = event.Title
		}
		role, source := "tool_request", "tool_request"
		if event.Status == "completed" || event.Status == "failed" {
			role, source = "tool_result", "tool_result"
		}
		capture.Record(ctx, observability.ContentInput{Role: role, Source: source, SessionID: sessionID, MessageID: event.ToolID, ContentType: "json", Body: body, At: at})
	}
}
