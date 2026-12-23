package employeelearning

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func confirmationFixture(t *testing.T) (*learningFixture, *publisherFixture, employee.Experience) {
	t.Helper()
	f := newLearningFixture(t)
	publisher := &publisherFixture{}
	f.restart(t, publisher)
	x, err := f.s.CorrectExperience(context.Background(), f.p, "instruction", employee.CorrectExperienceRequest{EmployeeID: "root", Title: "检查发布", Content: "发布前检查构建产物和输出。", ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws-one"}})
	if err != nil {
		t.Fatal(err)
	}
	f.s.cfg.Planner = plannerFixture{plan: func(q PlanningRequest) ([]FormationPlan, error) {
		if q.Intent != "检查发布结果" || !q.NewEmployee {
			t.Errorf("actual goal lost: %+v", q)
		}
		return onePlan(q), nil
	}}
	return f, publisher, x
}
func confirmationRequest(x employee.Experience) FormRequest {
	return FormRequest{EmployeeID: "root", WorkspaceID: "ws-one", Name: "检查发布结果", Intent: "检查发布结果", RequireConfirmation: true, ExperienceRefs: []ExperienceRef{{EmployeeID: x.EmployeeID, EntryID: x.ID, Revision: x.Revision}}}
}
func previewFormation(t *testing.T, f *learningFixture, x employee.Experience) Formation {
	t.Helper()
	ctx := context.Background()
	queued, err := f.s.Form(ctx, f.p, "form-confirm", confirmationRequest(x))
	if err != nil {
		t.Fatal(err)
	}
	preview, err := f.s.Process(ctx, f.p, "root", queued.ID)
	if err != nil {
		t.Fatal(err)
	}
	if preview.State != "awaiting_confirmation" || preview.Plan == nil || preview.LeaseUntil != nil {
		t.Fatalf("invalid preview %+v", preview)
	}
	return preview
}

// 确认前无发布、重启后确认只排队、同 key 重放与原 worker 继续是同一持久操作。
func TestConfirmationPreviewRestartAndIdempotentCreation(t *testing.T) {
	f, publisher, x := confirmationFixture(t)
	ctx := context.Background()
	preview := previewFormation(t, f, x)
	if publisher.skills+publisher.roles+publisher.hires != 0 {
		t.Fatal("preview published")
	}
	pending, err := f.s.Pending(ctx, f.p, "root")
	if err != nil || len(pending) != 0 {
		t.Fatalf("preview enqueued %+v %v", pending, err)
	}
	f.restart(t, publisher)
	confirmed, err := f.s.Confirm(ctx, f.p, "root", preview.ID, "confirm", preview.Revision)
	if err != nil || !confirmed.Confirmed || confirmed.State != "queued" || publisher.hires != 0 {
		t.Fatalf("confirm %+v %v", confirmed, err)
	}
	again, err := f.s.Confirm(ctx, f.p, "root", preview.ID, "confirm", preview.Revision)
	if err != nil || again.Revision != confirmed.Revision {
		t.Fatalf("replay %+v %v", again, err)
	}
	if _, err = f.s.Confirm(ctx, f.p, "root", preview.ID, "confirm", preview.Revision+1); !errors.Is(err, employee.ErrIdempotencyConflict) {
		t.Fatalf("changed key input %v", err)
	}
	complete, err := f.s.Process(ctx, f.p, "root", preview.ID)
	if err != nil || complete.State != "completed" || publisher.skills != 1 || publisher.roles != 1 || publisher.hires != 1 {
		t.Fatalf("creation %+v %v %+v", complete, err, publisher)
	}
}
func TestConfirmationRejectsVersionChangeAndExpiredRevision(t *testing.T) {
	f, publisher, x := confirmationFixture(t)
	ctx := context.Background()
	preview := previewFormation(t, f, x)
	if _, err := f.s.Confirm(ctx, f.p, "root", preview.ID, "stale", preview.Revision-1); !errors.Is(err, employee.ErrRevisionConflict) {
		t.Fatalf("stale revision %v", err)
	}
	_, err := f.s.CorrectExperience(ctx, f.p, "correct", employee.CorrectExperienceRequest{EmployeeID: "root", EntryID: x.ID, ExpectedRevision: x.Revision, Title: x.Title, Content: "发布前检查新的构建结果。", ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws-one"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.Confirm(ctx, f.p, "root", preview.ID, "confirm", preview.Revision); !errors.Is(err, employee.ErrRevisionConflict) {
		t.Fatalf("stale source %v", err)
	}
	view, err := f.s.PublicFormation(ctx, f.p, preview)
	if err != nil || view.Plan != nil || view.FailureCode != "learning.source_changed" || len(view.SourceDetails) != 1 || view.SourceDetails[0].Available || view.SourceDetails[0].UnavailableReason != "revision_changed" {
		t.Fatalf("stale preview leaked plan %+v %v", view, err)
	}
	if publisher.skills != 0 {
		t.Fatal("stale source published")
	}
}
func TestConfirmationRejectsUnavailableAndForgedSourceScope(t *testing.T) {
	f, _, x := confirmationFixture(t)
	ctx := context.Background()
	candidate := confirmationCandidate(t, f)
	request := confirmationRequest(candidate)
	request.ExperienceRefs[0].Generalized = true
	if _, err := f.s.Form(ctx, f.p, "candidate-selection", request); !errors.Is(err, employee.ErrNotReady) {
		t.Fatalf("candidate admitted %v", err)
	}
	request = confirmationRequest(x)
	request.WorkspaceID = "ws-two"
	request.ExperienceRefs[0].WorkspaceID = "ws-two"
	request.ExperienceRefs[0].Generalized = true
	if _, err := f.s.Form(ctx, f.p, "forged-scope", request); !errors.Is(err, employee.ErrForbidden) {
		t.Fatalf("forged scope admitted %v", err)
	}
}
func TestFormationCatalogPaginationAndPersistentHistory(t *testing.T) {
	f, _, x := confirmationFixture(t)
	ctx := context.Background()
	confirmationCandidate(t, f)
	sources, err := f.s.FormationSources(ctx, f.p, "ws-one", 1, 1)
	if err != nil || sources.Total != 2 || len(sources.Items) != 1 {
		t.Fatalf("sources %+v %v", sources, err)
	}
	second, err := f.s.FormationSources(ctx, f.p, "ws-one", 2, 1)
	if err != nil || second.Items[0].EntryID == sources.Items[0].EntryID {
		t.Fatalf("second %+v %v", second, err)
	}
	preview := previewFormation(t, f, x)
	f.restart(t, nil)
	history, err := f.s.Formations(ctx, f.p, "", "ws-one", 1, 1)
	if err != nil || history.Total != 1 || history.Items[0].ID != preview.ID || len(history.Items[0].SourceDetails) != 1 || history.Items[0].Plan == nil {
		t.Fatalf("history %+v %v", history, err)
	}
	other, err := f.s.Formations(ctx, f.p, "", "ws-two", 1, 1)
	if err != nil || other.Total != 0 {
		t.Fatalf("scope leak %+v %v", other, err)
	}
}
func TestConfirmationSourceRevokedAfterConfirmPreventsPublication(t *testing.T) {
	f, publisher, _ := confirmationFixture(t)
	ctx := context.Background()
	x := verifiedMethod(t, f, "回滚检查")
	preview := previewFormation(t, f, x)
	confirmed, err := f.s.Confirm(ctx, f.p, "root", preview.ID, "confirm", preview.Revision)
	if err != nil {
		t.Fatal(err)
	}
	for source := range f.sources.values {
		f.sources.denied[source] = true
	}
	view, err := f.s.PublicFormation(ctx, f.p, confirmed)
	if err != nil || view.Plan != nil || len(view.SourceDetails) != 0 {
		t.Fatalf("revoked source leaked %+v %v", view, err)
	}
	failed, err := f.s.Process(ctx, f.p, "root", preview.ID)
	if !errors.Is(err, employee.ErrForbidden) || failed.State != "failed" || publisher.skills != 0 {
		t.Fatalf("revocation %+v %v %+v", failed, err, publisher)
	}
}
func TestConfirmationRejectsPlannerChangingOutputToSkill(t *testing.T) {
	f, publisher, x := confirmationFixture(t)
	f.s.cfg.Planner = plannerFixture{plan: func(q PlanningRequest) ([]FormationPlan, error) {
		plans := onePlan(q)
		plans[0].OutputKind = "skill"
		return plans, nil
	}}
	queued, err := f.s.Form(context.Background(), f.p, "invalid-plan", confirmationRequest(x))
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.s.Process(context.Background(), f.p, "root", queued.ID)
	if !errors.Is(err, employee.ErrInvalid) || publisher.skills != 0 {
		t.Fatalf("wrong output admitted %v", err)
	}
}

func confirmationCandidate(t *testing.T, f *learningFixture) employee.Experience {
	t.Helper()
	e := f.evidence(t, "candidate", "work-candidate", true)
	if err := f.s.Distill(context.Background(), f.p, "root", e); err != nil {
		t.Fatal(err)
	}
	page, err := f.s.Experience(context.Background(), f.p, employee.ExperienceQuery{EmployeeID: "root", Kind: "method"})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("candidate %+v %v", page, err)
	}
	return page.Items[0]
}

type formationDirectoryFixture struct{ employeeDirectoryFixture }

func (formationDirectoryFixture) Get(ctx context.Context, p iam.Principal, id string, scope employee.ExecutionScope) (employee.View, error) {
	if id == "specialist" && p.SubjectID == "alice" {
		return employee.View{Instance: employee.Instance{EmployeeID: id, OwnerUserID: "alice", Kind: employee.Professional, Lifecycle: employee.Active, DisplayName: "检查员"}}, nil
	}
	return employeeDirectoryFixture{}.Get(ctx, p, id, scope)
}
func (formationDirectoryFixture) List(_ context.Context, p iam.Principal, q employee.ListRequest) (employee.Page, error) {
	return employee.Page{Items: []employee.View{{Instance: employee.Instance{EmployeeID: "root", OwnerUserID: p.SubjectID, Kind: employee.Root, Lifecycle: employee.Active}}, {Instance: employee.Instance{EmployeeID: "specialist", OwnerUserID: p.SubjectID, Kind: employee.Professional, Lifecycle: employee.Active}}, {Instance: employee.Instance{EmployeeID: "foreign", OwnerUserID: "bob", Kind: employee.Professional, Lifecycle: employee.Active}}}, Total: 3}, nil
}
func TestConfirmationMultipleEmployeesKeepSourceIdentityAndOwnerIsolation(t *testing.T) {
	f, publisher, x := confirmationFixture(t)
	f.s.cfg.Employees = formationDirectoryFixture{}
	ctx := context.Background()
	other, err := f.s.CorrectExperience(ctx, f.p, "specialist-instruction", employee.CorrectExperienceRequest{EmployeeID: "specialist", Title: "验证输出", Content: "检查发布后输出的完整性。", ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws-one"}})
	if err != nil {
		t.Fatal(err)
	}
	request := confirmationRequest(x)
	request.ExperienceRefs = append(request.ExperienceRefs, ExperienceRef{EmployeeID: other.EmployeeID, EntryID: other.ID, Revision: other.Revision})
	queued, err := f.s.Form(ctx, f.p, "multiple-employees", request)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := f.s.Process(ctx, f.p, "root", queued.ID)
	if err != nil || len(preview.Plan.MethodGroups) != 2 {
		t.Fatalf("multi source %+v %v", preview, err)
	}
	sources, err := f.s.FormationSources(ctx, f.p, "ws-one", 1, 50)
	if err != nil || sources.Total != 2 {
		t.Fatalf("catalog %+v %v", sources, err)
	}
	if _, err = f.s.Confirm(ctx, f.p, "root", queued.ID, "confirm", preview.Revision); err != nil {
		t.Fatal(err)
	}
	complete, err := f.s.Process(ctx, f.p, "root", queued.ID)
	if err != nil || complete.State != "completed" || publisher.skills != 2 {
		t.Fatalf("multi publish %+v %v", complete, err)
	}
}
func TestConfirmationPartialCreationResumesWithoutRepublishingSkill(t *testing.T) {
	f, publisher, x := confirmationFixture(t)
	ctx := context.Background()
	preview := previewFormation(t, f, x)
	if _, err := f.s.Confirm(ctx, f.p, "root", preview.ID, "confirm", preview.Revision); err != nil {
		t.Fatal(err)
	}
	publisher.roleFailure = true
	partial, err := f.s.Process(ctx, f.p, "root", preview.ID)
	if err == nil || partial.State != "partial" || len(partial.Artifacts) != 1 || partial.Stage != "role" {
		t.Fatalf("partial %+v %v", partial, err)
	}
	f.restart(t, publisher)
	publisher.roleFailure = false
	if _, err = f.s.Retry(ctx, f.p, "root", preview.ID, "retry", partial.Revision); err != nil {
		t.Fatal(err)
	}
	complete, err := f.s.Process(ctx, f.p, "root", preview.ID)
	if err != nil || complete.State != "completed" || publisher.skills != 1 || publisher.hires != 1 {
		t.Fatalf("resume %+v %v %+v", complete, err, publisher)
	}
	replay, err := f.s.Confirm(ctx, f.p, "root", preview.ID, "confirm", preview.Revision)
	if err != nil || replay.ID != complete.ID {
		t.Fatalf("late replay %+v %v", replay, err)
	}
}
func TestConfirmationCandidateAvailabilityAndExcludedSource(t *testing.T) {
	f, _, x := confirmationFixture(t)
	ctx := context.Background()
	candidate := confirmationCandidate(t, f)
	page, err := f.s.FormationSources(ctx, f.p, "ws-one", 1, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range page.Items {
		if source.EntryID == candidate.ID && (source.Available || source.UnavailableReason != "needs_validation") {
			t.Fatalf("candidate available %+v", source)
		}
	}
	excluded, err := f.s.ExcludeExperience(ctx, f.p, "exclude", employee.ExcludeExperienceRequest{EmployeeID: "root", EntryID: x.ID, ExpectedRevision: x.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.Form(ctx, f.p, "excluded", confirmationRequest(excluded)); !errors.Is(err, employee.ErrNotReady) {
		t.Fatalf("excluded admitted %v", err)
	}
}

// 同一确认键的并发重放都能找回事实，不同键争用同一版本时只有一个被接受。
func TestConfirmationConcurrentCAS(t *testing.T) {
	for _, sameKey := range []bool{true, false} {
		t.Run(map[bool]string{true: "same-key", false: "different-key"}[sameKey], func(t *testing.T) {
			f, publisher, x := confirmationFixture(t)
			preview := previewFormation(t, f, x)
			start := make(chan struct{})
			results := make(chan error, 2)
			for i := range 2 {
				go func() {
					<-start
					key := "confirm"
					if !sameKey && i == 1 {
						key = "other-confirm"
					}
					_, err := f.s.Confirm(context.Background(), f.p, "root", preview.ID, key, preview.Revision)
					results <- err
				}()
			}
			close(start)
			success := 0
			for range 2 {
				err := <-results
				if err == nil {
					success++
					continue
				}
				if !errors.Is(err, employee.ErrRevisionConflict) {
					t.Errorf("unexpected CAS error %v", err)
				}
			}
			expected := 1
			if sameKey {
				expected = 2
			}
			if success != expected || publisher.skills != 0 {
				t.Fatalf("accepted=%d expected=%d publisher=%+v", success, expected, publisher)
			}
			pending, err := f.s.Pending(context.Background(), f.p, "root")
			if err != nil || len(pending) != 1 {
				t.Fatalf("queued facts %+v %v", pending, err)
			}
		})
	}
}

func TestFormationCatalogBoundariesAndHistoryOrdering(t *testing.T) {
	f, _, x := confirmationFixture(t)
	ctx := context.Background()
	defaults, err := f.s.FormationSources(ctx, f.p, "ws-one", 0, 0)
	if err != nil || defaults.Page != 1 || defaults.Size != 20 {
		t.Fatalf("defaults %+v %v", defaults, err)
	}
	if page, err := f.s.FormationSources(ctx, f.p, "ws-one", 1000001, 1); err != nil || len(page.Items) != 0 {
		t.Fatalf("large valid page: %+v %v", page, err)
	}
	for _, q := range []struct{ page, size int }{{-1, 1}, {1, 51}, {int(^uint(0) >> 1), 50}} {
		if _, err = f.s.FormationSources(ctx, f.p, "ws-one", q.page, q.size); !errors.Is(err, employee.ErrInvalid) {
			t.Fatalf("invalid sources pagination %+v %v", q, err)
		}
		if _, err = f.s.Formations(ctx, f.p, "", "ws-one", q.page, q.size); !errors.Is(err, employee.ErrInvalid) {
			t.Fatalf("invalid history pagination %+v %v", q, err)
		}
	}
	if _, err = f.s.FormationSources(ctx, f.p, "forbidden", 1, 20); !errors.Is(err, employee.ErrForbidden) {
		t.Fatalf("unauthorized sources %v", err)
	}
	if _, err = f.s.Formations(ctx, f.p, "", "forbidden", 1, 20); !errors.Is(err, employee.ErrForbidden) {
		t.Fatalf("unauthorized history %v", err)
	}
	first, err := f.s.Form(ctx, f.p, "earlier", confirmationRequest(x))
	if err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(time.Minute)
	second, err := f.s.Form(ctx, f.p, "later", confirmationRequest(x))
	if err != nil {
		t.Fatal(err)
	}
	page, err := f.s.Formations(ctx, f.p, "root", "ws-one", 1, 1)
	if err != nil || page.Total != 2 || page.Items[0].ID != second.ID {
		t.Fatalf("history order %+v %v", page, err)
	}
	page, err = f.s.Formations(ctx, f.p, "root", "ws-one", 2, 1)
	if err != nil || page.Items[0].ID != first.ID {
		t.Fatalf("history next page %+v %v", page, err)
	}
	page, err = f.s.Formations(ctx, f.p, "other", "ws-one", 1, 20)
	if err != nil || page.Total != 0 {
		t.Fatalf("employee filter %+v %v", page, err)
	}
}
func TestFormationSourceAvailabilityContract(t *testing.T) {
	cases := []struct {
		name       string
		experience employee.Experience
		reason     string
	}{
		{"counterexample", employee.Experience{State: "counterexample"}, "counterexample"},
		{"personal instruction", employee.Experience{Kind: "instruction", State: "active"}, "scope_not_reusable"},
		{"validated from personal workspace", employee.Experience{Kind: "method", State: "active", Generalized: true}, "scope_not_reusable"},
		{"personal conversation in workspace", employee.Experience{Kind: "method", State: "active", WorkspaceID: "ws-one", Generalized: true, AudienceKind: "personal"}, "scope_not_reusable"},
		{"group", employee.Experience{State: "active", AudienceKind: "group", AudienceID: "group"}, "scope_not_reusable"},
		{"project", employee.Experience{Kind: "instruction", State: "active", WorkspaceID: "ws-one", ProjectID: "other"}, "scope_not_reusable"},
		{"unverified-transfer", employee.Experience{Kind: "method", State: "active", WorkspaceID: "ws-one"}, "scope_not_reusable"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			source := formationSource(test.experience, "employee", "ws-one", "")
			if source.Available || source.UnavailableReason != test.reason {
				t.Fatalf("unavailable source admitted %+v", source)
			}
		})
	}
}

type revokingFormationPublisher struct {
	*publisherFixture
	sources *sourcesFixture
}

func (p *revokingFormationPublisher) Skill(ctx context.Context, principal iam.Principal, f Formation, entries []employee.Experience) (Artifact, error) {
	artifact, err := p.publisherFixture.Skill(ctx, principal, f, entries)
	for source := range p.sources.values {
		p.sources.denied[source] = true
	}
	return artifact, err
}

// 首个技能发布后撤权，后续技能和 Role 必须停止，已完成产物仍在 partial 回执中。
func TestConfirmationReauthorizesEachSkillPublication(t *testing.T) {
	f, publisher, _ := confirmationFixture(t)
	first := verifiedMethod(t, f, "构建检查")
	second := verifiedMethod(t, f, "回滚检查")
	ctx := context.Background()
	request := confirmationRequest(first)
	request.ExperienceRefs = append(request.ExperienceRefs, ExperienceRef{EmployeeID: second.EmployeeID, EntryID: second.ID, Revision: second.Revision})
	queued, err := f.s.Form(ctx, f.p, "revoke-mid-publication", request)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := f.s.Process(ctx, f.p, "root", queued.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.Confirm(ctx, f.p, "root", queued.ID, "confirm", preview.Revision); err != nil {
		t.Fatal(err)
	}
	f.s.cfg.Publisher = &revokingFormationPublisher{publisherFixture: publisher, sources: f.sources}
	partial, err := f.s.Process(ctx, f.p, "root", queued.ID)
	if !errors.Is(err, employee.ErrForbidden) || partial.State != "partial" || len(partial.Artifacts) != 1 || publisher.skills != 1 || publisher.roles != 0 || publisher.hires != 0 {
		t.Fatalf("revocation lost publication boundary: %+v %v %+v", partial, err, publisher)
	}
}
