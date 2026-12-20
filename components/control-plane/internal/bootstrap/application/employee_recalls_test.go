package application

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	memorytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/personalmemory"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	learning "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	personal "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type recallTestChat struct {
	repo   *chattest.MemoryRepository
	detail chat.ConversationDetail
	page   api.RecallTurnPage
	err    error
}

func (f *recallTestChat) ListRecallTurns(ctx context.Context, p iam.Principal, q api.RecallTurnQuery) (api.RecallTurnPage, error) {
	if f.err != nil {
		return f.page, f.err
	}
	if f.repo != nil {
		return f.repo.ListRecallTurns(ctx, p.SubjectID, q)
	}
	return f.page, nil
}
func (f *recallTestChat) RecallConversation(ctx context.Context, p iam.Principal, ws, id string) (chat.ConversationDetail, error) {
	if f.repo != nil {
		return f.repo.GetConversation(ctx, p.SubjectID, ws, id)
	}
	if f.err != nil {
		return f.detail, f.err
	}
	return f.detail, nil
}

type recallTestLearning struct {
	version         learning.StoredExperience
	found           bool
	evidence        []learning.Evidence
	reads, versions int
	err             error
}

func (f *recallTestLearning) RecallVersion(context.Context, iam.Principal, string, string, uint64) (learning.StoredExperience, bool, error) {
	f.versions++
	return f.version, f.found, f.err
}
func (f *recallTestLearning) RecallEvidence(context.Context, iam.Principal, string) ([]learning.Evidence, error) {
	f.reads++
	return f.evidence, f.err
}

type recallTestDirectory struct{}

func (recallTestDirectory) Get(_ context.Context, p iam.Principal, id string, _ employee.ExecutionScope) (employee.View, error) {
	if p.SubjectID != "owner" || id != "root" {
		return employee.View{}, employee.ErrForbidden
	}
	return employee.View{Instance: employee.Instance{OwnerUserID: "owner", EmployeeID: "root"}}, nil
}

type recallTestSources struct {
	calls       map[learning.Source]int
	proof       map[learning.Source]learning.ResolvedSource
	err         error
	audienceErr error
}

func (f *recallTestSources) Resolve(_ context.Context, _ iam.Principal, s learning.Source) (learning.ResolvedSource, error) {
	f.calls[s]++
	return f.proof[s], f.err
}

type recallTestGroups struct {
	value groupchat.Group
	err   error
}

func (f recallTestGroups) GetTopic(context.Context, iam.Principal, string, string) (groupchat.Group, error) {
	return f.value, f.err
}

type recallFixture struct {
	reader   employeeRecalls
	chat     *recallTestChat
	learning *recallTestLearning
	sources  *recallTestSources
	personal *memorytest.Repository
	p        iam.Principal
}

