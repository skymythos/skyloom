package employeelearning

import (
	"context"
	"errors"
	"testing"
	"time"

	memorytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/personalmemory"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store/memstore"
	recordstest "github.com/SkyMythos-ai/fusion-harness/libraries/testkit/records"
)

type employeeDirectoryFixture struct{}

func (employeeDirectoryFixture) Get(_ context.Context, p iam.Principal, id string, scope employee.ExecutionScope) (employee.View, error) {
	if p.SubjectID != "alice" || id != "root" {
		return employee.View{}, employee.ErrNotFound
	}
	if scope.WorkspaceID != "" && !p.CanAccessWorkspace(scope.WorkspaceID) {
		return employee.View{}, employee.ErrForbidden
	}
	return employee.View{Instance: employee.Instance{EmployeeID: id, OwnerUserID: p.SubjectID, Kind: employee.Root, Lifecycle: employee.Active}}, nil
}
func (employeeDirectoryFixture) EnsureRoot(_ context.Context, p iam.Principal) (employee.Instance, error) {
	if p.SubjectID != "alice" {
		return employee.Instance{}, employee.ErrForbidden
	}
	return employee.Instance{EmployeeID: "root", OwnerUserID: p.SubjectID, Kind: employee.Root}, nil
}

type sourcesFixture struct {
	values   map[Source]ResolvedSource
	denied   map[Source]bool
	failures map[Source]error
	failure  error
}

func (f *sourcesFixture) Resolve(_ context.Context, p iam.Principal, s Source) (ResolvedSource, error) {
	if f.failure != nil {
		return ResolvedSource{}, f.failure
	}
	if err := f.failures[s]; err != nil {
		return ResolvedSource{}, err
	}
	if p.SubjectID != "alice" || !p.CanAccessWorkspace(s.WorkspaceID) || f.denied[s] {
		return ResolvedSource{}, employee.ErrForbidden
	}
	v, ok := f.values[s]
	if !ok {
		return ResolvedSource{}, employee.ErrNotFound
	}
	return v, nil
}

type distillerFixture struct{}

func (distillerFixture) Distill(context.Context, personalmemory.DistillationRequest) ([]personalmemory.CandidateDraft, error) {
	return []personalmemory.CandidateDraft{{Title: "发布前检查", Content: "检查构建产物并核对测试结果。"}}, nil
}

type learningFixture struct {
	store   store.Store
	s       *Service
	sources *sourcesFixture
	root    string
	now     time.Time
	p       iam.Principal
}

func newLearningFixture(t *testing.T) *learningFixture {
	t.Helper()
	f := &learningFixture{root: t.TempDir(), now: time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC), sources: &sourcesFixture{values: map[Source]ResolvedSource{}, denied: map[Source]bool{}, failures: map[Source]error{}}, p: iam.Principal{SubjectID: "alice", Status: iam.UserActive, WorkspaceIDs: []string{"ws-one", "ws-two"}}}
	f.restart(t, nil)
	return f
}
func (f *learningFixture) restart(t *testing.T, publisher Publisher) {
	t.Helper()
	if f.store == nil {
		f.store = memstore.New()
	}
	backend, e := recordstest.New(recordstest.Config{Root: f.root, Now: func() time.Time { return f.now }})
	if e != nil {
		t.Fatal(e)
	}
	f.s, e = New(Config{Memory: f.store, Records: backend, Employees: employeeDirectoryFixture{}, Sources: f.sources, Distiller: memorytest.NativeDistiller(f.store, distillerFixture{}), Publisher: publisher, Now: func() time.Time { return f.now }})
	if e != nil {
		t.Fatal(e)
	}
}
func (f *learningFixture) evidence(t *testing.T, turn, work string, tested bool) Evidence {
	t.Helper()
	source := Source{WorkspaceID: "ws-one", ProjectID: "project-one", ConversationID: "conversation", TurnID: turn}
	f.sources.values[source] = ResolvedSource{WorkID: work, Outcome: "success", Text: "完成发布检查", TestsExecuted: tested}
	e, err := f.s.Capture(context.Background(), f.p, "root", source)
	if err != nil {
		t.Fatal(err)
	}
	return e
}
func (f *learningFixture) candidate(t *testing.T) employee.Experience {
	t.Helper()
	e := f.evidence(t, "original", "work-one", true)
	if err := f.s.Distill(context.Background(), f.p, "root", e); err != nil {
		t.Fatal(err)
	}
	list, err := f.s.Experience(context.Background(), f.p, employee.ExperienceQuery{EmployeeID: "root"})
	if err != nil || len(list.Items) != 1 {
		t.Fatalf("candidate %v %v", list, err)
	}
	return list.Items[0]
}
func TestFileEmployeeLearningIdentityScopeAndRevocation(t *testing.T) {
	f := newLearningFixture(t)
	entry := f.candidate(t)
	ctx := context.Background()
	if entry.State != "candidate" {
		t.Fatal("model confidence became active")
	}
	if _, e := f.s.Experience(ctx, iam.Principal{SubjectID: "bob", Status: iam.UserActive, WorkspaceIDs: []string{"ws-one"}}, employee.ExperienceQuery{EmployeeID: "root"}); !errors.Is(e, employee.ErrNotFound) {
		t.Fatalf("cross owner %v", e)
	}
	list, e := f.s.Experience(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root", ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws-two"}})
	if e != nil || len(list.Items) != 0 {
		t.Fatalf("cross workspace %v %v", list, e)
	}
	list, e = f.s.Experience(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root", ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws-one", ProjectID: "project-two"}})
	if e != nil || len(list.Items) != 0 {
		t.Fatalf("cross project %v %v", list, e)
	}
	source := Source{WorkspaceID: "ws-one", ProjectID: "project-one", ConversationID: "conversation", TurnID: "original"}
	f.sources.denied[source] = true
	list, e = f.s.Experience(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root"})
	if e != nil || len(list.Items) != 0 {
		t.Fatalf("revoked source content leaked %v %v", list, e)
	}
	evidence, e := f.s.Evidence(ctx, f.p, "root")
	if e != nil || len(evidence) != 0 {
		t.Fatalf("revoked evidence leaked %v %v", evidence, e)
	}
}

