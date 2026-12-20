package employeelearning

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type executableSourcesFixture struct {
	*sourcesFixture
	proof  AdoptionProof
	proofs map[Source]AdoptionProof
	code   []byte
	err    error
}

func (f *executableSourcesFixture) ResolveAdoption(_ context.Context, _ iam.Principal, source Source, _ string, _ uint64) (AdoptionProof, error) {
	if f.proofs != nil {
		return f.proofs[source], f.err
	}
	return f.proof, f.err
}

func (f *executableSourcesFixture) ReadExecutable(context.Context, iam.Principal, employee.ExecutableMethod) ([]byte, error) {
	return f.code, f.err
}

func executableMethodFixture() *employee.ExecutableMethod {
	digest := sha256.Sum256([]byte("export default async () => ({ok: true});"))
	return &employee.ExecutableMethod{ArtifactRef: "private/execution/source.ts", SourceDigest: hex.EncodeToString(digest[:]), CompiledDigest: strings.Repeat("a", 64), RuntimeDigest: strings.Repeat("b", 64), SDKVersion: "1", EntryPoint: "default", InputSchema: json.RawMessage(`{"type":"object"}`), RequiredTools: []string{"logs.query"}}
}

func diagnosticEvidence(t *testing.T, f *learningFixture, execution, work string, method *employee.ExecutableMethod) Evidence {
	t.Helper()
	source := Source{WorkspaceID: "ws-one", ProjectID: "project-one", ConversationID: "conversation", TurnID: "shared-turn", DiagnosticExecutionID: execution, DiagnosticDelegationID: "diagnostic-delegation"}
	f.sources.values[source] = ResolvedSource{EmployeeID: "root", WorkID: work, Outcome: "unknown", Text: "检查错误率并与独立请求回执交叉验证。", Executable: cloneExecutable(method)}
	e, err := f.s.Capture(context.Background(), f.p, "root", source)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func diagnosticCandidate(t *testing.T, f *learningFixture, e Evidence) employee.Experience {
	t.Helper()
	if err := f.s.Distill(context.Background(), f.p, "root", e); err != nil {
		t.Fatal(err)
	}
	page, err := f.s.Experience(context.Background(), f.p, employee.ExperienceQuery{EmployeeID: "root"})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("candidate: %+v, %v", page, err)
	}
	return page.Items[0]
}

func diagnosticProof(entry employee.Experience, e Evidence) AdoptionProof {
	m := entry.Executable
	return AdoptionProof{Loaded: true, Applied: true, TestsExecuted: false, DiagnosticVerified: true, WorkID: e.WorkID, EntryRevision: entry.Revision, ReceiptID: "independent-check", ArtifactDigest: m.CompiledDigest, SourceDigest: m.SourceDigest, CompiledDigest: m.CompiledDigest, RuntimeDigest: m.RuntimeDigest, SDKVersion: m.SDKVersion, DiagnosticExecutionID: e.Source.DiagnosticExecutionID, DiagnosticDelegationID: e.Source.DiagnosticDelegationID}
}

func TestDiagnosticCaptureBindsExecutionAndExecutable(t *testing.T) {
	f := newLearningFixture(t)
	method := executableMethodFixture()
	first := diagnosticEvidence(t, f, "execution-one", "work-one", method)
	second := diagnosticEvidence(t, f, "execution-two", "work-one", method)
	if first.ID == second.ID || first.WorkID != second.WorkID {
		t.Fatal("independent executions must retain one work association and distinct evidence")
	}
	replay, err := f.s.Capture(context.Background(), f.p, "root", first.Source)
	if err != nil || replay.ID != first.ID {
		t.Fatalf("replay: %v %v", replay, err)
	}
	entry := diagnosticCandidate(t, f, first)
	if entry.State != "candidate" || entry.Executable == nil || entry.Executable.SourceDigest != method.SourceDigest {
		t.Fatalf("lost executable or self-activated: %+v", entry)
	}
	if strings.Contains(entry.Content, "export default") {
		t.Fatal("code body leaked into experience content")
	}
	r := f.sources.values[first.Source]
	r.Executable.SourceDigest = strings.Repeat("c", 64)
	f.sources.values[first.Source] = r
	if _, err := f.s.Capture(context.Background(), f.p, "root", first.Source); !errors.Is(err, employee.ErrIdempotencyConflict) {
		t.Fatalf("mutated artifact accepted: %v", err)
	}
	if err := f.s.Distill(context.Background(), f.p, "root", first); !errors.Is(err, employee.ErrRevisionConflict) {
		t.Fatalf("stale evidence distilled: %v", err)
	}
}