func newRecallFixture(t *testing.T) *recallFixture {
	t.Helper()
	f := &recallFixture{p: iam.Principal{SubjectID: "owner", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}}, personal: memorytest.New()}
	instructions := []api.InstructionSource{{Kind: "employee_identity", ID: "root", Enabled: true}, {Kind: "employee_experience", ID: "exp", Version: "2", Name: "历史结论", Content: "历史正文", Enabled: true}}
	turn := api.RecallTurn{WorkspaceID: "ws", ConversationID: "conv", TurnID: "turn", Query: "原始问题", PersonalMemorySnapshotID: "snap", PersonalMemorySnapshotSHA256: strings.Repeat("a", 64), Sources: instructions, CreatedAt: time.Now().UTC()}
	f.chat = &recallTestChat{page: api.RecallTurnPage{Items: []api.RecallTurn{turn}}, detail: chat.ConversationDetail{Conversation: chat.Conversation{ID: "conv", WorkspaceID: "ws", UserID: "owner"}, Turns: []chat.Turn{{ID: "turn", Instructions: &chat.InstructionSnapshot{Sources: instructions}}}}}
	s1 := learning.Source{WorkspaceID: "ws", ConversationID: "source", TurnID: "original"}
	s2 := s1
	s2.TurnID = "validation"
	f.learning = &recallTestLearning{found: true, version: learning.StoredExperience{Experience: employee.Experience{ID: "exp", EmployeeID: "root", Revision: 2, Title: "历史结论", Content: "历史正文", Kind: "accumulated", State: "active", EvidenceIDs: []string{"e1", "e2"}}, Sources: []learning.Source{s1, s2}, ValidationWorks: []string{"work2"}}, evidence: []learning.Evidence{{ID: "e1", EmployeeID: "root", Source: s1, WorkID: "work1", Outcome: "success", TestsExecuted: true}, {ID: "e2", EmployeeID: "root", Source: s2, WorkID: "work2", Outcome: "success", TestsExecuted: true}}}
	f.sources = &recallTestSources{calls: map[learning.Source]int{}, proof: map[learning.Source]learning.ResolvedSource{s1: {WorkID: "work1", Outcome: "success", TestsExecuted: true, Text: "private raw text"}, s2: {WorkID: "work2", Outcome: "success", TestsExecuted: true}}}
	if err := f.personal.CreateSnapshot(t.Context(), personal.Snapshot{ID: "snap", UserID: "owner", SHA256: strings.Repeat("a", 64), RecallEventID: "recall"}); err != nil {
		t.Fatal(err)
	}
	if err := f.personal.SaveRecallEvent(t.Context(), personal.RecallEvent{ID: "recall", UserID: "owner", Selected: []personal.RecallItem{{ID: "memory", Revision: 1, Title: "记忆旧标题", Content: "记忆旧正文"}}}); err != nil {
		t.Fatal(err)
	}
	memory, err := personal.New(f.personal)
	if err != nil {
		t.Fatal(err)
	}
	f.reader = employeeRecalls{chat: f.chat, personal: memory, learning: f.learning, sources: f.sources, employees: recallTestDirectory{}}
	return f
}
func (f *recallFixture) query(t *testing.T) learning.RecallPage {
	t.Helper()
	out, err := f.reader.Recalls(t.Context(), f.p, learning.RecallQuery{WorkspaceID: "ws", EmployeeID: "root"})
	if err != nil {
		t.Fatal(err)
	}
	return out
}
func TestEmployeeRecallAcceptedTurnJoinsOnlyExactSnapshots(t *testing.T) {
	t.Parallel()
	f := newRecallFixture(t)
	repo := chattest.NewMemoryRepository()
	service, _ := chat.New(repo)
	accepted, err := service.StartTurn(t.Context(), chat.StartTurnRequest{UserID: "owner", WorkspaceID: "ws", Text: "原始问题", IdempotencyKey: "real", PersonalMemorySnapshotID: "snap", PersonalMemorySnapshotSHA256: strings.Repeat("a", 64), Instructions: &chat.InstructionSnapshot{Sources: f.chat.page.Items[0].Sources}})
	if err != nil {
		t.Fatal(err)
	}
	f.chat.repo = repo

	page := f.query(t)
	if len(page.Items) != 1 || page.Items[0].ID != "accepted:"+accepted.Turn.ID || len(page.Items[0].Selected) != 2 {
		t.Fatalf("wrong joint event %+v", page)
	}
	event := page.Items[0]
	if event.MemoryStatus != "recorded" || event.Selected[0].Content != "记忆旧正文" || event.Selected[1].Verification.State != "validated" {
		t.Fatalf("lost history %+v", event)
	}
	if event.Selected[1].Sources[1].Role != "validation" {
		t.Fatal("missing explicit validation source")
	}
}

type recallPersonalOverride struct {
	base    recallPersonal
	hash    string
	err     error
	paused  bool
	missing bool
}

