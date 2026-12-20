package generated

import "testing"

func TestTaskListParamsStatusValid(t *testing.T) {
	for _, status := range []TaskListParamsStatus{
		TaskListParamsStatusCanceled,
		TaskListParamsStatusCompleted,
		TaskListParamsStatusCreating,
		TaskListParamsStatusFailed,
		TaskListParamsStatusPaused,
		TaskListParamsStatusRunning,
	} {
		if !status.Valid() {
			t.Errorf("%q must be valid", status)
		}
	}
	if TaskListParamsStatus("unknown").Valid() {
		t.Error("unknown status must be invalid")
	}
}

func TestOpenApiKeyScopesAndSchemesValid(t *testing.T) {
	if !OpenApiKeyScope("automation:runs:create").Valid() {
		t.Error("automation scope must be valid")
	}
	if !OpenApiKeyScope("knowledge:documents:read").Valid() {
		t.Error("knowledge document scope must be valid")
	}
	if OpenApiKeyScope("unknown").Valid() {
		t.Error("unknown scope must be invalid")
	}
	for _, scheme := range []OpenApiKeyHashScheme{FokV1, LegacyFsk, LegacyKsk} {
		if !scheme.Valid() {
			t.Errorf("%q must be valid", scheme)
		}
	}
	if OpenApiKeyHashScheme("unknown").Valid() {
		t.Error("unknown hash scheme must be invalid")
	}
}

func TestAgentFlowRunReceiptEnumsValid(t *testing.T) {
	for _, status := range []AgentFlowRunReceiptStatus{
		AgentFlowRunReceiptStatusAccepted,
		AgentFlowRunReceiptStatusAdmitted,
		AgentFlowRunReceiptStatusCanceled,
		AgentFlowRunReceiptStatusExpired,
		AgentFlowRunReceiptStatusPending,
		AgentFlowRunReceiptStatusRejected,
		AgentFlowRunReceiptStatusRouted,
		AgentFlowRunReceiptStatusSkipped,
	} {
		if !status.Valid() {
			t.Errorf("%q must be valid", status)
		}
	}
	if AgentFlowRunReceiptStatus("unknown").Valid() {
		t.Error("unknown status must be invalid")
	}

	for _, trigger := range []AgentFlowRunReceiptTrigger{
		AgentFlowRunReceiptTriggerApi,
		AgentFlowRunReceiptTriggerManual,
	} {
		if !trigger.Valid() {
			t.Errorf("%q must be valid", trigger)
		}
	}
	if AgentFlowRunReceiptTrigger("unknown").Valid() {
		t.Error("unknown trigger must be invalid")
	}
}

func TestCoworkRunTriggerKindAPIValid(t *testing.T) {
	if !CoworkRunTriggerKindApi.Valid() {
		t.Error("api trigger must be valid")
	}
}
