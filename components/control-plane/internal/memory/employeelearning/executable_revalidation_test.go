package employeelearning

import (
	"context"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
)

func validatedDiagnosticFixture(t *testing.T) (*learningFixture, *executableSourcesFixture, StoredExperience, Evidence) {
	t.Helper()
	f := newLearningFixture(t)
	original := diagnosticEvidence(t, f, "original", "work-one", executableMethodFixture())
	entry := diagnosticCandidate(t, f, original)
	source := original.Source
	source.WorkspaceID, source.ProjectID, source.DiagnosticExecutionID = "ws-two", "project-two", "verified-work"
	f.sources.values[source] = ResolvedSource{EmployeeID: "root", WorkID: "work-two", Outcome: "unknown", Text: "独立核对结果。", Executable: cloneExecutable(entry.Executable)}
	e, err := f.s.Capture(context.Background(), f.p, "root", source)
	if err != nil {
		t.Fatal(err)
	}
	sources := &executableSourcesFixture{sourcesFixture: f.sources, proofs: map[Source]AdoptionProof{source: diagnosticProof(entry, e)}}
	f.s.cfg.Sources = sources
	if err := f.s.ValidateApplication(context.Background(), f.p, "root", entry.ID, entry.Revision, e, true); err != nil {
		t.Fatal(err)
	}
	values, err := f.s.experiences(context.Background(), f.p, employee.ExperienceQuery{EmployeeID: "root"}, false)
	if err != nil || len(values) != 1 || values[0].Experience.State != "active" || !values[0].Experience.Generalized {
		t.Fatalf("trusted adopted method: %+v %v", values, err)
	}
	return f, sources, values[0], e
}

