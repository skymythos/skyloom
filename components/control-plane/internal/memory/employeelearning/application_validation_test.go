package employeelearning

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
)

func parallelDiagnosticFixture(t *testing.T) (*learningFixture, *executableSourcesFixture, employee.Experience, Evidence, Evidence) {
	t.Helper()
	f := newLearningFixture(t)
	original := diagnosticEvidence(t, f, "original", "origin-work", executableMethodFixture())
	entry := diagnosticCandidate(t, f, original)
	first := diagnosticEvidence(t, f, "parallel-one", "work-one", entry.Executable)
	second := diagnosticEvidence(t, f, "parallel-two", "work-two", entry.Executable)
	sources := &executableSourcesFixture{sourcesFixture: f.sources, proofs: map[Source]AdoptionProof{
		first.Source: diagnosticProof(entry, first), second.Source: diagnosticProof(entry, second),
	}}
	f.s.cfg.Sources = sources
	return f, sources, entry, first, second
}

func TestDiagnosticParallelAdoptionsRetainActualOriginalRevision(t *testing.T) {
	f, sources, entry, first, second := parallelDiagnosticFixture(t)
	ctx := context.Background()
	firstResult, err := f.s.ReconcileAdoptions(ctx, f.p, "root", first.Source)
	if err != nil || len(firstResult) != 1 || firstResult[0].State != "applied" || firstResult[0].Revision != entry.Revision+1 {
		t.Fatalf("first adoption: %+v %v", firstResult, err)
	}
	// 公开入口仍要求当前 revision，且不能把实际旧 proof 伪装成当前版本。
	if err := f.s.ValidateApplication(ctx, f.p, "root", entry.ID, entry.Revision, second, true); !errors.Is(err, employee.ErrRevisionConflict) {
		t.Fatalf("public API accepted stale CAS revision: %v", err)
	}
	if err := f.s.ValidateApplication(ctx, f.p, "root", entry.ID, entry.Revision+1, second, true); !errors.Is(err, employee.ErrNotReady) {
		t.Fatalf("public API relabeled original proof as current: %v", err)
	}
	secondResult, err := f.s.ReconcileAdoptions(ctx, f.p, "root", second.Source)
	if err != nil || len(secondResult) != 1 || secondResult[0].State != "applied" || secondResult[0].Revision != entry.Revision+2 {
		t.Fatalf("parallel original revision was dropped: %+v %v", secondResult, err)
	}
	values, err := f.s.experiences(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root", EntryID: entry.ID}, false)
	if err != nil || len(values) != 1 || len(values[0].ValidationWorks) != 2 || len(values[0].DiagnosticValidations) != 2 {
		t.Fatalf("independent works lost: %+v %v", values, err)
	}
	for _, validation := range values[0].DiagnosticValidations {
		if validation.EntryRevision != entry.Revision {
			t.Fatalf("journal revision rewritten to head: %+v", validation)
		}
	}
	for _, replay := range []Evidence{second, diagnosticEvidence(t, f, "work-two-retry", "work-two", entry.Executable)} {
		sources.proofs[replay.Source] = diagnosticProof(entry, replay)
		result, err := f.s.ReconcileAdoptions(ctx, f.p, "root", replay.Source)
		if err != nil || len(result) != 1 || result[0].State != "loaded_only" || result[0].Revision != entry.Revision+2 {
			t.Fatalf("same Work counted again: %+v %v", result, err)
		}
	}
	f.restart(t, nil)
	f.s.cfg.Sources = sources
	restored, found, err := f.s.RecallVersion(ctx, f.p, "root", entry.ID, entry.Revision+2)
	if err != nil || !found || restored.Experience.State != "active" || len(restored.ValidationWorks) != 2 {
		t.Fatalf("historical proof revisions lost on restart: %+v %v %v", restored, found, err)
	}
}

func TestDiagnosticOldProofRejectsChangedMethodSemantics(t *testing.T) {
	cases := []struct {
		name   string
		change func(*employee.Experience)
	}{
		{name: "title", change: func(x *employee.Experience) { x.Title = "更新后的方法标题" }},
		{name: "content", change: func(x *employee.Experience) { x.Content = "更新后的操作步骤必须重新核验。" }},
		{name: "code", change: func(x *employee.Experience) { x.Executable.SourceDigest = strings.Repeat("d", 64) }},
		{name: "compiled code", change: func(x *employee.Experience) { x.Executable.CompiledDigest = strings.Repeat("d", 64) }},
		{name: "runtime", change: func(x *employee.Experience) { x.Executable.RuntimeDigest = strings.Repeat("d", 64) }},
		{name: "sdk", change: func(x *employee.Experience) { x.Executable.SDKVersion = "2" }},
		{name: "entry point", change: func(x *employee.Experience) { x.Executable.EntryPoint = "changed" }},
		{name: "schema", change: func(x *employee.Experience) {
			x.Executable.InputSchema = json.RawMessage(`{"type":"object","required":["query"]}`)
		}},
		{name: "tools", change: func(x *employee.Experience) { x.Executable.RequiredTools = []string{"metrics.query"} }},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			f, _, entry, first, second := parallelDiagnosticFixture(t)
			ctx := context.Background()
			if _, err := f.s.ReconcileAdoptions(ctx, f.p, "root", first.Source); err != nil {
				t.Fatal(err)
			}
			changed, err := f.s.commitExperience(ctx, f.p, "root", entry.ID, "semantic-change", test.name, test.name, entry.Revision+1, employee.ExecutionScope{}, func(v *StoredExperience, _ time.Time) error {
				v.Experience.Executable = cloneExecutable(v.Experience.Executable)
				test.change(&v.Experience)
				v.Experience.State = "candidate"
				v.ValidationWorks, v.DiagnosticValidations = nil, nil
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			result, err := f.s.ReconcileAdoptions(ctx, f.p, "root", second.Source)
			if err != nil || len(result) != 1 || result[0].State != "loaded_only" || result[0].Revision != changed.Revision {
				t.Fatalf("old proof adopted changed semantics: %+v %v", result, err)
			}
			page, err := f.s.Experience(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root", EntryID: entry.ID})
			if err != nil || len(page.Items) != 1 || page.Items[0].State != "candidate" {
				t.Fatalf("changed method inherited activation: %+v %v", page, err)
			}
		})
	}
}

func TestDiagnosticActualRevisionMustExistAndMatchMethodKind(t *testing.T) {
	f, sources, entry, first, _ := parallelDiagnosticFixture(t)
	ctx := context.Background()
	for _, revision := range []uint64{0, entry.Revision + 1} {
		proof := sources.proofs[first.Source]
		proof.EntryRevision = revision
		sources.proofs[first.Source] = proof
		result, err := f.s.ReconcileAdoptions(ctx, f.p, "root", first.Source)
		if err != nil || len(result) != 1 || result[0].State != "loaded_only" {
			t.Fatalf("unavailable revision accepted: %+v %v", result, err)
		}
	}
	head := StoredExperience{Experience: entry}
	head.Experience.Revision = entry.Revision + 2
	if _, err := f.s.applicationMethodRevision(ctx, f.p, "root", head, entry.Revision+1); !errors.Is(err, employee.ErrNotReady) {
		t.Fatalf("missing historical revision accepted: %v", err)
	}
	head.Experience.Kind = "instruction"
	if _, err := f.s.applicationMethodRevision(ctx, f.p, "root", head, entry.Revision); !errors.Is(err, employee.ErrNotReady) {
		t.Fatalf("changed method kind accepted: %v", err)
	}
}
