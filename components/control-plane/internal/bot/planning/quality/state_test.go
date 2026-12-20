package planningquality

import (
	"encoding/json"
	"testing"
)

func finding(rule, subject string) Finding {
	return Finding{RuleID: rule, RequirementID: "req-1", FieldPath: "outputs.report", EvidenceSubject: subject, Severity: SeverityBlocking}
}

func mustID(t *testing.T, f Finding) string {
	t.Helper()
	id, err := f.ID()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func mustState(t *testing.T, findings ...Finding) State {
	t.Helper()
	state, err := NewState("r0", findings, nil)
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func TestFindingIdentityIgnoresDescriptionAndDigest(t *testing.T) {
	f := finding("required-output", "artifact:report")
	first := mustID(t, f)
	f.MissingEvidenceRefs = []string{"proof-1"}
	if got := mustID(t, f); got != first {
		t.Fatalf("evidence request changed identity: %s", got)
	}
	f.EvidenceSubject = "artifact:other"
	if got := mustID(t, f); got == first {
		t.Fatal("distinct subject merged")
	}
}

func TestOnlyVerifiedProgressAndTwoNoProgressSteps(t *testing.T) {
	f := finding("required-output", "artifact:report")
	f.MissingEvidenceRefs = []string{"asset-read:report"}
	id := mustID(t, f)
	state := mustState(t, f)
	next, decision, err := Apply(state, Observation{BeforeRevision: "r0", AfterRevision: "r1", TargetFindingIDs: []string{id}, Findings: []Finding{f}})
	if err != nil || decision.Progress || decision.Blocked {
		t.Fatalf("first no-progress step: %+v %v", decision, err)
	}
	if state.Revision != "r0" || len(state.Steps) != 0 {
		t.Fatal("input was mutated")
	}
	next, decision, err = Apply(next, Observation{BeforeRevision: "r1", AfterRevision: "r2", TargetFindingIDs: []string{id}, Findings: []Finding{f}})
	if err != nil || !decision.Blocked || decision.Progress || next.Status != StatusBlockedNoProgress {
		t.Fatalf("second no-progress step: %+v %v", decision, err)
	}
}

func TestNewRequiredEvidenceCountsOnce(t *testing.T) {
	f := finding("missing-asset", "asset:one")
	f.MissingEvidenceRefs = []string{"asset-read:one"}
	id := mustID(t, f)
	state := mustState(t, f)
	next, decision, err := Apply(state, Observation{BeforeRevision: "r0", AfterRevision: "r1", TargetFindingIDs: []string{id}, Findings: []Finding{f}, VerifiedEvidenceRefs: []string{"asset-read:one"}})
	if err != nil || !decision.Progress || decision.Blocked {
		t.Fatalf("valid evidence: %+v %v", decision, err)
	}
	_, decision, err = Apply(next, Observation{BeforeRevision: "r1", AfterRevision: "r2", TargetFindingIDs: []string{id}, Findings: []Finding{f}, VerifiedEvidenceRefs: []string{"asset-read:one"}})
	if err != nil || decision.Progress {
		t.Fatalf("repeated evidence counted: %+v %v", decision, err)
	}
}

func TestOscillationSurvivesJSONRestore(t *testing.T) {
	a, b := finding("rule-a", "subject-a"), finding("rule-b", "subject-b")
	idA, idB := mustID(t, a), mustID(t, b)
	state := mustState(t, a)
	state, decision, err := Apply(state, Observation{BeforeRevision: "r0", AfterRevision: "r1", TargetFindingIDs: []string{idA}, Findings: []Finding{b}})
	if err != nil || decision.Progress {
		t.Fatalf("replacement blocking finding counted as progress: %+v %v", decision, err)
	}
	encoded, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	var restored State
	if err := json.Unmarshal(encoded, &restored); err != nil {
		t.Fatal(err)
	}
	result, decision, err := Apply(restored, Observation{BeforeRevision: "r1", AfterRevision: "r2", TargetFindingIDs: []string{idB}, Findings: []Finding{a}})
	if err != nil || !decision.Blocked || !result.Steps[1].RepeatedFingerprint || len(result.Steps) != 2 {
		t.Fatalf("oscillation after restart: %+v %v", decision, err)
	}
}

func TestSustainedProgressHasNoDefaultStepLimit(t *testing.T) {
	findings := make([]Finding, 12)
	for i := range findings {
		findings[i] = finding("rule-"+string(rune('a'+i)), "subject")
	}
	state := mustState(t, findings...)
	for i := 0; i < len(findings); i++ {
		id := mustID(t, findings[i])
		next := findings[i+1:]
		var decision Decision
		var err error
		state, decision, err = Apply(state, Observation{BeforeRevision: state.Revision, AfterRevision: string(rune('A' + i)), TargetFindingIDs: []string{id}, Findings: next})
		if err != nil || !decision.Progress || decision.Blocked {
			t.Fatalf("step %d: %+v %v", i, decision, err)
		}
	}
}

func TestRevisionAndTargetMustMatch(t *testing.T) {
	f := finding("rule", "subject")
	state := mustState(t, f)
	if _, _, err := Apply(state, Observation{BeforeRevision: "stale", AfterRevision: "r1", TargetFindingIDs: []string{mustID(t, f)}}); err == nil {
		t.Fatal("stale revision accepted")
	}
	if _, _, err := Apply(state, Observation{BeforeRevision: "r0", AfterRevision: "r1", TargetFindingIDs: []string{"invented"}}); err == nil {
		t.Fatal("unknown target accepted")
	}
}

func TestValidatedCandidateEditsKeepHistoryAndBlockSecondRecurrence(t *testing.T) {
	f := finding("missing-output", "artifact:report")
	id := mustID(t, f)
	state := mustState(t, f)
	var err error
	state, _, err = Apply(state, Observation{BeforeRevision: "r0", AfterRevision: "r1", TargetFindingIDs: []string{id}})
	if err != nil {
		t.Fatal(err)
	}
	for _, revision := range []struct{ before, after string }{{"r1", "r2"}, {"r2", "r3"}} {
		var decision Decision
		state, decision, err = Apply(state, Observation{BeforeRevision: revision.before, AfterRevision: revision.after})
		if err != nil || decision.Blocked || state.NoProgressCount != 0 {
			t.Fatalf("clean edit: state=%+v decision=%+v err=%v", state, decision, err)
		}
	}
	encoded, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	var restored State
	if err := json.Unmarshal(encoded, &restored); err != nil {
		t.Fatal(err)
	}
	state, decision, err := Apply(restored, Observation{BeforeRevision: "r3", AfterRevision: "r4", Findings: []Finding{f}})
	if err != nil || decision.Blocked || state.RecurrenceCount[id] != 1 {
		t.Fatalf("first recurrence: state=%+v decision=%+v err=%v", state, decision, err)
	}
	if _, _, err := Apply(state, Observation{BeforeRevision: "r4", AfterRevision: "r5"}); err == nil {
		t.Fatal("unresolved finding accepted without target")
	}
	state, _, err = Apply(state, Observation{BeforeRevision: "r4", AfterRevision: "r5", TargetFindingIDs: []string{id}})
	if err != nil {
		t.Fatal(err)
	}
	state, decision, err = Apply(state, Observation{BeforeRevision: "r5", AfterRevision: "r6", Findings: []Finding{f}})
	if err != nil || !decision.Blocked || decision.Reason != "finding_recurred_twice" || state.RecurrenceCount[id] != 2 {
		t.Fatalf("second recurrence: state=%+v decision=%+v err=%v", state, decision, err)
	}
}