func TestDiagnosticCaptureRejectsInvalidAndMixedSources(t *testing.T) {
	for _, mutate := range []func(*Source, *employee.ExecutableMethod){
		func(s *Source, _ *employee.ExecutableMethod) { s.DelegationID = "employee-delegation" },
		func(s *Source, _ *employee.ExecutableMethod) { s.DiagnosticExecutionID = "" },
		func(s *Source, _ *employee.ExecutableMethod) { s.DiagnosticDelegationID = "" },
		func(_ *Source, m *employee.ExecutableMethod) { m.SourceDigest = "untrusted" },
		func(_ *Source, m *employee.ExecutableMethod) { m.CompiledDigest = "" },
		func(_ *Source, m *employee.ExecutableMethod) { m.RuntimeDigest = "" },
		func(_ *Source, m *employee.ExecutableMethod) { m.ArtifactRef = "" },
		func(_ *Source, m *employee.ExecutableMethod) { m.EntryPoint = "" },
		func(_ *Source, m *employee.ExecutableMethod) { m.SDKVersion = "" },
		func(_ *Source, m *employee.ExecutableMethod) { m.InputSchema = json.RawMessage(`null`) },
		func(_ *Source, m *employee.ExecutableMethod) { m.RequiredTools = []string{"logs.query", "logs.query"} },
	} {
		f := newLearningFixture(t)
		source := Source{WorkspaceID: "ws-one", ConversationID: "conversation", TurnID: "turn", DiagnosticExecutionID: "exec", DiagnosticDelegationID: "delegation"}
		method := executableMethodFixture()
		mutate(&source, method)
		f.sources.values[source] = ResolvedSource{WorkID: "work", Outcome: "unknown", Executable: method}
		if _, err := f.s.Capture(context.Background(), f.p, "root", source); !errors.Is(err, employee.ErrInvalid) {
			t.Fatalf("invalid source/method accepted: %+v, %+v, %v", source, method, err)
		}
	}
}

