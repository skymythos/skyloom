package employeelearning

import (
	"context"
	"errors"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"testing"
)

type publisherFixture struct {
	skills, roles, hires int
	roleFailure          bool
	hireFailure          bool
}

func (f *publisherFixture) Skill(context.Context, iam.Principal, Formation, []employee.Experience) (Artifact, error) {
	f.skills++
	return Artifact{Kind: "skill", ID: "skill-one", Name: "发布检查", Version: "1.0.0", Digest: "skill-digest", ReleaseID: "skill-release"}, nil
}
func (f *publisherFixture) Role(context.Context, iam.Principal, Formation, []employee.Experience, Artifact) (Artifact, error) {
	f.roles++
	if f.roleFailure {
		return Artifact{}, errors.New("role publish unavailable")
	}
	return Artifact{Kind: "role", ID: "role-one", Name: "发布员", Version: "1.0.0", Digest: "role-digest", ReleaseID: "role-release"}, nil
}
func (f *publisherFixture) RoleWithSkills(ctx context.Context, p iam.Principal, formation Formation, entries []employee.Experience, skills []Artifact) (Artifact, error) {
	return f.Role(ctx, p, formation, entries, skills[0])
}
func (f *publisherFixture) Hire(context.Context, iam.Principal, Formation, Artifact) (string, error) {
	f.hires++
	if f.hireFailure {
		return "employee-formed", employee.ErrUnavailable
	}
	return "employee-formed", nil
}
func TestFileFormationIdempotencyPartialAndRestart(t *testing.T) {
	f := newLearningFixture(t)
	publisher := &publisherFixture{roleFailure: true}
	f.restart(t, publisher)
	ctx := context.Background()
	instruction, e := f.s.CorrectExperience(ctx, f.p, "instruction", employee.CorrectExperienceRequest{EmployeeID: "root", Title: "发布前检查", Content: "每次发布前检查构建产物。", ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws-one"}})
	if e != nil {
		t.Fatal(e)
	}
	request := FormRequest{EmployeeID: "root", WorkspaceID: "ws-one", Name: "发布检查员", Intent: "从验证经验培养发布员工", ExperienceIDs: []string{instruction.ID}}
	queued, e := f.s.Form(ctx, f.p, "form", request)
	if e != nil || queued.State != "queued" {
		t.Fatalf("form %v %v", queued, e)
	}
	replay, e := f.s.Form(ctx, f.p, "form", request)
	if e != nil || queued.ID != replay.ID {
		t.Fatalf("form replay %v", e)
	}
	changed := request
	changed.Intent = "different"
	if _, e = f.s.Form(ctx, f.p, "form", changed); !errors.Is(e, employee.ErrIdempotencyConflict) {
		t.Fatalf("different form payload %v", e)
	}
	partial, e := f.s.Process(ctx, f.p, "root", queued.ID)
	if e == nil || partial.State != "partial" || len(partial.Artifacts) != 1 || publisher.skills != 1 || publisher.hires != 0 {
		t.Fatalf("partial receipt %v %v publisher=%+v", partial, e, publisher)
	}
	f.restart(t, publisher)
	saved, e := f.s.Formation(ctx, f.p, "root", queued.ID)
	if e != nil || saved.State != "partial" || len(saved.Artifacts) != 1 {
		t.Fatalf("restart partial %v %v", saved, e)
	}
	publisher.roleFailure = false
	retry, e := f.s.Retry(ctx, f.p, "root", queued.ID, "retry", saved.Revision)
	if e != nil || retry.State != "queued" {
		t.Fatalf("retry %v %v", retry, e)
	}
	complete, e := f.s.Process(ctx, f.p, "root", queued.ID)
	if e != nil || complete.State != "completed" || complete.FormedEmployeeID != "employee-formed" || publisher.skills != 1 || publisher.roles != 2 || publisher.hires != 1 {
		t.Fatalf("resume original stage %v %v publisher=%+v", complete, e, publisher)
	}
	if _, e = f.s.Process(ctx, f.p, "root", queued.ID); e != nil || publisher.hires != 1 {
		t.Fatalf("completed replay hired again %v", e)
	}
}
func TestFileFormationCandidateCannotClaimCompleted(t *testing.T) {
	f := newLearningFixture(t)
	entry := f.candidate(t)
	publisher := &publisherFixture{}
	f.restart(t, publisher)
	ctx := context.Background()
	queued, e := f.s.Form(ctx, f.p, "candidate", FormRequest{EmployeeID: "root", WorkspaceID: "ws-one", ProjectID: "project-one", Name: "发布检查员", Intent: "培养", ExperienceIDs: []string{entry.ID}})
	if e != nil {
		t.Fatal(e)
	}
	result, e := f.s.Process(ctx, f.p, "root", queued.ID)
	if !errors.Is(e, employee.ErrNotReady) || result.State == "completed" || publisher.skills != 0 || publisher.hires != 0 {
		t.Fatalf("candidate falsely formed %v %v %+v", result, e, publisher)
	}
}

func TestFileFormationCreatedEmployeeDoesNotSkipFailedConfiguration(t *testing.T) {
	f := newLearningFixture(t)
	publisher := &publisherFixture{hireFailure: true}
	f.restart(t, publisher)
	ctx := context.Background()
	v, err := f.s.CorrectExperience(ctx, f.p, "instruction", employee.CorrectExperienceRequest{EmployeeID: "root", Title: "执行交代", Content: "执行明确交代的方法。", ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws-one"}})
	if err != nil {
		t.Fatal(err)
	}
	queued, err := f.s.Form(ctx, f.p, "form", FormRequest{EmployeeID: "root", WorkspaceID: "ws-one", Name: "执行员", Intent: "执行", ExperienceIDs: []string{v.ID}})
	if err != nil {
		t.Fatal(err)
	}
	partial, err := f.s.Process(ctx, f.p, "root", queued.ID)
	if err == nil || partial.FormedEmployeeID != "employee-formed" || partial.EmployeeConfigured || partial.State != "partial" {
		t.Fatalf("partial config %+v %v", partial, err)
	}
	f.restart(t, publisher)
	publisher.hireFailure = false
	if _, err = f.s.Retry(ctx, f.p, "root", queued.ID, "retry", partial.Revision); err != nil {
		t.Fatal(err)
	}
	complete, err := f.s.Process(ctx, f.p, "root", queued.ID)
	if err != nil || !complete.EmployeeConfigured || complete.State != "completed" || publisher.hires != 2 || publisher.skills != 1 || publisher.roles != 1 {
		t.Fatalf("configuration skipped %+v %v %+v", complete, err, publisher)
	}
}

func TestFileAutomaticSkillRequiresIndependentAppliedTestedWorks(t *testing.T) {
	f := newLearningFixture(t)
	ctx := context.Background()
	entry := f.candidate(t)
	publisher := &publisherFixture{}
	f.restart(t, publisher)
	if result, err := f.s.Automatic(ctx, f.p, "root"); err != nil || len(result) != 0 {
		t.Fatalf("confidence became auto output %+v %v", result, err)
	}
	applicationSource := Source{WorkspaceID: "ws-one", ProjectID: "project-two", ConversationID: "second-conversation", TurnID: "application"}
	f.sources.values[applicationSource] = ResolvedSource{WorkID: "work-two", Outcome: "success", Text: "不同项目真实应用", TestsExecuted: true}
	application, captureErr := f.s.Capture(ctx, f.p, "root", applicationSource)
	if captureErr != nil {
		t.Fatal(captureErr)
	}
	if err := f.s.ValidateApplication(ctx, f.p, "root", entry.ID, entry.Revision, application, true); err != nil {
		t.Fatal(err)
	}
	result, err := f.s.Automatic(ctx, f.p, "root")
	if err != nil || len(result) != 1 || result[0].OutputKind != "skill" || !result[0].Automatic {
		t.Fatalf("true pattern not queued %+v %v", result, err)
	}
	complete, err := f.s.Process(ctx, f.p, "root", result[0].ID)
	if err != nil || complete.State != "completed" || len(complete.Artifacts) != 1 || publisher.skills != 1 || publisher.roles != 0 || publisher.hires != 0 {
		t.Fatalf("skill-only incorrectly made employee %+v %v %+v", complete, err, publisher)
	}
	f.restart(t, publisher)
	again, err := f.s.Automatic(ctx, f.p, "root")
	if err != nil || len(again) != 1 || again[0].ID != complete.ID || again[0].State != "completed" {
		t.Fatalf("restart automatic duplicated %+v %v", again, err)
	}
}

type historicalSourcesFixture struct {
	*sourcesFixture
	calls int
	pages []SourcePage
}

func (f *historicalSourcesFixture) HistoricalSources(_ context.Context, _ iam.Principal, _ string, ws, project, cursor string, _ int) (SourcePage, error) {
	f.calls++
	index := 0
	if cursor != "" {
		index = 1
	}
	if index >= len(f.pages) {
		return SourcePage{}, nil
	}
	return f.pages[index], nil
}
func TestFileGoalOnlyFormationScansHistoryAcrossRestartAndKeepsCandidate(t *testing.T) {
	f := newLearningFixture(t)
	ctx := context.Background()
	publisher := &publisherFixture{}
	f.restart(t, publisher)
	one := Source{WorkspaceID: "ws-one", ProjectID: "project-one", ConversationID: "c-one", TurnID: "t-one"}
	two := Source{WorkspaceID: "ws-two", ProjectID: "project-two", ConversationID: "c-two", TurnID: "t-two"}
	f.sources.values[one] = ResolvedSource{Outcome: "failure", Text: "失败工作不得假验证"}
	f.sources.values[two] = ResolvedSource{Outcome: "success", Text: "成功工作仍没有applied证据"}
	catalog := &historicalSourcesFixture{sourcesFixture: f.sources, pages: []SourcePage{{Items: []AssignedSource{{EmployeeID: "root", Source: one}}, HasMore: true, NextCursor: "first"}, {Items: []AssignedSource{{EmployeeID: "root", Source: two}}, Unavailable: []string{"legacy:unassigned"}}}}
	f.s.cfg.Sources = catalog
	f.s.cfg.Planner = plannerFixture{plan: func(q PlanningRequest) ([]FormationPlan, error) { return onePlan(q), nil }}
	queued, err := f.s.Form(ctx, f.p, "goal", FormRequest{WorkspaceID: "ws-one", Intent: "分析历史形成发布职责"})
	if err != nil || queued.State != "queued" || queued.Request.Name == "" {
		t.Fatalf("goal-only request rejected %+v %v", queued, err)
	}
	batch, err := f.s.Process(ctx, f.p, "root", queued.ID)
	if err != nil || batch.State != "queued" || batch.Coverage.ScanComplete || batch.Coverage.SourcesCaptured != 1 {
		t.Fatalf("first batch %+v %v", batch, err)
	}
	f.restart(t, publisher)
	f.s.cfg.Sources = catalog
	f.s.cfg.Planner = plannerFixture{plan: func(q PlanningRequest) ([]FormationPlan, error) { return onePlan(q), nil }}
	result, err := f.s.Process(ctx, f.p, "root", queued.ID)
	if !errors.Is(err, employee.ErrNotReady) || result.State != "needs_validation" || !result.Coverage.ScanComplete || result.Coverage.SourcesCaptured != 2 || len(result.ExperienceRefs) != 2 || publisher.skills != 0 {
		t.Fatalf("broad source candidate falsely published %+v %v %+v", result, err, publisher)
	}
	if result.ExperienceRefs[0].WorkspaceID == result.ExperienceRefs[1].WorkspaceID || len(result.Coverage.Unavailable) != 1 {
		t.Fatalf("source scopes/coverage lost %+v", result)
	}
}
func TestFileProjectInstructionCannotBecomeGlobalBaseline(t *testing.T) {
	f := newLearningFixture(t)
	ctx := context.Background()
	publisher := &publisherFixture{}
	f.restart(t, publisher)
	x, err := f.s.CorrectExperience(ctx, f.p, "project", employee.CorrectExperienceRequest{EmployeeID: "root", Title: "项目规则", Content: "只适用于此项目的业务规则。", ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws-one", ProjectID: "project-one"}})
	if err != nil {
		t.Fatal(err)
	}
	queued, err := f.s.Form(ctx, f.p, "formation", FormRequest{WorkspaceID: "ws-one", ProjectID: "project-one", Intent: "培养项目员工", ExperienceIDs: []string{x.ID}})
	if err != nil {
		t.Fatal(err)
	}
	result, err := f.s.Process(ctx, f.p, "root", queued.ID)
	if !errors.Is(err, employee.ErrNotReady) || result.State != "needs_validation" || publisher.skills != 0 || publisher.roles != 0 {
		t.Fatalf("project instruction widened %+v %v %+v", result, err, publisher)
	}
}

func TestPersonalInstructionsStayInEmployeeMemoryAcrossFormation(t *testing.T) {
	f := newLearningFixture(t)
	publisher := &publisherFixture{}
	f.restart(t, publisher)
	ctx := t.Context()
	entry, err := f.s.CorrectExperience(ctx, f.p, "personal-instruction", employee.CorrectExperienceRequest{
		EmployeeID: "root", Title: "我的工作偏好", Content: "在我个人的工作总结中保留复核记录。",
	})
	if err != nil {
		t.Fatal(err)
	}
	selection := FormRequest{EmployeeID: "root", WorkspaceID: "ws-one", Intent: "按工作经验培养"}
	selection.ExperienceRefs = []ExperienceRef{{EmployeeID: "root", EntryID: entry.ID, Revision: entry.Revision, WorkspaceID: "ws-one", Generalized: true}}
	selection.RequireConfirmation = true
	if _, err = f.s.Form(ctx, f.p, "confirmation", selection); !errors.Is(err, employee.ErrNotReady) {
		t.Fatalf("confirmation accepted forged origin: %v", err)
	}
	selection.RequireConfirmation = false
	selection.ExperienceRefs = nil
	selection.ExperienceIDs = []string{entry.ID}
	queued, err := f.s.Form(ctx, f.p, "normal", selection)
	if err != nil {
		t.Fatal(err)
	}
	result, err := f.s.Process(ctx, f.p, "root", queued.ID)
	if !errors.Is(err, employee.ErrNotReady) || result.State != "needs_validation" || len(result.Artifacts) != 0 || publisher.skills != 0 || publisher.roles != 0 {
		t.Fatalf("personal instruction produced a shared asset: %+v, %v, %+v", result, err, publisher)
	}
	page, err := f.s.Experience(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root", Scope: "personal", EntryID: entry.ID})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != entry.ID || page.Items[0].State != "active" {
		t.Fatalf("personal instruction unavailable after formation: %+v, %v", page, err)
	}
}

func TestRetiredFormationCannotReturnOrReusePersonalArtifacts(t *testing.T) {
	f := newLearningFixture(t)
	ctx := t.Context()
	legacy := Formation{
		ID: "retired", EmployeeID: "root", Revision: 0, AssetScope: "self", State: "queued",
		Request:   FormRequest{WorkspaceID: "ws-one", Name: "旧个人产物"},
		Artifacts: []Artifact{{Kind: "skill", ID: "self:alice:skill:old"}},
	}
	legacy, err := f.s.saveFormation(ctx, f.p, legacy, "seed-retired")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.PublicFormation(ctx, f.p, legacy); !errors.Is(err, employee.ErrNotFound) {
		t.Fatalf("retired personal artifact accessible through detail: %v", err)
	}
	if page, err := f.s.Formations(ctx, f.p, "root", "ws-one", 1, 20); err != nil || len(page.Items) != 0 {
		t.Fatalf("retired formation listed: %+v, %v", page, err)
	}
	if pending, err := f.s.Pending(ctx, f.p, "root"); err != nil || len(pending) != 0 {
		t.Fatalf("retired formation scheduled: %+v, %v", pending, err)
	}
	if _, err = f.s.Process(ctx, f.p, "root", legacy.ID); !errors.Is(err, employee.ErrNotFound) {
		t.Fatalf("retired formation executed: %v", err)
	}
}
