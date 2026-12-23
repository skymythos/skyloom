package acpbot

import (
	"encoding/json"
	"strings"

	harness "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness/acp"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func activeSessionFailureEvent(meta map[string]any, stopReason string) (agentbotv1.Event, bool) {
	failure := harness.PromptSessionFailure(meta)
	if failure == nil || failure.Phase != "active" {
		return agentbotv1.Event{}, false
	}
	code := strings.TrimSpace(failure.Category)
	if code == "" {
		code = "provider_error"
	}
	message := strings.TrimSpace(failure.SafeMessage)
	if message == "" {
		message = "The native ACP runtime reported a provider failure"
	}
	return agentbotv1.Event{
		Kind:      "failed",
		ErrorCode: code,
		Status:    string(stopReason),
		Text:      message,
		Data:      sessionFailurePresentationData(code, message, failure.StatusCode),
	}, true
}

func sessionFailurePresentationData(code, message string, statusCode int) json.RawMessage {
	payload := map[string]any{
		"failureStage":   "model_request",
		"failureReason":  code,
		"failureMessage": message,
	}
	if statusCode >= 100 && statusCode <= 599 {
		payload["failureStatusCode"] = statusCode
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil
	}
	return encoded
}