func (f recallPersonalOverride) GetSnapshot(ctx context.Context, p iam.Principal, id string) (personal.Snapshot, error) {
	if f.err != nil {
		return personal.Snapshot{}, f.err
	}
	if f.missing {
		return personal.Snapshot{}, personal.ErrNotFound
	}
	v, e := f.base.GetSnapshot(ctx, p, id)
	if f.hash != "" {
		v.SHA256 = f.hash
	}
	v.Paused = f.paused
	return v, e
}
func (f recallPersonalOverride) GetRecallEvent(ctx context.Context, p iam.Principal, id string) (personal.RecallEvent, error) {
	return f.base.GetRecallEvent(ctx, p, id)
}
func TestEmployeeRecallRestrictedAndMissingVersionsNeverUseFrozenContent(t *testing.T) {
	t.Parallel()
	for _, missing := range []bool{false, true} {
		t.Run(map[bool]string{true: "missing", false: "revoked"}[missing], func(t *testing.T) {
			f := newRecallFixture(t)
			if missing {
				f.learning.found = false
			} else {
				f.sources.err = employee.ErrForbidden
			}
			event := f.query(t).Items[0]
			selection := event.Selected[1]
			if selection.Title != "" || selection.Content != "" || len(selection.Sources) != 0 {
				t.Fatalf("private frozen content leaked %+v", selection)
			}
			if missing && selection.SourceState != "not_recorded" || !missing && selection.SourceState != "unavailable" {
				t.Fatal(selection.SourceState)
			}
		})
	}
}
func TestEmployeeRecallExplicitValidationAndPerPageCaches(t *testing.T) {
	t.Parallel()
	f := newRecallFixture(t)
	second := f.chat.page.Items[0]
	second.TurnID = "second"
	f.chat.page.Items = append(f.chat.page.Items, second)
	f.chat.detail.Turns = append(f.chat.detail.Turns, chat.Turn{ID: "second"})
	f.query(t)
	if f.learning.reads != 1 || f.learning.versions != 1 {
		t.Fatalf("repeated version/evidence reads %d/%d", f.learning.versions, f.learning.reads)
	}
	for _, count := range f.sources.calls {
		if count != 1 {
			t.Fatalf("source repeated %v", f.sources.calls)
		}
	}
	for _, kind := range []string{"instruction", "accumulated"} {
		f = newRecallFixture(t)
		f.learning.version.ValidationWorks = nil
		f.learning.version.Experience.Kind = kind
		selection := f.query(t).Items[0].Selected[1]
		want := "pending"
		if kind == "instruction" {
			want = "instruction"
		}
		if selection.Verification.State != want {
			t.Fatalf("success/active inferred validation %+v", selection)
		}
	}
}
func TestEmployeeRecallFailuresAndStatusesRemainDistinct(t *testing.T) {
	t.Parallel()
	f := newRecallFixture(t)
	f.reader.personal = recallPersonalOverride{base: f.reader.personal, paused: true}
	if got := f.query(t).Items[0]; got.MemoryStatus != "paused" || len(got.Selected) != 1 {
		t.Fatal(got)
	}
	f = newRecallFixture(t)
	f.reader.personal = recallPersonalOverride{base: f.reader.personal, missing: true}
	if got := f.query(t).Items[0]; got.MemoryStatus != "not_recorded" {
		t.Fatal(got)
	}
	f = newRecallFixture(t)
	f.sources.err = errors.New("backend failed")
	if _, err := f.reader.Recalls(t.Context(), f.p, learning.RecallQuery{WorkspaceID: "ws", EmployeeID: "root"}); !errors.Is(err, employee.ErrUnavailable) {
		t.Fatalf("source failure became empty %v", err)
	}
	f = newRecallFixture(t)
	f.chat.page = api.RecallTurnPage{Items: []api.RecallTurn{}, NextCursor: "scan-progress", HasMore: true}
	page := f.query(t)
	if !page.HasMore || page.NextCursor != "scan-progress" || len(page.Items) != 0 {
		t.Fatal(page)
	}
}
func TestEmployeeRecallGroupCurrentMembershipAndHistoryBoundary(t *testing.T) {
	t.Parallel()
	f := newRecallFixture(t)
	snapshot := f.chat.detail.Turns[0].Instructions
	snapshot.Sources = append(snapshot.Sources, api.InstructionSource{Kind: "group_context_binding", ID: "group", Version: "topic", Enabled: true}, api.InstructionSource{Kind: "group_context", Enabled: true, Content: `{"messages":[{"seq":2}]}`})
	f.chat.page.HasMore = true
	f.chat.page.NextCursor = "scanned-boundary"
	group := groupchat.Group{ID: "group", TopicID: "topic", Membership: groupchat.Member{UserID: "owner", Read: true, HistoryFrom: 1}}
	f.reader.groups = recallTestGroups{value: group}
	if len(f.query(t).Items) != 1 {
		t.Fatal("authorized group omitted")
	}
	group.Membership.HistoryFrom = 3
	f.reader.groups = recallTestGroups{value: group}
	page := f.query(t)
	if len(page.Items) != 0 || !page.HasMore || page.NextCursor != "scanned-boundary" {
		t.Fatalf("revoked group history leaked %+v", page)
	}
	group.Membership.Read = false
	f.reader.groups = recallTestGroups{value: group}
	if len(f.query(t).Items) != 0 {
		t.Fatal("removed member leaked")
	}
	f.reader.groups = recallTestGroups{err: errors.New("group service unavailable")}
	if _, err := f.reader.Recalls(t.Context(), f.p, learning.RecallQuery{WorkspaceID: "ws", EmployeeID: "root"}); !errors.Is(err, employee.ErrUnavailable) {
		t.Fatalf("dependency failure hidden %v", err)
	}
}
func TestEmployeeRecallOwnerWorkspaceAndArgumentFailures(t *testing.T) {
	t.Parallel()
	f := newRecallFixture(t)
	for _, q := range []learning.RecallQuery{{WorkspaceID: "other", EmployeeID: "root"}, {WorkspaceID: "ws", EmployeeID: "other"}, {WorkspaceID: "ws", EmployeeID: "root", Size: 21}, {WorkspaceID: "ws", EmployeeID: "root", Size: -1}, {WorkspaceID: "ws", EmployeeID: "root", Cursor: "bad"}} {
		if _, err := f.reader.Recalls(t.Context(), f.p, q); err == nil {
			t.Fatalf("invalid access/query accepted %+v", q)
		}
	}
	other := f.p
	other.SubjectID = "other"
	if _, err := f.reader.Recalls(t.Context(), other, learning.RecallQuery{WorkspaceID: "ws", EmployeeID: "root"}); !errors.Is(err, employee.ErrForbidden) {
		t.Fatal(err)
	}
	f.chat.detail.Conversation.UserID = "other"
	if len(f.query(t).Items) != 0 {
		t.Fatal("foreign conversation leaked")
	}
}

