package employeelearning

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	memorytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/personalmemory"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
)

type plannerFixture struct {
	plan func(PlanningRequest) ([]FormationPlan, error)
}

func (f plannerFixture) Plan(_ context.Context, _ iam.Principal, q PlanningRequest) ([]FormationPlan, error) {
	if f.plan != nil {
		return f.plan(q)
	}
	return nil, nil
}
func onePlan(q PlanningRequest) []FormationPlan {
	keys := []string{}
	groups := [][]string{}
	for _, x := range q.Candidates {
		keys = append(keys, x.Key)
		groups = append(groups, []string{x.Key})
	}
	if len(keys) == 0 {
		return nil
	}
	return []FormationPlan{{Name: "发布工程师", Responsibility: "交付软件发布", ExperienceKeys: keys, MethodGroups: groups, OutputKind: "employee"}}
}

type draftFixture struct{ title, content string }

func (f draftFixture) Distill(context.Context, personalmemory.DistillationRequest) ([]personalmemory.CandidateDraft, error) {
	return []personalmemory.CandidateDraft{{Title: f.title, Content: f.content}}, nil
}
func verifiedMethod(t *testing.T, f *learningFixture, name string) employee.Experience {
	t.Helper()
	ctx := context.Background()
	f.s.cfg.Distiller = memorytest.NativeDistiller(f.s.cfg.Memory, draftFixture{name, "执行" + name + "并检查输出。"})
	evidence := f.evidence(t, stable(name), "work-"+name, true)
	if err := f.s.Distill(ctx, f.p, "root", evidence); err != nil {
		t.Fatal(err)
	}
	page, err := f.s.Experience(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root"})
	if err != nil {
		t.Fatal(err)
	}
	var entry employee.Experience
	for _, x := range page.Items {
		if x.Title == name {
			entry = x
		}
	}
	source := Source{WorkspaceID: "ws-one", ProjectID: "project-two", ConversationID: "apply-" + name, TurnID: "apply"}
	f.sources.values[source] = ResolvedSource{WorkID: "apply-work-" + name, Outcome: "success", TestsExecuted: true, Text: "执行检查"}
	application, err := f.s.Capture(ctx, f.p, "root", source)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.s.ValidateApplication(ctx, f.p, "root", entry.ID, entry.Revision, application, true); err != nil {
		t.Fatal(err)
	}
	page, err = f.s.Experience(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root", EntryID: entry.ID})
	if err != nil {
		t.Fatal(err)
	}
	return page.Items[0]
}
func TestRootFormsFirstProfessionalFromCoherentResponsibility(t *testing.T) {
	f := newLearningFixture(t)
	publisher := &publisherFixture{}
	f.restart(t, publisher)
	verifiedMethod(t, f, "检查构建")
	verifiedMethod(t, f, "验证回滚")
	f.s.cfg.Planner = plannerFixture{plan: func(q PlanningRequest) ([]FormationPlan, error) { return onePlan(q), nil }}
	ctx := context.Background()
	forms, err := f.s.Automatic(ctx, f.p, "root")
	if err != nil || len(forms) != 1 || forms[0].OutputKind != "employee" {
		t.Fatalf("root failed to form responsibility: %+v %v", forms, err)
	}
	done, err := f.s.Process(ctx, f.p, "root", forms[0].ID)
	if err != nil || done.State != "completed" || publisher.skills != 2 || publisher.roles != 1 || publisher.hires != 1 {
		t.Fatalf("first employee: %+v %v", done, err)
	}
	again, err := f.s.Automatic(ctx, f.p, "root")
	if err != nil || again[0].ID != done.ID {
		t.Fatalf("repeat: %+v %v", again, err)
	}
}
func TestAutomaticKeepsUnrelatedMethodsSeparate(t *testing.T) {
	f := newLearningFixture(t)
	verifiedMethod(t, f, "检查构建")
	verifiedMethod(t, f, "分析客户流失")
	f.s.cfg.Planner = plannerFixture{plan: func(q PlanningRequest) ([]FormationPlan, error) {
		out := []FormationPlan{}
		for _, x := range q.Candidates {
			out = append(out, FormationPlan{Name: x.Experience.Title, Responsibility: x.Experience.Title, ExperienceKeys: []string{x.Key}, MethodGroups: [][]string{{x.Key}}, OutputKind: "skill"})
		}
		return out, nil
	}}
	forms, err := f.s.Automatic(context.Background(), f.p, "root")
	if err != nil || len(forms) != 2 {
		t.Fatalf("separate outputs %+v %v", forms, err)
	}
	for _, form := range forms {
		if form.OutputKind != "skill" || len(form.ExperienceIDs) != 1 {
			t.Fatalf("mixed unrelated methods %+v", form)
		}
	}
}

func TestGoalUsesOnlyRelevantExperienceAndRejectsInventedReferences(t *testing.T) {
	f := newLearningFixture(t)
	publisher := &publisherFixture{}
	f.restart(t, publisher)
	ctx := context.Background()
	wanted, err := f.s.CorrectExperience(ctx, f.p, "release", employee.CorrectExperienceRequest{EmployeeID: "root", Title: "发布检查", Content: "检查发布产物", ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws-one"}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.s.CorrectExperience(ctx, f.p, "customer", employee.CorrectExperienceRequest{EmployeeID: "root", Title: "客户分析", Content: "分析客户数据", ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws-one"}})
	if err != nil {
		t.Fatal(err)
	}
	f.s.cfg.Sources = &historicalSourcesFixture{sourcesFixture: f.sources}
	f.s.cfg.Planner = plannerFixture{plan: func(q PlanningRequest) ([]FormationPlan, error) {
		if q.Intent != "培养发布检查" || len(q.Candidates) != 2 {
			t.Fatalf("goal input %+v", q)
		}
		key := experienceKey(wanted)
		return []FormationPlan{{Name: "发布检查", Responsibility: q.Intent, ExperienceKeys: []string{key}, MethodGroups: [][]string{{key}}, OutputKind: "skill"}}, nil
	}}
	q, err := f.s.Form(ctx, f.p, "goal-filter", FormRequest{WorkspaceID: "ws-one", Intent: "培养发布检查"})
	if err != nil {
		t.Fatal(err)
	}
	done, err := f.s.Process(ctx, f.p, "root", q.ID)
	if err != nil || done.State != "completed" || len(done.ExperienceRefs) != 1 || done.ExperienceRefs[0].EntryID != wanted.ID || publisher.roles != 0 {
		t.Fatalf("goal ignored %+v %v", done, err)
	}
	f.s.cfg.Planner = plannerFixture{plan: func(q PlanningRequest) ([]FormationPlan, error) {
		return []FormationPlan{{Name: "bad", Responsibility: "bad", ExperienceKeys: []string{"foreign/id"}, MethodGroups: [][]string{{"foreign/id"}}, OutputKind: "skill"}}, nil
	}}
	q, err = f.s.Form(ctx, f.p, "invalid-plan", FormRequest{WorkspaceID: "ws-one", Intent: "无权引用"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.Process(ctx, f.p, "root", q.ID); !errors.Is(err, employee.ErrInvalid) {
		t.Fatalf("invented reference accepted %v", err)
	}
}

type professionalDirectory struct{ employeeDirectoryFixture }

func (d professionalDirectory) Get(ctx context.Context, p iam.Principal, id string, scope employee.ExecutionScope) (employee.View, error) {
	if id == "professional" {
		return employee.View{Instance: employee.Instance{EmployeeID: id, OwnerUserID: p.SubjectID, Kind: employee.Professional, Lifecycle: employee.Active}, Responsibility: "交付软件发布"}, nil
	}
	return d.employeeDirectoryFixture.Get(ctx, p, id, scope)
}
func (d professionalDirectory) List(context.Context, iam.Principal, employee.ListRequest) (employee.Page, error) {
	return employee.Page{Total: 2, Items: []employee.View{{Instance: employee.Instance{EmployeeID: "root", Kind: employee.Root, Lifecycle: employee.Active}}, {Instance: employee.Instance{EmployeeID: "professional", OwnerUserID: "alice", Kind: employee.Professional, Lifecycle: employee.Active}, Responsibility: "交付软件发布"}}}, nil
}

type improvingPublisher struct {
	publisherFixture
	s *Service
}

func (p *improvingPublisher) Improve(ctx context.Context, principal iam.Principal, f Formation, entries []employee.Experience, id string) error {
	return p.s.ImproveEmployee(ctx, principal, f, entries, id)
}
func TestFormationImprovesExistingProfessionalPreservingEvidence(t *testing.T) {
	f := newLearningFixture(t)
	f.s.cfg.Employees = professionalDirectory{}
	verifiedMethod(t, f, "检查构建")
	verifiedMethod(t, f, "验证回滚")
	publisher := &improvingPublisher{s: f.s}
	f.s.cfg.Publisher = publisher
	f.s.cfg.Planner = plannerFixture{plan: func(q PlanningRequest) ([]FormationPlan, error) {
		plans := onePlan(q)
		plans[0].ExistingEmployeeID = "professional"
		return plans, nil
	}}
	ctx := context.Background()
	forms, err := f.s.Automatic(ctx, f.p, "root")
	if err != nil {
		t.Fatal(err)
	}
	done, err := f.s.Process(ctx, f.p, "root", forms[0].ID)
	if err != nil || done.FormedEmployeeID != "professional" || publisher.skills != 0 || publisher.roles != 0 || publisher.hires != 0 {
		t.Fatalf("existing employee recreated %+v %v", done, err)
	}
	values, err := f.s.experiences(ctx, f.p, employee.ExperienceQuery{EmployeeID: "professional"}, false)
	if err != nil || len(values) != 2 {
		t.Fatalf("improvement missing %+v %v", values, err)
	}
	for _, v := range values {
		if v.Experience.Kind != "method" || len(v.Sources) != 2 || len(v.ValidationWorks) != 1 || v.Experience.State != "active" {
			t.Fatalf("evidence lost %+v", v)
		}
	}
}
func TestConcurrentRequestsShareOnePublicationSaga(t *testing.T) {
	f := newLearningFixture(t)
	publisher := &publisherFixture{}
	f.restart(t, publisher)
	ctx := context.Background()
	entry := verifiedMethod(t, f, "检查构建")
	f.s.cfg.Planner = plannerFixture{plan: func(q PlanningRequest) ([]FormationPlan, error) {
		out := onePlan(q)
		out[0].OutputKind = "skill"
		return out, nil
	}}
	a, err := f.s.Form(ctx, f.p, "a", FormRequest{WorkspaceID: "ws-one", ProjectID: "project-one", Intent: "发布", ExperienceIDs: []string{entry.ID}})
	if err != nil {
		t.Fatal(err)
	}
	b, err := f.s.Form(ctx, f.p, "b", FormRequest{WorkspaceID: "ws-one", ProjectID: "project-one", Intent: "发布", ExperienceIDs: []string{entry.ID}})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for _, id := range []string{a.ID, b.ID} {
		wg.Add(1)
		go func() { defer wg.Done(); _, _ = f.s.Process(ctx, f.p, "root", id) }()
	}
	wg.Wait()
	for _, id := range []string{a.ID, b.ID} {
		v, e := f.s.Formation(ctx, f.p, "root", id)
		if e != nil {
			t.Fatal(e)
		}
		if v.State == "failed" {
			_, e = f.s.Retry(ctx, f.p, "root", id, "retry-"+id, v.Revision)
			if e != nil {
				t.Fatal(e)
			}
		}
		if _, e = f.s.Process(ctx, f.p, "root", id); e != nil {
			t.Fatal(e)
		}
	}
	if publisher.skills != 1 || publisher.roles != 0 {
		t.Fatalf("duplicate side effects %+v", publisher)
	}
}

func (p *skillFailurePublisher) Skill(_ context.Context, _ iam.Principal, f Formation, entries []employee.Experience) (Artifact, error) {
	if len(entries) != 1 {
		return Artifact{}, errors.New("unrelated methods mixed in one skill")
	}
	p.calls[f.ID]++
	if p.first == "" {
		p.first = f.ID
	} else if !p.failed {
		p.failed = true
		return Artifact{}, employee.ErrUnavailable
	}
	return Artifact{Kind: "skill", ID: f.ID, Name: f.Request.Name, Version: "1.0.0", Digest: "digest-" + f.ID, ReleaseID: "release-" + f.ID}, nil
}
func TestMultiMethodFormationResumesOnlyUnconfirmedSkill(t *testing.T) {
	f := newLearningFixture(t)
	verifiedMethod(t, f, "检查构建")
	verifiedMethod(t, f, "验证回滚")
	publisher := &skillFailurePublisher{calls: map[string]int{}}
	f.s.cfg.Publisher = publisher
	f.s.cfg.Planner = plannerFixture{plan: func(q PlanningRequest) ([]FormationPlan, error) { return onePlan(q), nil }}
	ctx := context.Background()
	forms, err := f.s.Automatic(ctx, f.p, "root")
	if err != nil {
		t.Fatal(err)
	}
	partial, err := f.s.Process(ctx, f.p, "root", forms[0].ID)
	if err == nil || partial.State != "partial" || len(partial.Artifacts) != 1 || publisher.roles != 0 {
		t.Fatalf("skill partial %+v %v", partial, err)
	}
	_, err = f.s.Retry(ctx, f.p, "root", partial.ID, "retry-method", partial.Revision)
	if err != nil {
		t.Fatal(err)
	}
	done, err := f.s.Process(ctx, f.p, "root", partial.ID)
	if err != nil || done.State != "completed" || len(done.Artifacts) != 3 || publisher.calls[publisher.first] != 1 || publisher.roles != 1 || publisher.hires != 1 {
		t.Fatalf("saga repeated confirmed skill %+v %v calls=%+v", done, err, publisher.calls)
	}
}
func TestEquivalentMethodCannotMergeAcrossProjectScope(t *testing.T) {
	f := newLearningFixture(t)
	f.candidate(t)

	source := Source{WorkspaceID: "ws-one", ProjectID: "project-two", ConversationID: "another", TurnID: "turn"}
	f.sources.values[source] = ResolvedSource{Outcome: "success", WorkID: "another", Text: "相同方法", TestsExecuted: true}
	evidence, err := f.s.Capture(context.Background(), f.p, "root", source)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.s.Distill(context.Background(), f.p, "root", evidence); err != nil {
		t.Fatal(err)
	}
	page, err := f.s.Experience(context.Background(), f.p, employee.ExperienceQuery{EmployeeID: "root"})
	if err != nil || len(page.Items) != 2 {
		t.Fatalf("project scopes merged %+v %v", page, err)
	}
}

func TestAutomaticPlanningCachesStableInputAcrossRestart(t *testing.T) {
	f := newLearningFixture(t)
	verifiedMethod(t, f, "检查构建")
	calls := 0
	planner := plannerFixture{plan: func(q PlanningRequest) ([]FormationPlan, error) {
		calls++
		plans := onePlan(q)
		plans[0].OutputKind = "skill"
		return plans, nil
	}}
	f.s.cfg.Planner = planner
	first, err := f.s.Automatic(context.Background(), f.p, "root")
	if err != nil || len(first) != 1 {
		t.Fatalf("first %+v %v", first, err)
	}
	f.restart(t, nil)
	f.s.cfg.Planner = planner
	second, err := f.s.Automatic(context.Background(), f.p, "root")
	if err != nil || len(second) != 1 || calls != 1 || first[0].ID != second[0].ID {
		t.Fatalf("repeated paid planning calls=%d result=%+v err=%v", calls, second, err)
	}
}
func TestAutomaticPlanningFailureHasPersistentBoundedBackoff(t *testing.T) {
	f := newLearningFixture(t)
	verifiedMethod(t, f, "检查构建")
	calls := 0
	planner := plannerFixture{plan: func(PlanningRequest) ([]FormationPlan, error) { calls++; return nil, employee.ErrUnavailable }}
	f.s.cfg.Planner = planner
	if _, err := f.s.Automatic(context.Background(), f.p, "root"); err == nil {
		t.Fatal("dependency error hidden")
	}
	f.restart(t, nil)
	f.s.cfg.Planner = planner
	for range 3 {
		if _, err := f.s.Automatic(context.Background(), f.p, "root"); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatalf("backoff lost across restart: %d", calls)
	}
	for range 7 {
		f.now = f.now.Add(time.Hour)
		_, _ = f.s.Automatic(context.Background(), f.p, "root")
	}
	if calls != 5 {
		t.Fatalf("retry budget not bounded: %d", calls)
	}
}

type skillFailurePublisher struct {
	publisherFixture
	calls  map[string]int
	first  string
	failed bool
}
