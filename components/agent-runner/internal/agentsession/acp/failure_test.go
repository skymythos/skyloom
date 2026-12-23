package acpbot

import (
	"encoding/json"
	"testing"
)

func TestActiveSessionFailureEventIncludesPresentationMetadata(t *testing.T) {
	meta := map[string]any{
		"jetbrains": map[string]any{
			"air": map[string]any{
				"version": 1,
				"sessionFailure": map[string]any{
					"id":          "turn-502",
					"revision":    1,
					"phase":       "active",
					"category":    "upstream_unavailable",
					"source":      "pi",
					"safeMessage": "Model gateway returned HTTP 502 (transport_error)",
					"retryable":   true,
					"statusCode":  502,
				},
			},
		},
	}
	event, ok := activeSessionFailureEvent(meta, "end_turn")
	if !ok {
		t.Fatal("expected active sessionFailure event")
	}
	if event.Kind != "failed" || event.ErrorCode != "upstream_unavailable" || event.Text != "Model gateway returned HTTP 502 (transport_error)" {
		t.Fatalf("unexpected event=%+v", event)
	}
	var payload struct {
		FailureStage      string `json:"failureStage"`
		FailureReason     string `json:"failureReason"`
		FailureStatusCode int    `json:"failureStatusCode"`
		FailureMessage    string `json:"failureMessage"`
	}
	if err := json.Unmarshal(event.Data, &payload); err != nil {
		t.Fatalf("unmarshal event data: %v", err)
	}
	if payload.FailureStage != "model_request" || payload.FailureReason != "upstream_unavailable" || payload.FailureStatusCode != 502 || payload.FailureMessage != event.Text {
		t.Fatalf("unexpected payload=%+v", payload)
	}
}