func TestEmployeeRecallHistoricalValidationIgnoresCurrentDelivery(t *testing.T) {
	t.Parallel()
	f := newRecallFixture(t)
	for source, proof := range f.sources.proof {
		proof.Outcome, proof.TestsExecuted = "failure", false
		f.sources.proof[source] = proof
	}
	got := f.query(t).Items[0].Selected[1]
	if got.Verification.State != "validated" || !got.Sources[1].TestsExecuted {
		t.Fatalf("current delivery overwrote historical validation %+v", got)
	}
	f.learning.version.Experience.EvidenceIDs = []string{"e1"}
	got = f.query(t).Items[0].Selected[1]
	if got.Verification.State != "not_recorded" || len(got.Sources) != 1 {
		t.Fatalf("validation without referenced evidence was invented %+v", got)
	}
}
func TestEmployeeRecallRecordedZeroAndSharedPause(t *testing.T) {
	t.Parallel()
	f := newRecallFixture(t)
	f.chat.page.Items[0].Sources = f.chat.page.Items[0].Sources[:1]
	f.chat.page.Items[0].PersonalMemorySnapshotID = chat.SharedContextSnapshotID
	// Shared context is an explicit privacy boundary, not a missing personal snapshot.
	f.reader.personal = recallPersonalOverride{err: errors.New("must not read shared snapshot")}
	got := f.query(t).Items[0]
	if got.MemoryStatus != "paused" || got.ExperienceStatus != "recorded" || len(got.Selected) != 0 {
		t.Fatalf("recorded zero or privacy boundary lost %+v", got)
	}
}
func TestEmployeeRecallAcceptedProjectMainAndThread(t *testing.T) {
	t.Parallel()
	for _, thread := range []string{"", "thread"} {
		t.Run("native-"+thread, func(t *testing.T) {
			f := newRecallFixture(t)
			repo := chattest.NewMemoryRepository()
			service, _ := chat.New(repo)
			conversation := chat.Conversation{ID: "native", UserID: "owner", WorkspaceID: "ws", ProjectID: "project", ThreadID: thread, Type: chat.ConversationTypeAgentSession, RuntimeID: "pi", ActionMode: chat.ActionModeAutomatic, ActionModeRevision: 1, AgentBotID: "root", AgentBotRevision: 1, EnvironmentGeneration: 1}
			if _, err := service.PrepareConversation(t.Context(), conversation); err != nil {
				t.Fatal(err)
			}
			accepted, err := service.StartTurn(t.Context(), chat.StartTurnRequest{ConversationID: "native", ProjectID: "project", UserID: "owner", WorkspaceID: "ws", Text: "项目轮次", IdempotencyKey: "native", RuntimeID: "pi", AgentBotID: "root", AgentBotRevision: 1, EnvironmentGeneration: 1, PersonalMemorySnapshotID: "snap", PersonalMemorySnapshotSHA256: strings.Repeat("a", 64), Instructions: &chat.InstructionSnapshot{Sources: f.chat.page.Items[0].Sources}})
			if err != nil {
				t.Fatal(err)
			}
			f.chat.repo = repo
			got := f.query(t).Items[0]
			if got.ID != "accepted:"+accepted.Turn.ID || got.ProjectID != "project" || got.ThreadID != thread || len(got.Selected) != 2 {
				t.Fatalf("native project/thread lost %+v", got)
			}
		})
	}
}