func TestDiagnosticValidationRevocationRechecksRecallAndFormation(t *testing.T) {
	f, sources, stored, evidence := validatedDiagnosticFixture(t)
	ctx := context.Background()
	proof := sources.proofs[evidence.Source]
	proof.DiagnosticVerified = false
	sources.proofs[evidence.Source] = proof
	active, err := f.s.Experience(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root", State: "active"})
	if err != nil || len(active.Items) != 0 {
		t.Fatalf("revoked method remains active: %+v %v", active, err)
	}
	candidates, err := f.s.Experience(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root", State: "candidate"})
	if err != nil || len(candidates.Items) != 1 || candidates.Items[0].Generalized {
		t.Fatalf("revoked method remains generalized: %+v %v", candidates, err)
	}
	works, err := f.s.successfulWorks(ctx, f.p, stored)
	if err != nil || len(works) != 0 {
		t.Fatalf("cached validation work survived latest denial: %+v %v", works, err)
	}
	recalled, found, err := f.s.RecallVersion(ctx, f.p, "root", stored.Experience.ID, stored.Experience.Revision)
	if err != nil || !found || recalled.Experience.State != "candidate" || len(recalled.ValidationWorks) != 0 {
		t.Fatalf("frozen version bypassed current feedback: %+v %v %v", recalled, found, err)
	}
	publisher := &publisherFixture{}
	f.s.cfg.Publisher = publisher
	queued, err := f.s.Form(ctx, f.p, "revoked-code", FormRequest{EmployeeID: "root", WorkspaceID: "ws-one", ProjectID: "project-one", Intent: "准备脚本", ExperienceIDs: []string{stored.Experience.ID}})
	if err != nil {
		t.Fatal(err)
	}
	result, err := f.s.Process(ctx, f.p, "root", queued.ID)
	if !errors.Is(err, employee.ErrNotReady) || result.State != "needs_validation" || publisher.skills != 0 {
		t.Fatalf("revoked method formed artifact: %+v %v %+v", result, err, publisher)
	}
	proof.DiagnosticVerified = true
	sources.proofs[evidence.Source] = proof
	f.restart(t, publisher)
	f.s.cfg.Sources = sources
	restored, err := f.s.Experience(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root", State: "active"})
	if err != nil || len(restored.Items) != 1 || restored.Items[0].Revision != stored.Experience.Revision {
		t.Fatalf("fresh confirmation did not restore original valid adoption: %+v %v", restored, err)
	}
}

func TestDiagnosticValidationRechecksPermissionDigestAndAuthorityErrors(t *testing.T) {
	f, sources, stored, evidence := validatedDiagnosticFixture(t)
	ctx := context.Background()
	sources.err = employee.ErrForbidden
	current, err := f.s.revalidateDiagnostic(ctx, f.p, stored)
	if err != nil || len(current.ValidationWorks) != 0 || current.Experience.State != "candidate" {
		t.Fatalf("revoked authority accepted: %+v %v", current, err)
	}
	sources.err = employee.ErrUnavailable
	if _, err := f.s.successfulWorks(ctx, f.p, stored); !errors.Is(err, employee.ErrUnavailable) {
		t.Fatalf("authority outage masked as successful validation: %v", err)
	}
	sources.err = nil
	f.sources.denied[evidence.Source] = true
	works, err := f.s.successfulWorks(ctx, f.p, stored)
	if err != nil || len(works) != 0 {
		t.Fatalf("revoked source accepted: %+v %v", works, err)
	}
	f.sources.denied[evidence.Source] = false
	resolved := f.sources.values[evidence.Source]
	resolved.Executable = cloneExecutable(resolved.Executable)
	resolved.Executable.SDKVersion = "changed-sdk"
	f.sources.values[evidence.Source] = resolved
	current, err = f.s.revalidateDiagnostic(ctx, f.p, stored)
	if err != nil || current.Experience.State != "candidate" || current.Experience.Generalized {
		t.Fatalf("changed method inherited old proof: %+v %v", current, err)
	}
}

func TestDiagnosticRevocationPreservesHistoricalFactsAndImportedIdentity(t *testing.T) {
	f, sources, stored, evidence := validatedDiagnosticFixture(t)
	ctx := context.Background()
	if err := f.s.importExperience(ctx, f.p, "root", stored); err != nil {
		t.Fatal(err)
	}
	importedID := stable("root", "formation-import", "root", stored.Experience.ID)
	imported, err := f.s.experiences(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root", EntryID: importedID}, false)
	if err != nil || len(imported) != 1 || imported[0].Experience.State != "active" || len(imported[0].DiagnosticValidations) != 1 {
		t.Fatalf("import lost original adoption identity: %+v %v", imported, err)
	}
	proof := sources.proofs[evidence.Source]
	proof.DiagnosticVerified = false
	sources.proofs[evidence.Source] = proof
	if _, err := f.s.CorrectExperience(ctx, f.p, "correct-revoked", employee.CorrectExperienceRequest{EmployeeID: "root", EntryID: stored.Experience.ID, ExpectedRevision: stored.Experience.Revision, Title: "重新核对", Content: "修改后必须重新验证。", ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws-one", ProjectID: "project-one"}}); err != nil {
		t.Fatal(err)
	}
	// 原生历史不记录历史验证状态；已有采用事实不会因当前撤销而被重写。
	if len(stored.DiagnosticValidations) != 1 || stored.Experience.State != "active" {
		t.Fatal("adoption fact changed")
	}
	historical, found, err := f.s.RecallVersion(ctx, f.p, "root", stored.Experience.ID, stored.DiagnosticValidations[0].EntryRevision)
	if err != nil || !found || historical.Experience.Content == "修改后必须重新验证。" {
		t.Fatalf("validation input changed: %+v %v %v", historical, found, err)
	}

	if merged := appendDiagnosticValidations(stored.DiagnosticValidations, stored.DiagnosticValidations); len(merged) != 1 {
		t.Fatalf("duplicate imported validation multiplied: %+v", merged)
	}
}

func TestDiagnosticValidationWithoutDurableReceiptFailsClosed(t *testing.T) {
	f := newLearningFixture(t)
	entry := StoredExperience{Experience: employee.Experience{Executable: executableMethodFixture(), State: "active", Generalized: true}, ValidationWorks: []string{"legacy-work"}}
	current, err := f.s.revalidateDiagnostic(context.Background(), f.p, entry)
	if err != nil || len(current.ValidationWorks) != 0 || current.Experience.State != "candidate" || current.Experience.Generalized {
		t.Fatalf("unbound legacy validation accepted: %+v %v", current, err)
	}
}
