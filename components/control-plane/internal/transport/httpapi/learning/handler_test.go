package learning

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
)

func TestFormationViewHidesRecoveryAndUnpublishedDraftFields(t *testing.T) {
	lease := time.Now()
	formation := domain.Formation{ID: "formation", EmployeeID: "root", State: "forming", Revision: 7, Fingerprint: "private-request-fingerprint", RetryCommandID: "private-retry-key", RetryFingerprint: "private-retry-fingerprint", LeaseUntil: &lease, Drafts: []personalmemory.CandidateDraft{{Title: "private-draft", Content: "unpublished-private-content"}}, Artifacts: []domain.Artifact{}}
	raw, err := json.Marshal(formationView{Formation: formation})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	if err = json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"fingerprint", "retryCommandId", "retryFingerprint", "leaseUntil", "drafts"} {
		if _, ok := got[key]; ok {
			t.Fatalf("internal field %s exposed: %s", key, raw)
		}
	}
	for _, value := range []string{"private-request", "private-retry", "private-draft", "unpublished-private-content"} {
		if strings.Contains(string(raw), value) {
			t.Fatalf("private value %s exposed", value)
		}
	}
	if string(got["id"]) != `"formation"` || string(got["revision"]) != "7" || string(got["state"]) != `"forming"` {
		t.Fatalf("public progress lost: %s", raw)
	}
}

func TestEvidenceViewOmitsInternalFingerprint(t *testing.T) {
	raw, err := json.Marshal(publicEvidence([]domain.Evidence{{ID: "evidence", EmployeeID: "root", WorkID: "work", Fingerprint: "internal-fingerprint"}}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "fingerprint") || !strings.Contains(string(raw), `"workId":"work"`) {
		t.Fatalf("wrong evidence projection: %s", raw)
	}
}