func (f *recallTestSources) AuthorizeAudience(context.Context, iam.Principal, string, string) error {
	return f.audienceErr
}
func TestEmployeeRecallGroupExperienceRechecksAudienceEvenWithoutSources(t *testing.T) {
	t.Parallel()
	for _, restricted := range []error{employee.ErrForbidden, errors.New("membership service failed")} {
		f := newRecallFixture(t)
		f.learning.version.Experience.AudienceKind = "group"
		f.learning.version.Experience.AudienceID = "group"
		f.learning.version.Sources = nil
		f.learning.version.Experience.EvidenceIDs = nil
		f.sources.audienceErr = restricted
		page, err := f.reader.Recalls(t.Context(), f.p, learning.RecallQuery{WorkspaceID: "ws", EmployeeID: "root"})
		if !errors.Is(restricted, employee.ErrForbidden) {
			if err == nil {
				t.Fatal("membership service failure became a success")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		selected := page.Items[0].Selected[1]
		if selected.SourceState != "unavailable" || selected.Content != "" || selected.Title != "" {
			t.Fatalf("group audience bypass %+v", selected)
		}
	}
}
func TestEmployeeRecallSnapshotDigestRejectsDifferentRecord(t *testing.T) {
	t.Parallel()
	f := newRecallFixture(t)
	f.reader.personal = recallPersonalOverride{base: f.reader.personal, hash: strings.Repeat("b", 64)}
	if _, err := f.reader.Recalls(t.Context(), f.p, learning.RecallQuery{WorkspaceID: "ws", EmployeeID: "root"}); !errors.Is(err, employee.ErrUnavailable) {
		t.Fatalf("snapshot digest mismatch ignored %v", err)
	}
}

func TestEmployeeRecallStripsPageContextSnapshotFromQuery(t *testing.T) {
	t.Parallel()
	f := newRecallFixture(t)
	rawQuery := "整理召回列表\n\n<fusion-assistant-page-context version=\"1\">\n{\"title\":\"创建员工\",\"page\":{\"pageId\":\"employees.create\",\"resources\":[]}}\n</fusion-assistant-page-context>"
	f.chat.page.Items[0].Query = rawQuery
	got := f.query(t).Items[0]
	if got.Query != "整理召回列表" {
		t.Fatalf("expected stripped query, got %q", got.Query)
	}
}

func TestEmployeeRecallPreservesAgentServerUnavailable(t *testing.T) {
	t.Parallel()
	f := newRecallFixture(t)
	f.chat.err = chat.ErrAgentServerUnavailable
	_, err := f.reader.Recalls(t.Context(), f.p, learning.RecallQuery{WorkspaceID: "ws", EmployeeID: "root"})
	if !errors.Is(err, employee.ErrSourceRuntimeUnavailable) {
		t.Fatalf("expected ErrSourceRuntimeUnavailable, got %v", err)
	}
}
