package agentconversation

import (
	"encoding/json"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestAppendNativePersistsStructuredFailurePresentation(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	ctx := t.Context()

	structured := fixture("structured-failure")
	if _, _, err := store.Accept(ctx, structured, "structured-key"); err != nil {
		t.Fatal(err)
	}
	if err := store.Start(ctx, structured.Conversation.WorkspaceID, structured.Conversation.ID, structured.Turn.ID); err != nil {
		t.Fatal(err)
	}
	rawMeta, err := json.Marshal(map[string]any{
		"failureStage":      "model_request",
		"failureReason":     "upstream_unavailable",
		"failureStatusCode": 502,
		"failureMessage":    "Model gateway returned HTTP 502 (transport_error)",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AppendNative(ctx, structured.Conversation.WorkspaceID, structured.Conversation.ID, structured.Turn.ID, native.Event{
		Sequence:  1,
		Kind:      "failed",
		ErrorCode: "upstream_unavailable",
		Text:      "Model gateway returned HTTP 502 (transport_error)",
		Data:      rawMeta,
	}); err != nil {
		t.Fatal(err)
	}

	detail, err := store.Detail(ctx, structured.Conversation.WorkspaceID, structured.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Turns) != 1 || detail.Turns[0].FailureCode != "upstream_unavailable" || detail.Turns[0].FailureMessage != "Model gateway returned HTTP 502 (transport_error)" {
		t.Fatalf("unexpected turns=%+v", detail.Turns)
	}
	terminal := detail.Events[len(detail.Events)-1]
	if terminal.Type != "turn.failed" {
		t.Fatalf("unexpected terminal event type=%q", terminal.Type)
	}
	var data struct {
		FailureCode  string `json:"failureCode"`
		Presentation *struct {
			FailureStage      string `json:"failureStage"`
			FailureReason     string `json:"failureReason"`
			FailureStatusCode int    `json:"failureStatusCode"`
			FailureMessage    string `json:"failureMessage"`
		} `json:"presentation"`
	}
	if err := json.Unmarshal(terminal.Data, &data); err != nil {
		t.Fatalf("unmarshal terminal data: %v", err)
	}
	if data.FailureCode != "upstream_unavailable" || data.Presentation == nil ||
		data.Presentation.FailureStage != "model_request" ||
		data.Presentation.FailureReason != "upstream_unavailable" ||
		data.Presentation.FailureStatusCode != 502 ||
		data.Presentation.FailureMessage != "Model gateway returned HTTP 502 (transport_error)" {
		t.Fatalf("unexpected terminal data=%+v", data)
	}

	legacy := fixture("legacy-failure")
	if _, _, err := store.Accept(ctx, legacy, "legacy-key"); err != nil {
		t.Fatal(err)
	}
	if err := store.Start(ctx, legacy.Conversation.WorkspaceID, legacy.Conversation.ID, legacy.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendNative(ctx, legacy.Conversation.WorkspaceID, legacy.Conversation.ID, legacy.Turn.ID, native.Event{
		Sequence:  1,
		Kind:      "failed",
		ErrorCode: "runtime_failed",
		Text:      "The native ACP turn did not complete",
		Data:      json.RawMessage(`{invalid`),
	}); err != nil {
		t.Fatal(err)
	}
	legacyDetail, err := store.Detail(ctx, legacy.Conversation.WorkspaceID, legacy.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	var legacyData map[string]any
	if err := json.Unmarshal(legacyDetail.Events[len(legacyDetail.Events)-1].Data, &legacyData); err != nil {
		t.Fatal(err)
	}
	if _, hasPresentation := legacyData["presentation"]; hasPresentation {
		t.Fatalf("unexpected presentation on invalid/legacy failed event: %+v", legacyData)
	}
}