func TestWorkRecordsRetainEvidenceAndTaskSourceAfterScopeFiltering(t *testing.T) {
	f := newLearningFixture(t)
	ctx := t.Context()
	first := Source{TaskID: "task-one", WorkNodeID: "verify", Attempt: 1, Generation: 1, TaskSnapshotGeneration: 2, WorkspaceID: "ws-one", ProjectID: "project-one", ConversationID: "task:task-one", TurnID: "attempt-one"}
	second := first
	second.Attempt, second.TurnID = 2, "attempt-two"
	other := Source{WorkspaceID: "ws-two", ProjectID: "project-two", ConversationID: "chat-one", TurnID: "turn-one"}
	for _, source := range []Source{first, second, other} {
		f.sources.values[source] = ResolvedSource{WorkID: "task-one", Outcome: "success", Text: "完成检查"}
		if _, err := f.s.Capture(ctx, f.p, "root", source); err != nil {
			t.Fatal(err)
		}
	}
	q := employee.WorkRecordsQuery{EmployeeID: "root", ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws-one", ProjectID: "project-one"}, Page: 1, Size: 20}
	page, err := f.s.WorkRecords(ctx, f.p, q)
	if err != nil || page.Total != 2 || len(page.Items) != 2 {
		t.Fatalf("scoped Task records: %+v %v", page, err)
	}
	ids := map[string]bool{}
	for _, record := range page.Items {
		if record.EvidenceID == "" || record.TaskID != "task-one" || record.WorkID != "task-one" || record.WorkspaceID != "ws-one" {
			t.Fatalf("Task provenance lost: %+v", record)
		}
		ids[record.EvidenceID] = true
	}
	if len(ids) != 2 {
		t.Fatalf("two attempts collapsed to one evidence: %+v", page.Items)
	}
	f.sources.denied[first] = true
	page, err = f.s.WorkRecords(ctx, f.p, q)
	if err != nil || page.Items[0].TurnID != second.TurnID {
		t.Fatalf("revoked evidence leaked: %+v %v", page, err)
	}
	q.ExecutionScope = employee.ExecutionScope{WorkspaceID: "ws-two"}
	page, err = f.s.WorkRecords(ctx, f.p, q)
	if err != nil || page.Items[0].TaskID != "" || page.Items[0].ConversationID != "chat-one" {
		t.Fatalf("legacy Chat source changed: %+v %v", page, err)
	}
}

// 旧证据不保存展示正文；重新读取时必须使用当前授权来源，且不能改变幂等指纹。
func TestWorkRecordsReadCurrentSourceMetadata(t *testing.T) {
	f := newLearningFixture(t)
	ctx := t.Context()
	first := f.evidence(t, "first", "", false)
	second := f.evidence(t, "second", "", false)
	for i, evidence := range []Evidence{first, second} {
		resolved := f.sources.values[evidence.Source]
		resolved.Title = []string{"请求一", "请求二"}[i]
		resolved.SourceTitle = []string{"会话一", "会话二"}[i]
		resolved.SourceMessageID = []string{"消息一", "消息二"}[i]
		f.sources.values[evidence.Source] = resolved
		if _, err := f.s.Capture(ctx, f.p, "root", evidence.Source); err != nil {
			t.Fatalf("展示字段改变了指纹: %v", err)
		}
	}
	page, err := f.s.WorkRecords(ctx, f.p, employee.WorkRecordsQuery{EmployeeID: "root"})
	if err != nil || page.Total != 2 {
		t.Fatalf("工作记录: %+v %v", page, err)
	}
	for _, record := range page.Items {
		index := 0
		if record.TurnID == "second" {
			index = 1
		}
		if record.WorkID != "" || record.Title != []string{"请求一", "请求二"}[index] || record.SourceTitle != []string{"会话一", "会话二"}[index] || record.SourceMessageID != []string{"消息一", "消息二"}[index] {
			t.Fatalf("来源信息错误: %+v", record)
		}
	}
	temporaryFailure := errors.New("source temporarily unavailable")
	f.sources.failure = temporaryFailure
	if _, err := f.s.WorkRecords(ctx, f.p, employee.WorkRecordsQuery{EmployeeID: "root"}); !errors.Is(err, temporaryFailure) {
		t.Fatalf("来源暂时故障未返回: %v", err)
	}
	f.sources.failure = nil
	f.sources.denied[first.Source] = true
	delete(f.sources.values, second.Source)
	page, err = f.s.WorkRecords(ctx, f.p, employee.WorkRecordsQuery{EmployeeID: "root"})
	if err != nil || page.Total != 0 {
		t.Fatalf("失效来源泄露: %+v %v", page, err)
	}
}

func TestFileEmployeeLearningLoadedAndIndependentWorkValidation(t *testing.T) {
	f := newLearningFixture(t)
	entry := f.candidate(t)
	ctx := context.Background()
	next := f.evidence(t, "next", "work-two", true)
	if e := f.s.ValidateApplication(ctx, f.p, "root", entry.ID, entry.Revision, next, false); e != nil {
		t.Fatal(e)
	}
	list, e := f.s.Experience(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root"})
	if e != nil || list.Items[0].State != "candidate" {
		t.Fatalf("loaded became applied %v %v", list, e)
	}
	if e = f.s.ValidateApplication(ctx, f.p, "root", entry.ID, entry.Revision, next, true); e != nil {
		t.Fatal(e)
	}
	list, e = f.s.Experience(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root"})
	if e != nil || list.Items[0].State != "active" {
		t.Fatalf("real new work not active %v %v", list, e)
	}
	all, e := f.s.experiences(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root"}, false)
	if e != nil || len(all[0].ValidationWorks) != 1 {
		t.Fatalf("work count %v %v", all, e)
	}
	// 同Work另一Turn只是补查；不得再形成独立成功样本。
	sameWork := f.evidence(t, "follow-up", "work-two", true)
	if e = f.s.ValidateApplication(ctx, f.p, "root", entry.ID, list.Items[0].Revision, sameWork, true); e != nil && !errors.Is(e, employee.ErrNotReady) {
		t.Fatal(e)
	}
	all, e = f.s.experiences(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root"}, false)
	if e != nil || len(all[0].ValidationWorks) != 1 {
		t.Fatalf("same Work count inflated %v %v", all, e)
	}
}
func TestFileEmployeeLearningSameOriginalWorkIsNotValidation(t *testing.T) {
	f := newLearningFixture(t)
	entry := f.candidate(t)
	followup := f.evidence(t, "repair", "work-one", true)
	err := f.s.ValidateApplication(context.Background(), f.p, "root", entry.ID, entry.Revision, followup, true)
	if !errors.Is(err, employee.ErrNotReady) {
		t.Fatalf("original Work repair validated itself: %v", err)
	}
}
func TestFileEmployeeLearningUntestedEvidenceIsNotValidation(t *testing.T) {
	f := newLearningFixture(t)
	entry := f.candidate(t)
	untested := f.evidence(t, "unchecked", "work-two", false)
	err := f.s.ValidateApplication(context.Background(), f.p, "root", entry.ID, entry.Revision, untested, true)
	if !errors.Is(err, employee.ErrNotReady) {
		t.Fatalf("untested evidence validated method: %v", err)
	}
}
func TestFileEmployeeLearningCorrectionCASReplayAndExclusion(t *testing.T) {
	f := newLearningFixture(t)
	ctx := context.Background()
	entry := f.candidate(t)
	q := employee.CorrectExperienceRequest{EmployeeID: "root", EntryID: entry.ID, ExpectedRevision: entry.Revision, Title: entry.Title, Content: "发布前额外核对回滚产物。", ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws-one", ProjectID: "project-one"}}
	corrected, e := f.s.CorrectExperience(ctx, f.p, "correct", q)
	if e != nil || corrected.Revision != entry.Revision+1 {
		t.Fatalf("correction %v %v", corrected, e)
	}
	f.now = f.now.Add(time.Minute)
	replay, e := f.s.CorrectExperience(ctx, f.p, "correct", q)
	if e != nil || replay.Revision != corrected.Revision {
		t.Fatalf("same command replay after time change %v %v", replay, e)
	}
	if _, e = f.s.CorrectExperience(ctx, f.p, "stale", q); !errors.Is(e, employee.ErrRevisionConflict) {
		t.Fatalf("stale correction %v", e)
	}
	conflict := q
	conflict.Content = "different"
	if _, e = f.s.CorrectExperience(ctx, f.p, "correct", conflict); e == nil {
		t.Fatal("same key different content accepted")
	}
	excluded, e := f.s.ExcludeExperience(ctx, f.p, "exclude", employee.ExcludeExperienceRequest{EmployeeID: "root", EntryID: entry.ID, ExpectedRevision: corrected.Revision, ExecutionScope: q.ExecutionScope})
	if e != nil || excluded.State != "excluded" {
		t.Fatalf("exclude %v %v", excluded, e)
	}
	f.restart(t, nil)
	original := f.evidence(t, "original", "work-one", true)
	if e = f.s.Distill(ctx, f.p, "root", original); e != nil {
		t.Fatal(e)
	}
	list, e := f.s.Experience(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root"})
	if e != nil || len(list.Items) != 0 {
		t.Fatalf("excluded resurrected %v %v", list, e)
	}
}
func TestFileEmployeeLearningCapturePayloadConflict(t *testing.T) {
	f := newLearningFixture(t)
	original := f.evidence(t, "same-event", "work-one", true)
	resolved := f.sources.values[original.Source]
	resolved.Outcome = "failure"
	f.sources.values[original.Source] = resolved
	if _, err := f.s.Capture(context.Background(), f.p, "root", original.Source); !errors.Is(err, employee.ErrIdempotencyConflict) && !errors.Is(err, employee.ErrRevisionConflict) {
		t.Fatalf("same event changed content accepted: %v", err)
	}
}

func TestFileEmployeeLearningExcludedSurvivesNewSourcesAndRestart(t *testing.T) {
	f := newLearningFixture(t)
	entry := f.candidate(t)
	ctx := context.Background()
	_, err := f.s.ExcludeExperience(ctx, f.p, "exclude-stable", employee.ExcludeExperienceRequest{EmployeeID: "root", EntryID: entry.ID, ExpectedRevision: entry.Revision, ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws-one", ProjectID: "project-one"}})
	if err != nil {
		t.Fatal(err)
	}
	f.restart(t, nil)
	newSource := f.evidence(t, "new-source", "work-two", true)
	if err = f.s.Distill(ctx, f.p, "root", newSource); err != nil {
		t.Fatal(err)
	}
	page, err := f.s.Experience(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root"})
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("new evidence revived excluded method %v %v", page, err)
	}
	history, err := f.s.ExperienceHistory(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root", EntryID: entry.ID})
	if err != nil || len(history.Items) < 2 || history.Items[0].Event == "" {
		t.Fatalf("excluded audit metadata lost %v %v", history, err)
	}
}
func TestFileEmployeeLearningCorrectionCannotBroadenSourceScope(t *testing.T) {
	f := newLearningFixture(t)
	entry := f.candidate(t)
	_, err := f.s.CorrectExperience(context.Background(), f.p, "broaden", employee.CorrectExperienceRequest{EmployeeID: "root", EntryID: entry.ID, ExpectedRevision: entry.Revision, Title: entry.Title, Content: "项目产物现在用于所有工作。"})
	if !errors.Is(err, employee.ErrForbidden) && !errors.Is(err, employee.ErrInvalid) {
		t.Fatalf("project method broadened to personal without authority: %v", err)
	}
}

func TestFileExperienceImmutableHistoryReplayAfterNewRevision(t *testing.T) {
	f := newLearningFixture(t)
	ctx := context.Background()
	q := employee.CorrectExperienceRequest{EmployeeID: "root", Title: "明确交代", Content: "第一次明确交代。"}
	original, err := f.s.CorrectExperience(ctx, f.p, "first", q)
	if err != nil {
		t.Fatal(err)
	}
	next := q
	next.EntryID = original.ID
	next.ExpectedRevision = original.Revision
	next.Content = "第二次明确交代。"
	second, err := f.s.CorrectExperience(ctx, f.p, "second", next)
	if err != nil {
		t.Fatal(err)
	}
	next.ExpectedRevision = second.Revision
	next.Content = "第三次明确交代。"
	if _, err = f.s.CorrectExperience(ctx, f.p, "third", next); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(time.Hour)
	f.restart(t, nil)
	replay, err := f.s.CorrectExperience(ctx, f.p, "first", q)
	if !errors.Is(err, employee.ErrRevisionConflict) {
		t.Fatalf("old command overwrote current native object: %+v %v", replay, err)
	}
	page, err := f.s.ExperienceHistory(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root", EntryID: original.ID, Size: 1})
	if err != nil || page.NextCursor == "" || len(page.Items) != 1 || page.Items[0].Content == nil || *page.Items[0].Content != "第一次明确交代。" {
		t.Fatalf("first history page %+v %v", page, err)
	}
	page, err = f.s.ExperienceHistory(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root", EntryID: original.ID, Size: 1, Cursor: page.NextCursor})
	if err != nil || len(page.Items) != 1 || page.Items[0].Content == nil || *page.Items[0].Content != "第二次明确交代。" || page.NextCursor == "" {
		t.Fatalf("second history page %+v %v", page, err)
	}
}

func TestFileExperienceScopeFilterBeforePagination(t *testing.T) {
	f := newLearningFixture(t)
	ctx := context.Background()
	for _, v := range []employee.CorrectExperienceRequest{
		{EmployeeID: "root", Title: "个人交代", Content: "个人偏好的执行方法。"},
		{EmployeeID: "root", Title: "工作区交代", Content: "工作区的执行方法。", ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws-one"}},
		{EmployeeID: "root", Title: "项目交代", Content: "项目的执行方法。", ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws-one", ProjectID: "project-one"}},
	} {
		if _, err := f.s.CorrectExperience(ctx, f.p, v.Title, v); err != nil {
			t.Fatal(err)
		}
	}
	for _, scope := range []string{"personal", "workspace", "project"} {
		page, err := f.s.Experience(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root", Scope: scope, Size: 1})
		if err != nil || len(page.Items) != 1 {
			t.Fatalf("filtered before pagination %s %+v %v", scope, page, err)
		}
	}
	if _, err := f.s.Experience(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root", Scope: "other"}); !errors.Is(err, employee.ErrInvalid) {
		t.Fatal(err)
	}
}

func (f *sourcesFixture) AuthorizeAudience(_ context.Context, p iam.Principal, kind, id string) error {
	if p.SubjectID != "alice" || kind != "group" || id != "group-one" {
		return employee.ErrForbidden
	}
	return nil
}
func TestFileEmployeeGroupExperienceDoesNotLeakIntoPrivate(t *testing.T) {
	f := newLearningFixture(t)
	ctx := context.Background()
	source := Source{WorkspaceID: "ws-one", ConversationID: "group-conversation", TurnID: "turn", AudienceKind: "group", AudienceID: "group-one"}
	f.sources.values[source] = ResolvedSource{WorkID: "group-work", Outcome: "success", Text: "群讨论形成方法", TestsExecuted: true}
	e, err := f.s.Capture(ctx, f.p, "root", source)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.s.Distill(ctx, f.p, "root", e); err != nil {
		t.Fatal(err)
	}
	private, err := f.s.Experience(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root"})
	if err != nil || len(private.Items) != 0 {
		t.Fatalf("group method leaked private %+v %v", private, err)
	}
	scope := employee.ExecutionScope{WorkspaceID: "ws-one", AudienceKind: "group", AudienceID: "group-one"}
	group, err := f.s.Experience(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root", ExecutionScope: scope})
	if err != nil || len(group.Items) != 1 || group.Items[0].AudienceID != "group-one" {
		t.Fatalf("group method unavailable %+v %v", group, err)
	}
	scope.AudienceID = "group-other"
	if _, err = f.s.Experience(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root", ExecutionScope: scope}); !errors.Is(err, employee.ErrForbidden) {
		t.Fatalf("cross group %v", err)
	}
	f.sources.denied[source] = true
	scope.AudienceID = "group-one"
	group, err = f.s.Experience(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root", ExecutionScope: scope})
	if err != nil || len(group.Items) != 0 {
		t.Fatalf("revoked group source leaked %+v %v", group, err)
	}
}

func TestFileEmployeeDelayedDeliveryDoesNotConflictCapture(t *testing.T) {
	f := newLearningFixture(t)
	e := f.evidence(t, "original", "work-one", false)
	current := f.sources.values[e.Source]
	current.TestsExecuted = true
	f.sources.values[e.Source] = current
	replay, err := f.s.Capture(context.Background(), f.p, "root", e.Source)
	if err != nil || replay.ID != e.ID {
		t.Fatalf("delayed trusted tests conflicted %+v %v", replay, err)
	}
}

type adoptionSourcesFixture struct {
	*sourcesFixture
	proof AdoptionProof
}

func (f *adoptionSourcesFixture) ResolveAdoption(context.Context, iam.Principal, Source, string, uint64) (AdoptionProof, error) {
	return f.proof, nil
}
func TestFileAdoptionAuthorityLoadedVersusApplied(t *testing.T) {
	f := newLearningFixture(t)
	ctx := context.Background()
	entry := f.candidate(t)
	source := Source{WorkspaceID: "ws-two", ProjectID: "project-two", ConversationID: "second", TurnID: "application"}
	f.sources.values[source] = ResolvedSource{WorkID: "work-two", Outcome: "success", Text: "实际应用方法", TestsExecuted: true}
	authority := &adoptionSourcesFixture{sourcesFixture: f.sources, proof: AdoptionProof{Loaded: true, EntryRevision: entry.Revision, WorkID: "work-two", TestsExecuted: true}}
	f.s.cfg.Sources = authority
	result, err := f.s.ReconcileAdoptions(ctx, f.p, "root", source)
	if err != nil || len(result) != 1 || result[0].State != "loaded_only" {
		t.Fatalf("load did not remain load %+v %v", result, err)
	}
	list, _ := f.s.Experience(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root"})
	if list.Items[0].State != "candidate" {
		t.Fatal("loaded became active")
	}
	authority.proof.Applied = true
	authority.proof.ArtifactDigest = "checked-artifact"
	authority.proof.ReceiptID = "real-method-use"
	result, err = f.s.ReconcileAdoptions(ctx, f.p, "root", source)
	if err != nil || result[0].State != "applied" {
		t.Fatalf("true application refused %+v %v", result, err)
	}
	list, _ = f.s.Experience(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root"})
	if list.Items[0].State != "active" || !list.Items[0].Generalized || list.Items[0].ProjectID != "project-one" || list.Items[0].WorkspaceID != "ws-one" {
		t.Fatalf("generalized proof lost original scope %+v", list)
	}
}

func TestUnconfirmedSourceCannotProduceOrRecallExperience(t *testing.T) {
	f := newLearningFixture(t)
	evidence := f.evidence(t, "original", "work-one", true)
	if err := f.s.Distill(t.Context(), f.p, "root", evidence); err != nil {
		t.Fatal(err)
	}
	rows, err := f.s.listExperience(t.Context(), f.p, "root")
	if err != nil || len(rows) != 1 {
		t.Fatalf("initial experience: %d %v", len(rows), err)
	}
	source := f.sources.values[evidence.Source]
	source.Unconfirmed = true
	f.sources.values[evidence.Source] = source
	if _, err = f.s.Capture(t.Context(), f.p, "root", evidence.Source); !errors.Is(err, employee.ErrNotReady) {
		t.Fatalf("unconfirmed evidence captured: %v", err)
	}
	if err = f.s.Distill(t.Context(), f.p, "root", evidence); err != nil {
		t.Fatal(err)
	}
	recalled, err := f.s.Recall(t.Context(), f.p, employee.ExperienceQuery{EmployeeID: "root", ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws-one", ProjectID: "project-one"}}, "发布")
	if err != nil || len(recalled) != 0 {
		t.Fatalf("unconfirmed source recalled: %+v %v", recalled, err)
	}
	rows, err = f.s.listExperience(t.Context(), f.p, "root")
	if err != nil || len(rows) != 1 {
		t.Fatalf("stored history was removed: %d %v", len(rows), err)
	}
}

func TestPersonalSandboxOfflineDegradesReadOnlyQueriesOnly(t *testing.T) {
	f := newLearningFixture(t)
	ctx := t.Context()

	chatEvidence := f.evidence(t, "chat-turn", "", false)
	if err := f.s.Distill(ctx, f.p, "root", chatEvidence); err != nil {
		t.Fatal(err)
	}
	taskSource := Source{WorkspaceID: "ws-one", ProjectID: "project-one", TaskID: "task-1", ConversationID: "task-conv", TurnID: "task-turn"}
	f.sources.values[taskSource] = ResolvedSource{WorkID: "work-task", Outcome: "success", Title: "定时巡检任务", Text: "完成巡检", TestsExecuted: true}
	taskEvidence, err := f.s.Capture(ctx, f.p, "root", taskSource)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.CorrectExperience(ctx, f.p, "instr-key", employee.CorrectExperienceRequest{EmployeeID: "root", Title: "交付前核对清单", Content: "交付前检查测试结果。", ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws-one"}}); err != nil {
		t.Fatal(err)
	}

	f.sources.failures[chatEvidence.Source] = employee.ErrSourceRuntimeUnavailable

	records, err := f.s.WorkRecords(ctx, f.p, employee.WorkRecordsQuery{EmployeeID: "root", ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws-one"}})
	if err != nil || len(records.Items) != 1 || records.Items[0].EvidenceID != taskEvidence.ID || len(records.UnavailableSources) != 1 || records.UnavailableSources[0] != employee.PersonalSandboxSource {
		t.Fatalf("work records degradation mismatch: %+v %v", records, err)
	}

	expPage, err := f.s.Experience(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root", ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws-one"}})
	if err != nil || len(expPage.Items) != 1 || expPage.Items[0].Title != "交付前核对清单" || len(expPage.UnavailableSources) != 1 || expPage.UnavailableSources[0] != employee.PersonalSandboxSource {
		t.Fatalf("experience degradation mismatch: %+v %v", expPage, err)
	}

	readable, err := f.s.ReadableEvidence(ctx, f.p, "root")
	if err != nil || len(readable) != 1 || readable[0].ID != taskEvidence.ID {
		t.Fatalf("readable evidence mismatch: %+v %v", readable, err)
	}

	if _, err = f.s.Evidence(ctx, f.p, "root"); !errors.Is(err, employee.ErrSourceRuntimeUnavailable) {
		t.Fatalf("strict Evidence swallowed runtime unavailable: %v", err)
	}
	if _, err = f.s.FeedbackWorkRecord(ctx, f.p, "root", chatEvidence.ID, employee.ExecutionScope{WorkspaceID: "ws-one"}); !errors.Is(err, employee.ErrSourceRuntimeUnavailable) {
		t.Fatalf("feedback lookup swallowed runtime unavailable: %v", err)
	}
	if _, err = f.s.FeedbackWorkRecord(ctx, f.p, "root", taskEvidence.ID, employee.ExecutionScope{WorkspaceID: "ws-one"}); err != nil {
		t.Fatalf("readable task feedback failed: %v", err)
	}

	// 普通存储/服务错误不能被当成 Sandbox 离线静默跳过。
	f.sources.failures[chatEvidence.Source] = errors.New("unexpected storage error")
	if _, err = f.s.WorkRecords(ctx, f.p, employee.WorkRecordsQuery{EmployeeID: "root", ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws-one"}}); err == nil {
		t.Fatal("unexpected error swallowed in WorkRecords")
	}
	if _, err = f.s.Experience(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root", ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws-one"}}); err == nil {
		t.Fatal("unexpected error swallowed in Experience")
	}
}
