package employeelearning

import (
	"context"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type draftPublisherFixture struct {
	publisherFixture
	draftKind string
}

func (f *draftPublisherFixture) Skill(ctx context.Context, p iam.Principal, formation Formation, entries []employee.Experience) (Artifact, error) {
	artifact, err := f.publisherFixture.Skill(ctx, p, formation, entries)
	if f.draftKind == "skill" {
		artifact.IsDraft, artifact.ReleaseID = true, ""
	}
	return artifact, err
}

func (f *draftPublisherFixture) Role(ctx context.Context, p iam.Principal, formation Formation, entries []employee.Experience, skill Artifact) (Artifact, error) {
	artifact, err := f.publisherFixture.Role(ctx, p, formation, entries, skill)
	if f.draftKind == "role" {
		artifact.IsDraft, artifact.ReleaseID = true, ""
	}
	return artifact, err
}

func TestFormationUnsavedArtifactsCannotReachConsumers(t *testing.T) {
	for _, kind := range []string{"skill", "role"} {
		t.Run(kind, func(t *testing.T) {
			f := newLearningFixture(t)
			publisher := &draftPublisherFixture{draftKind: kind}
			f.s.cfg.Publisher = publisher
			ctx := context.Background()
			entry, err := f.s.CorrectExperience(ctx, f.p, "instruction", employee.CorrectExperienceRequest{EmployeeID: "root", Title: "检查", Content: "核对构建产物。", ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws-one"}})
			if err != nil {
				t.Fatal(err)
			}
			queued, err := f.s.Form(ctx, f.p, "prepare-draft", FormRequest{EmployeeID: "root", WorkspaceID: "ws-one", Intent: "准备方法", ExperienceIDs: []string{entry.ID}})
			if err != nil {
				t.Fatal(err)
			}
			done, err := f.s.Process(ctx, f.p, "root", queued.ID)
			if !errors.Is(err, employee.ErrUnavailable) || done.State != "partial" || done.Stage == "awaiting_publication" || done.EmployeeConfigured || done.FormedEmployeeID != "" {
				t.Fatalf("draft activated: %+v %v", done, err)
			}
			if publisher.hires != 0 || kind == "skill" && publisher.roles != 0 {
				t.Fatalf("draft reached downstream consumers: %+v", publisher)
			}
			f.restart(t, publisher)
			replay, err := f.s.Process(ctx, f.p, "root", queued.ID)
			if !errors.Is(err, employee.ErrRevisionConflict) || replay.State != "partial" || publisher.skills != 1 || publisher.hires != 0 {
				t.Fatalf("restart activated draft: %+v %v %+v", replay, err, publisher)
			}
		})
	}
}

func TestPersonalExecutableFormationDoesNotPublishForExistingEmployee(t *testing.T) {
	f := newLearningFixture(t)
	ctx := context.Background()
	original := diagnosticEvidence(t, f, "original", "work-one", executableMethodFixture())
	entry := diagnosticCandidate(t, f, original)
	source := original.Source
	source.WorkspaceID, source.ProjectID, source.DiagnosticExecutionID = "ws-two", "project-two", "independent"
	f.sources.values[source] = ResolvedSource{EmployeeID: "root", WorkID: "work-two", Outcome: "unknown", Text: "独立核对请求回执。", Executable: cloneExecutable(entry.Executable)}
	next, err := f.s.Capture(ctx, f.p, "root", source)
	if err != nil {
		t.Fatal(err)
	}
	sources := &executableSourcesFixture{sourcesFixture: f.sources, proof: diagnosticProof(entry, next), code: []byte("export default async () => ({ok: true});")}
	f.s.cfg.Sources = sources
	if err := f.s.ValidateApplication(ctx, f.p, "root", entry.ID, entry.Revision, next, true); err != nil {
		t.Fatal(err)
	}
	publisher := &draftPublisherFixture{draftKind: "skill"}
	f.s.cfg.Publisher = publisher
	plan := &FormationPlan{ExistingEmployeeID: "root", OutputKind: "employee", MethodGroups: [][]string{{experienceKey(entry)}}}
	queued, err := f.s.Form(ctx, f.p, "code-draft", FormRequest{EmployeeID: "root", WorkspaceID: "ws-one", ProjectID: "project-one", Intent: "准备诊断方法", ExperienceIDs: []string{entry.ID}, Plan: plan})
	if err != nil {
		t.Fatal(err)
	}
	done, err := f.s.Process(ctx, f.p, "root", queued.ID)
	if !errors.Is(err, employee.ErrNotReady) || done.State != "needs_validation" || len(done.Artifacts) != 0 || publisher.skills != 0 || publisher.roles != 0 || publisher.hires != 0 {
		t.Fatalf("personal executable reached a shared asset publisher: %+v %v %+v", done, err, publisher)
	}
	alias, err := f.s.Form(ctx, f.p, "code-draft-alias", queued.Request)
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := f.s.Process(ctx, f.p, "root", alias.ID)
	if !errors.Is(err, employee.ErrNotReady) || replayed.State != "needs_validation" || len(replayed.Artifacts) != 0 || publisher.skills != 0 || publisher.hires != 0 {
		t.Fatalf("replayed personal executable reached consumers: %+v %v %+v", replayed, err, publisher)
	}
}