func TestDiagnosticValidationRequiresIndependentProof(t *testing.T) {
	f := newLearningFixture(t)
	first := diagnosticEvidence(t, f, "original", "work-one", executableMethodFixture())
	entry := diagnosticCandidate(t, f, first)
	method := cloneExecutable(entry.Executable)
	method.ArtifactRef = "private/next-execution/source.ts"
	next := diagnosticEvidence(t, f, "next", "work-two", method)
	ctx := context.Background()
	if err := f.s.ValidateApplication(ctx, f.p, "root", entry.ID, entry.Revision, next, true); !errors.Is(err, employee.ErrUnavailable) {
		t.Fatalf("completed execution accepted without authority: %v", err)
	}
	sources := &executableSourcesFixture{sourcesFixture: f.sources}
	f.s.cfg.Sources = sources
	proof := diagnosticProof(entry, next)
	for _, mutate := range []func(*AdoptionProof){
		func(p *AdoptionProof) { p.DiagnosticVerified = false },
		func(p *AdoptionProof) { p.Loaded = false },
		func(p *AdoptionProof) { p.Applied = false },
		func(p *AdoptionProof) { p.WorkID = "other" },
		func(p *AdoptionProof) { p.EntryRevision++ },
		func(p *AdoptionProof) { p.ReceiptID = "" },
		func(p *AdoptionProof) { p.ArtifactDigest = "" },
		func(p *AdoptionProof) { p.DiagnosticExecutionID = "other" },
		func(p *AdoptionProof) { p.DiagnosticDelegationID = "other" },
		func(p *AdoptionProof) { p.SourceDigest = "other" },
		func(p *AdoptionProof) { p.CompiledDigest = "other" },
		func(p *AdoptionProof) { p.RuntimeDigest = "other" },
		func(p *AdoptionProof) { p.SDKVersion = "other" },
	} {
		sources.proof = proof
		mutate(&sources.proof)
		if err := f.s.ValidateApplication(ctx, f.p, "root", entry.ID, entry.Revision, next, true); !errors.Is(err, employee.ErrNotReady) {
			t.Fatalf("invalid proof accepted: %+v, %v", sources.proof, err)
		}
	}
	sources.proof = proof
	results, err := f.s.ReconcileAdoptions(ctx, f.p, "root", next.Source)
	if err != nil || len(results) != 1 || results[0].State != "applied" {
		t.Fatalf("trusted proof for unknown outcome rejected: %+v %v", results, err)
	}
	values, err := f.s.experiences(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root"}, false)
	if err != nil || len(values) != 1 || values[0].Experience.State != "active" || len(values[0].ValidationWorks) != 1 {
		t.Fatalf("activation: %+v %v", values, err)
	}
	works, err := f.s.successfulWorks(ctx, f.p, values[0])
	if err != nil || len(works) != 1 || !works["work-two"] {
		t.Fatalf("completed executions counted as validation: %+v %v", works, err)
	}
	entry = values[0].Experience
	retry := diagnosticEvidence(t, f, "retry", "work-two", method)
	sources.proof = diagnosticProof(entry, retry)
	if err := f.s.ValidateApplication(ctx, f.p, "root", entry.ID, entry.Revision, retry, true); !errors.Is(err, employee.ErrNotReady) {
		t.Fatalf("same Work counted twice: %v", err)
	}
}

func TestTextAdoptionStillRequiresExecutedTests(t *testing.T) {
	f := newLearningFixture(t)
	entry := f.candidate(t)
	next := f.evidence(t, "later", "work-two", true)
	sources := &executableSourcesFixture{sourcesFixture: f.sources, proof: AdoptionProof{Loaded: true, Applied: true, DiagnosticVerified: true, TestsExecuted: false, WorkID: next.WorkID, EntryRevision: entry.Revision, ArtifactDigest: "artifact", ReceiptID: "user-message"}}
	f.s.cfg.Sources = sources
	results, err := f.s.ReconcileAdoptions(context.Background(), f.p, "root", next.Source)
	if err != nil || len(results) != 1 || results[0].State != "loaded_only" {
		t.Fatalf("human confirmation bypassed text test gate: %+v %v", results, err)
	}
}

func TestDiagnosticRevisionRequiresNewValidation(t *testing.T) {
	f := newLearningFixture(t)
	original := diagnosticEvidence(t, f, "original", "work-one", executableMethodFixture())
	entry := diagnosticCandidate(t, f, original)
	method := cloneExecutable(entry.Executable)
	method.SourceDigest = strings.Repeat("c", 64)
	changed := diagnosticEvidence(t, f, "changed", "work-two", method)
	sources := &executableSourcesFixture{sourcesFixture: f.sources, proof: diagnosticProof(entry, changed)}
	f.s.cfg.Sources = sources
	if err := f.s.ValidateApplication(context.Background(), f.p, "root", entry.ID, entry.Revision, changed, true); !errors.Is(err, employee.ErrNotReady) {
		t.Fatalf("new source inherited validation: %v", err)
	}
	if err := f.s.Distill(context.Background(), f.p, "root", changed); err != nil {
		t.Fatal(err)
	}
	page, err := f.s.Experience(context.Background(), f.p, employee.ExperienceQuery{EmployeeID: "root"})
	if err != nil || len(page.Items) != 2 || page.Items[0].State != "candidate" || page.Items[1].State != "candidate" {
		t.Fatalf("revisions merged: %+v %v", page, err)
	}
	corrected, err := f.s.CorrectExperience(context.Background(), f.p, "correct-script-guidance", employee.CorrectExperienceRequest{EmployeeID: "root", EntryID: entry.ID, ExpectedRevision: entry.Revision, Title: "更新说明", Content: "更改参数后必须重新执行并核验。", ExecutionScope: employee.ExecutionScope{WorkspaceID: entry.WorkspaceID, ProjectID: entry.ProjectID}})
	if err != nil || corrected.State != "candidate" || corrected.Executable.SourceDigest != entry.Executable.SourceDigest {
		t.Fatalf("correction bypassed verification: %+v %v", corrected, err)
	}
}

func TestFormationReadsOnlyFixedVerifiedExecutable(t *testing.T) {
	f := newLearningFixture(t)
	ctx := context.Background()
	method := executableMethodFixture()
	entry := employee.Experience{Executable: method, State: "candidate"}
	if _, err := f.s.publishFormationSkill(ctx, f.p, Formation{}, []employee.Experience{entry}); !errors.Is(err, employee.ErrNotReady) {
		t.Fatalf("candidate code published: %v", err)
	}
	entry.State = "active"
	if _, err := f.s.ReadExecutable(ctx, f.p, *method); !errors.Is(err, employee.ErrUnavailable) {
		t.Fatalf("missing private reader: %v", err)
	}
	sources := &executableSourcesFixture{sourcesFixture: f.sources, code: []byte("export default async () => ({ok: true});")}
	f.s.cfg.Sources = sources
	publisher := &publisherFixture{}
	f.s.cfg.Publisher = publisher
	if _, err := f.s.publishFormationSkill(ctx, f.p, Formation{}, []employee.Experience{entry}); err != nil || publisher.skills != 1 {
		t.Fatalf("verified executable blocked: %d %v", publisher.skills, err)
	}
	sources.code = []byte("changed code")
	if _, err := f.s.ReadExecutable(ctx, f.p, *method); !errors.Is(err, employee.ErrRevisionConflict) {
		t.Fatalf("replaced private artifact accepted: %v", err)
	}
	sources.err = employee.ErrForbidden
	if _, err := f.s.ReadExecutable(ctx, f.p, *method); !errors.Is(err, employee.ErrForbidden) {
		t.Fatalf("reader authorization lost: %v", err)
	}
	method.SourceDigest = "invalid"
	if _, err := f.s.ReadExecutable(ctx, f.p, *method); !errors.Is(err, employee.ErrInvalid) {
		t.Fatalf("invalid reference read: %v", err)
	}
}
