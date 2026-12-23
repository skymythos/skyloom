package eino

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
)

func TestRecoverExecutionArgumentErrorForEmployeeProposal(t *testing.T) {
	recovery := &assistantRecoveryState{}
	call := providerToolCall{id: "call-1", name: "prepare_employee_create__v1"}
	diag, recovered, err := recoverExecutionArgumentError(nil, recovery, call, agentruntime.ErrRuntimeToolInvalidArguments, 128, agentruntime.RuntimeRequest{}, t.Context())
	if err != nil || !recovered {
		t.Fatalf("expected recovery diagnostic, got recovered=%v err=%v", recovered, err)
	}
	var payload struct {
		Status      string `json:"status"`
		Diagnostics []struct {
			RuleID string `json:"ruleId"`
			Reason string `json:"reason"`
		} `json:"diagnostics"`
	}
	if err := json.Unmarshal(diag, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Status != "diagnostic" || len(payload.Diagnostics) != 1 || !strings.Contains(payload.Diagnostics[0].RuleID, "invalid_arguments") || payload.Diagnostics[0].Reason == "" {
		t.Fatalf("unexpected diagnostic payload: %s", string(diag))
	}
	if got := toolArgumentLimitBytes("prepare_employee_create__v1"); got != 256<<10 {
		t.Fatalf("employee proposal argument limit = %d, want %d", got, 256<<10)
	}
}
