package employeelearning

import (
	"errors"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestFeedbackWorkRecordRechecksScopeAndUsesLatestAttempt(t *testing.T) {
	f := newLearningFixture(t)
	first := f.evidence(t, "first", "work-one", true)
	f.now = f.now.Add(time.Minute)
	latest := f.evidence(t, "latest", "work-one", true)
	scope := employee.ExecutionScope{WorkspaceID: "ws-one", ProjectID: "project-one"}
	got, err := f.s.FeedbackWorkRecord(t.Context(), f.p, "root", "work-one", scope)
	if err != nil || got.EvidenceID != latest.ID || got.TurnID != "latest" {
		t.Fatalf("latest attempt = %#v %v", got, err)
	}
	got, err = f.s.FeedbackWorkRecord(t.Context(), f.p, "root", first.ID, scope)
	if err != nil || got.EvidenceID != first.ID {
		t.Fatalf("exact evidence = %#v %v", got, err)
	}
	for _, hidden := range []employee.ExecutionScope{{WorkspaceID: "ws-two"}, {ProjectID: "other"}, {AudienceKind: "group", AudienceID: "group"}} {
		if _, err = f.s.FeedbackWorkRecord(t.Context(), f.p, "root", "work-one", hidden); !errors.Is(err, employee.ErrNotFound) {
			t.Fatalf("out-of-scope feedback record = %v", err)
		}
	}
	f.sources.denied[latest.Source] = true
	got, err = f.s.FeedbackWorkRecord(t.Context(), f.p, "root", "work-one", scope)
	if err != nil || got.EvidenceID != first.ID {
		t.Fatalf("revoked attempt must be hidden = %#v %v", got, err)
	}
	f.sources.denied[first.Source] = true
	if _, err = f.s.FeedbackWorkRecord(t.Context(), f.p, "root", "work-one", scope); !errors.Is(err, employee.ErrNotFound) {
		t.Fatalf("all attempts revoked = %v", err)
	}
}

func TestFeedbackWorkRecordRejectsMissingIdentityAndOtherOwner(t *testing.T) {
	f := newLearningFixture(t)
	f.evidence(t, "turn", "work-one", true)
	if _, err := f.s.FeedbackWorkRecord(t.Context(), f.p, "root", "", employee.ExecutionScope{}); !errors.Is(err, employee.ErrInvalid) {
		t.Fatalf("empty record identity = %v", err)
	}
	bob := iam.Principal{SubjectID: "bob", Status: iam.UserActive, WorkspaceIDs: []string{"ws-one"}}
	if _, err := f.s.FeedbackWorkRecord(t.Context(), bob, "root", "work-one", employee.ExecutionScope{}); !errors.Is(err, employee.ErrNotFound) {
		t.Fatalf("cross-owner record = %v", err)
	}
	if _, err := f.s.FeedbackWorkRecord(t.Context(), f.p, "root", "invented", employee.ExecutionScope{}); !errors.Is(err, employee.ErrNotFound) {
		t.Fatalf("invented record = %v", err)
	}
}

func TestCopyLearningRejectsInvalidEmployeeIdentities(t *testing.T) {
	f := newCopyLearningFixture(t)
	for _, pair := range [][2]string{{"", "target"}, {"root", ""}, {"root", "root"}} {
		if err := f.s.CopyLearning(t.Context(), f.p, pair[0], pair[1]); !errors.Is(err, employee.ErrInvalid) {
			t.Fatalf("invalid copy identities = %v", err)
		}
	}
	items, err := f.s.Evidence(t.Context(), f.p, "target")
	if err != nil || len(items) != 0 {
		t.Fatalf("rejected copy wrote evidence = %#v %v", items, err)
	}
}
