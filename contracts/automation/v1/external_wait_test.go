package automation

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestRunJournalV1CompatibilityAndV2ExternalWaits(t *testing.T) {
	v1 := validJournal()
	v1.Version = RunJournalVersionV1
	if err := v1.Validate(); err != nil {
		t.Fatalf("v1 journal must remain readable: %v", err)
	}

	v1WithWait := validJournal()
	v1WithWait.Version = RunJournalVersionV1
	v1WithWait.Run.Projection, _ = json.Marshal(struct {
		Run Run `json:"run"`
	}{Run: Run{
		ID: v1WithWait.Run.RunID, WorkspaceID: "w", Status: StatusWaiting,
		Nodes: []NodeResult{{
			ID: "approve", Status: StatusWaiting,
			Wait: &ExternalWait{Kind: WaitPreStartApproval, WaitID: "wait-1"},
		}},
	}})
	if err := v1WithWait.Validate(); !errors.Is(err, ErrInvalidRunJournal) {
		t.Fatalf("v1 journal must reject v2 ExternalWait, got %v", err)
	}

	validWaits := []ExternalWait{
		{Kind: WaitPreStartApproval, WaitID: "w-approval"},
		{Kind: WaitEmployeeInvocation, WaitID: "w-emp", ExecutionRef: "exec-1", InvocationID: "inv-1", RoleReleaseRef: "role@v1"},
		{Kind: WaitWorkflowTask, WaitID: "w-task", IdempotencyKey: "idem-1", TaskID: "task-1"},
		{Kind: WaitExternalCallback, WaitID: "w-cb", CallbackKey: "cb-1"},
	}
	for _, wait := range validWaits {
		t.Run("v2/"+wait.Kind, func(t *testing.T) {
			j := validJournal()
			j.Run.Projection, _ = json.Marshal(struct {
				Run Run `json:"run"`
			}{Run: Run{
				ID: j.Run.RunID, WorkspaceID: "w", Status: StatusWaiting,
				Nodes: []NodeResult{{ID: "step", Status: StatusWaiting, Wait: &wait}},
			}})
			if err := j.Validate(); err != nil {
				t.Fatalf("valid v2 wait %q failed: %v", wait.Kind, err)
			}
		})
	}
}

func TestExternalWaitHelpersAndPolicyBounds(t *testing.T) {
	if got := EffectiveWaitTTL(nil); got != 7*24*time.Hour {
		t.Fatalf("default TTL = %v, want 7d", got)
	}
	if got := EffectiveWaitTTL(&Policy{MaxWaitMinutes: 90}); got != 90*time.Minute {
		t.Fatalf("custom TTL = %v, want 90m", got)
	}
	if err := validatePolicy(&Policy{MaxWaitMinutes: MaxExternalWaitMinutes + 1}); err == nil {
		t.Fatal("expected over-limit maxWaitMinutes to fail")
	}
	if HasExternalWait(Run{Status: StatusWaiting, Nodes: []NodeResult{{ID: "a", Status: StatusWaiting}}}) {
		t.Fatal("legacy waiting node without Wait must not report HasExternalWait")
	}
	if !HasExternalWait(Run{Status: StatusWaiting, Nodes: []NodeResult{{ID: "a", Status: StatusWaiting, Wait: &ExternalWait{Kind: WaitExternalCallback, WaitID: "w", CallbackKey: "cb"}}}}) {
		t.Fatal("expected HasExternalWait true")
	}
	invalid := ExternalWait{Kind: WaitWorkflowTask, WaitID: "w", TaskID: strings.Repeat("x", 10)}
	if err := invalid.Validate(); !errors.Is(err, ErrInvalidRunJournal) {
		t.Fatalf("expected invalid workflow_task wait without idempotencyKey, got %v", err)
	}
}
