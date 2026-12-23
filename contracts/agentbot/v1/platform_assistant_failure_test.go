package agentbotv1

import "testing"

func TestPlatformAssistantFailureContract(t *testing.T) {
	failure := PlatformAssistantFailure{Stage: "runtime", Code: "runtime_failed", TraceID: "0123456789abcdef0123456789abcdef"}
	valid := PlatformAssistantReceipt{DelegationID: "diagnosis-a", Status: "failed", Question: "诊断", Report: "诊断未完成", Failure: &failure}
	if !valid.Valid() {
		t.Fatal("safe failure rejected")
	}
	for _, tc := range []struct {
		status  string
		failure PlatformAssistantFailure
	}{
		{"running", failure},
		{"completed", failure},
		{"failed", PlatformAssistantFailure{Code: "runtime_failed"}},
		{"failed", PlatformAssistantFailure{Stage: "runtime"}},
		{"failed", PlatformAssistantFailure{Stage: "runtime", Code: "runtime_failed", TraceID: "secret-token"}},
		{"failed", PlatformAssistantFailure{Stage: "runtime", Code: "runtime_failed", TraceID: "00000000000000000000000000000000"}},
	} {
		receipt := valid
		receipt.Status, receipt.Failure = tc.status, &tc.failure
		if receipt.Valid() {
			t.Fatalf("invalid failure accepted: %#v", receipt)
		}
	}
	valid.Failure.TraceID = ""
	if !valid.Valid() {
		t.Fatal("receipt without configured tracing rejected")
	}
}
