package application

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	workspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	grouphttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/groupchat"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/jackc/pgx/v5/pgxpool"
)

// 真实 PG/对象正文和准入事务与可控执行端口组合，故障必须在 SubmitTurn 之前结束。
type executionGroupProbe struct {
	*groups.Service
	steps *[]string
}

func (p executionGroupProbe) Ack(ctx context.Context, principal iam.Principal, ack gc.Ack) error {
	*p.steps = append(*p.steps, "ack")
	return p.Service.Ack(ctx, principal, ack)
}
func (p executionGroupProbe) Admit(ctx context.Context, principal iam.Principal, id string, ack gc.Ack) (gc.Snapshot, error) {
	*p.steps = append(*p.steps, "admit")
	return p.Service.Admit(ctx, principal, id, ack)
}

type executionTargetFixture struct{ target collaboration.ExecutionTarget }

func (f *executionTargetFixture) ResolveExecutionTarget(context.Context, iam.Principal, string, string) (collaboration.ExecutionTarget, error) {
	return f.target, nil
}

type executionEmployeeFixture struct {
	scopes  []employee.ExecutionScope
	callers []string
	onGet   func(int) (employee.View, error)
}

func (f *executionEmployeeFixture) Get(ctx context.Context, _ iam.Principal, _ string, scope employee.ExecutionScope) (employee.View, error) {
	f.scopes = append(f.scopes, scope)
	caller, _ := iam.PrincipalFromContext(ctx)
	f.callers = append(f.callers, caller.SubjectID)
	if f.onGet != nil {
		return f.onGet(len(f.scopes))
	}
	return employee.View{Instance: employee.Instance{Lifecycle: employee.Active}, Readiness: employee.Readiness{State: employee.Ready}}, nil
}

type executionRunnerFixture struct {
	steps   *[]string
	onApply func(context.Context, gc.Binding, gc.Snapshot) (gc.Ack, error)
}

func (f *executionEmployeeFixture) PrepareExecution(ctx context.Context, p iam.Principal, id string, scope employee.ExecutionScope) (employee.View, error) {
	return f.Get(ctx, p, id, scope)
}

func (f executionRunnerFixture) ApplyGroupContext(ctx context.Context, _, _, _ string, b gc.Binding, s gc.Snapshot) (gc.Ack, error) {
	*f.steps = append(*f.steps, "apply")
	if f.onApply != nil {
		return f.onApply(ctx, b, s)
	}
	return gc.Acknowledge(s, b), nil
}
func (f executionRunnerFixture) FindAcceptance(context.Context, string, string, string, chat.ConversationType) (chat.Acceptance, error) {
	return chat.Acceptance{}, chat.ErrNotFound
}

type executionChatFixture struct {
	steps        *[]string
	submitted    []chat.SubmitTurnRequest
	submitErr    error
	prepared     []chat.PrepareConversationRequest
	detail       chat.ConversationDetail
	files        map[string]workspace.FileChunk
	repositories []workspace.Repository
	mode         chat.VersionedActionMode
	modeUpdates  []chat.UpdateActionModeRequest
	callers      []string
}

func (f *executionChatFixture) PrepareConversation(_ context.Context, _ iam.Principal, q chat.PrepareConversationRequest) (chat.ConversationDetail, error) {
	f.prepared = append(f.prepared, q)
	return f.detail, nil
}
func (f *executionChatFixture) GetConversation(context.Context, iam.Principal, string, string) (chat.ConversationDetail, error) {
	return f.detail, nil
}
func (f *executionChatFixture) SubmitTurn(ctx context.Context, _ iam.Principal, r chat.SubmitTurnRequest) (chat.Acceptance, error) {
	*f.steps = append(*f.steps, "submit")
	caller, _ := iam.PrincipalFromContext(ctx)
	f.callers = append(f.callers, caller.SubjectID)
	f.submitted = append(f.submitted, r)
	if f.submitErr != nil {
		return chat.Acceptance{}, f.submitErr
	}
	return chat.Acceptance{Conversation: chat.Conversation{ID: r.ConversationID}, Turn: chat.Turn{ID: "actual-turn"}}, nil
}

type groupExecutionFixture struct {
	x         groupChatExecution
	service   *groups.Service
	p         iam.Principal
	g         groups.Group
	q         grouphttp.ExecuteRequest
	steps     []string
	chats     *executionChatFixture
	employees *executionEmployeeFixture
	target    *executionTargetFixture
}

func newGroupExecutionFixture(t *testing.T) *groupExecutionFixture {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	s, err := groups.New(t.Context(), pool, groupIMDiskBodies(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), groupExecutionSchema); err != nil {
		t.Fatal(err)
	}
	f := &groupExecutionFixture{service: s, p: iam.Principal{SubjectID: "owner", Status: iam.UserActive, WorkspaceIDs: []string{"workspace"}}}
	f.g, err = s.Create(t.Context(), f.p, groups.CreateRequest{Name: "执行屏障", WorkspaceID: "workspace", IdempotencyKey: "group"})
	if err != nil {
		t.Fatal(err)
	}
	sent, err := s.Send(t.Context(), f.p, groups.SendRequest{GroupChatID: f.g.ID, TopicID: f.g.TopicID, Text: "只执行这条任务", ActorID: "employee", IdempotencyKey: "message"})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := s.Context(t.Context(), f.p, groups.ReadRequest{GroupChatID: f.g.ID, TopicID: f.g.TopicID})
	if err != nil {
		t.Fatal(err)
	}
	f.q = grouphttp.ExecuteRequest{WorkspaceID: "workspace", GroupChatID: f.g.ID, TopicID: f.g.TopicID, MessageID: sent.Event.MessageID, EmployeeID: "employee", ConversationID: "conversation", SnapshotID: snapshot.SnapshotID, CutoffSeq: snapshot.CutoffSeq}
	f.chats = &executionChatFixture{steps: &f.steps, detail: chat.ConversationDetail{Conversation: chat.Conversation{ID: "conversation", Type: chat.ConversationTypeAgentSession}, Turns: []chat.Turn{{ID: "prior-group-turn", Instructions: &chat.InstructionSnapshot{Sources: []chat.InstructionSource{{Kind: "group_context_binding", ID: f.g.ID, Version: f.g.TopicID, Enabled: true}, {Kind: "employee_assignment", ID: "employee", Enabled: true}, {Kind: "employee_identity", ID: "root-author", Enabled: true}}}}}}}
	f.employees = &executionEmployeeFixture{}
	f.target = &executionTargetFixture{collaboration.ExecutionTarget{OwnerID: "owner", EnvironmentID: "sandbox", Generation: 3}}
	f.x = groupChatExecution{groups: executionGroupProbe{s, &f.steps}, employees: f.employees, chat: f.chats, runner: executionRunnerFixture{steps: &f.steps}, targets: f.target, receipts: postgresGroupExecutions{pool: pool, bodies: groupIMDiskBodies(t.TempDir())}}
	return f
}

func TestGroupExecutionOrdersDurableBarrierBeforeSubmit(t *testing.T) {
	t.Parallel()
	f := newGroupExecutionFixture(t)
	v, err := f.x.Execute(t.Context(), f.p, "execute", f.q)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.steps, []string{"apply", "ack", "admit", "submit"}) {
		t.Fatalf("wrong barrier order: %v", f.steps)
	}
	result := v.(groupExecutionResult)
	if result.TurnID != "actual-turn" || result.SnapshotID != f.q.SnapshotID || result.CutoffSeq != f.q.CutoffSeq {
		t.Fatalf("wrong accepted result: %+v", result)
	}
	if len(f.chats.submitted) != 1 || f.chats.submitted[0].Text != "只执行这条任务" {
		t.Fatalf("wrong task: %+v", f.chats.submitted)
	}
	if len(f.employees.scopes) != 2 || f.employees.scopes[0] != f.employees.scopes[1] {
		t.Fatalf("RoleUse scope changed during barrier: %+v", f.employees.scopes)
	}
}

func TestGroupExecutionCarriesRecoveredOwnerToReadinessAndTurn(t *testing.T) {
	t.Parallel()
	for _, staleContext := range []bool{false, true} {
		t.Run(fmt.Sprint(staleContext), func(t *testing.T) {
			f := newGroupExecutionFixture(t)
			ctx := t.Context()
			if staleContext {
				ctx = iam.WithPrincipal(ctx, iam.Principal{SubjectID: "another-owner"})
			}
			if _, err := f.x.Execute(ctx, f.p, "execute", f.q); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(f.employees.callers, []string{f.p.SubjectID, f.p.SubjectID}) || !reflect.DeepEqual(f.chats.callers, []string{f.p.SubjectID}) {
				t.Fatalf("recovered caller lost: readiness=%v turn=%v", f.employees.callers, f.chats.callers)
			}
		})
	}
}

func TestGroupExecutionFailureNeverSubmitsTurn(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"read-only-member", "apply-error", "wrong-ack-owner", "wrong-ack-generation", "revoked-group", "edited-message", "revoked-role", "retired-employee", "not-ready", "changed-employee", "wrong-target-owner", "missing-target-generation", "stale-snapshot"} {
		t.Run(mode, func(t *testing.T) {
			f := newGroupExecutionFixture(t)
			if mode == "read-only-member" {
				_, err := f.service.SetMember(t.Context(), f.p, groups.MemberRequest{GroupChatID: f.g.ID, ExpectedRevision: f.g.AudienceRevision, Member: groups.Member{UserID: f.p.SubjectID, WorkspaceID: "workspace", Read: true, HistoryFrom: 1}})
				if err != nil {
					t.Fatal(err)
				}
			}
			r := executionRunnerFixture{steps: &f.steps}
			r.onApply = func(ctx context.Context, b gc.Binding, s gc.Snapshot) (gc.Ack, error) {
				switch mode {
				case "apply-error":
					return gc.Ack{}, errors.New("runner offline")
				case "wrong-ack-owner":
					b.OwnerID = "other"
				case "wrong-ack-generation":
					b.RuntimeGeneration = "2"
				case "edited-message":
					_, err := f.service.Revise(ctx, f.p, groups.RevisionRequest{SendRequest: groups.SendRequest{GroupChatID: f.g.ID, TopicID: f.g.TopicID, Text: "修改了原任务", ActorID: f.q.EmployeeID, IdempotencyKey: "edit"}, MessageID: f.q.MessageID, ExpectedRevision: 1})
					if err != nil {
						t.Fatal(err)
					}
				case "revoked-group":
					_, err := f.service.SetMember(ctx, f.p, groups.MemberRequest{GroupChatID: f.g.ID, ExpectedRevision: f.g.AudienceRevision, Member: groups.Member{UserID: f.p.SubjectID, WorkspaceID: "workspace", HistoryFrom: 1}})
					if err != nil {
						t.Fatal(err)
					}
				}
				return gc.Acknowledge(s, b), nil
			}
			f.x.runner = r
			f.employees.onGet = func(call int) (employee.View, error) {
				v := employee.View{Instance: employee.Instance{Lifecycle: employee.Active}, Readiness: employee.Readiness{State: employee.Ready}}
				if call == 2 {
					switch mode {
					case "revoked-role":
						return employee.View{}, employee.ErrForbidden
					case "retired-employee":
						v.Lifecycle = employee.Retired
					case "not-ready":
						v.Readiness.State = employee.Blocked
					case "changed-employee":
						v.Revision = 2
					}
				}
				return v, nil
			}
			if mode == "wrong-target-owner" {
				f.target.target.OwnerID = "other"
			}
			if mode == "missing-target-generation" {
				f.target.target.Generation = 0
			}
			if mode == "stale-snapshot" {
				f.q.SnapshotID = "stale"
			}
			if _, err := f.x.Execute(t.Context(), f.p, "execute", f.q); err == nil {
				t.Fatal("failure accepted")
			}
			if len(f.chats.submitted) != 0 {
				t.Fatalf("failure created Turn: %+v", f.chats.submitted)
			}
		})
	}
}

func TestGroupExecutionChangedKeyPayloadCannotSubmitAgain(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"message-and-snapshot", "request-mode"} {
		t.Run(mode, func(t *testing.T) {
			f := newGroupExecutionFixture(t)
			if _, err := f.x.Execute(t.Context(), f.p, "execute", f.q); err != nil {
				t.Fatal(err)
			}
			if mode == "message-and-snapshot" {
				sent, err := f.service.Send(t.Context(), f.p, groups.SendRequest{GroupChatID: f.g.ID, TopicID: f.g.TopicID, Text: "不同任务", ActorID: "employee", IdempotencyKey: "message-2"})
				if err != nil {
					t.Fatal(err)
				}
				s, err := f.service.Context(t.Context(), f.p, groups.ReadRequest{GroupChatID: f.g.ID, TopicID: f.g.TopicID})
				if err != nil {
					t.Fatal(err)
				}
				f.q.MessageID, f.q.SnapshotID, f.q.CutoffSeq = sent.Event.MessageID, s.SnapshotID, s.CutoffSeq
			} else {
				f.q.ProjectID = "another-project"
			}
			if _, err := f.x.Execute(t.Context(), f.p, "execute", f.q); !errors.Is(err, groups.ErrConflict) && !errors.Is(err, groups.ErrWaitingContext) {
				t.Fatalf("changed payload: %v", err)
			}
			if len(f.chats.submitted) != 1 {
				t.Fatal("same key changed payload submitted another Turn")
			}
		})
	}
}

func TestGroupExecutionRejectsPrivateOrOtherGroupConversation(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"private-history", "prepared-private-history", "prepared-private-messages", "orphan-message", "share-snapshot", "mixed-history", "other-group", "other-topic", "disabled-binding"} {
		t.Run(mode, func(t *testing.T) {
			f := newGroupExecutionFixture(t)
			switch mode {
			case "private-history":
				f.chats.detail.Turns[0].Instructions = nil
			case "prepared-private-history":
				f.q.ConversationID = ""
				f.chats.detail.Turns[0].Instructions = nil
			case "prepared-private-messages":
				f.q.ConversationID = ""
				f.chats.detail.Turns = nil
				f.chats.detail.Messages = []chat.Message{{Role: "user", Text: "private"}}
			case "orphan-message":
				f.chats.detail.Messages = []chat.Message{{Role: "assistant", Text: "private"}}
			case "share-snapshot":
				f.chats.detail.Messages = []chat.Message{{TurnID: "prior-group-turn", Role: "assistant", Action: "share_snapshot", Text: "private"}}
			case "mixed-history":
				f.chats.detail.Turns = append(f.chats.detail.Turns, chat.Turn{ID: "private-turn"})
			case "other-group":
				f.chats.detail.Turns[0].Instructions.Sources[0].ID = "another-group"
			case "other-topic":
				f.chats.detail.Turns[0].Instructions.Sources[0].Version = "another-topic"
			case "disabled-binding":
				f.chats.detail.Turns[0].Instructions.Sources[0].Enabled = false
			}
			if _, err := f.x.Execute(t.Context(), f.p, "execute", f.q); !errors.Is(err, groups.ErrForbidden) {
				t.Fatalf("private context accepted: %v", err)
			}
			if len(f.steps) != 0 || len(f.chats.submitted) != 0 {
				t.Fatalf("private context reached Runner: %v", f.steps)
			}
		})
	}
}

func (f *executionChatFixture) ReadConversationFile(_ context.Context, p iam.Principal, ws, id string, scope workspace.Scope, path string, _ int64, _ int) (workspace.FileChunk, error) {
	if p.SubjectID != "owner" || ws != "workspace" || id != "conversation" || scope != workspace.ScopeInputs {
		return workspace.FileChunk{}, groups.ErrForbidden
	}
	file, ok := f.files[path]
	if !ok {
		return workspace.FileChunk{}, groups.ErrForbidden
	}
	return file, nil
}
func (f *executionChatFixture) ListConversationRepositories(_ context.Context, p iam.Principal, ws, id string) (workspace.RepositoryList, error) {
	if p.SubjectID != "owner" || ws != "workspace" || id != "conversation" {
		return workspace.RepositoryList{}, groups.ErrForbidden
	}
	return workspace.RepositoryList{Repositories: f.repositories}, nil
}
func (f *executionChatFixture) GetActionModeSettings(context.Context, iam.Principal, string, string) (chat.ActionModeSettings, error) {
	return chat.ActionModeSettings{Conversation: &f.mode}, nil
}
func (f *executionChatFixture) UpdateActionMode(_ context.Context, _ iam.Principal, q chat.UpdateActionModeRequest) (chat.ActionModeSettings, error) {
	if q.ExpectedRevision != f.mode.Revision {
		return chat.ActionModeSettings{}, chat.ErrConflict
	}
	f.modeUpdates = append(f.modeUpdates, q)
	f.mode = chat.VersionedActionMode{Mode: q.Mode, Revision: q.ExpectedRevision + 1}
	return chat.ActionModeSettings{Conversation: &f.mode}, nil
}
func TestGroupExecutionFreshAttachmentsRemainPrivateAndModeUsesCAS(t *testing.T) {
	t.Parallel()
	f := newGroupExecutionFixture(t)
	f.chats.detail.Turns = nil
	f.chats.files = map[string]workspace.FileChunk{"brief.txt": {File: workspace.File{Path: "brief.txt", Kind: "file"}}}
	f.chats.repositories = []workspace.Repository{{Path: "project"}}
	f.chats.mode = chat.VersionedActionMode{Mode: chat.ActionModeSmartApproval, Revision: 3}
	f.q.Materials = []string{"inputs/brief.txt"}
	f.q.WorkingRepository = "repositories/project"
	f.q.ActionMode = chat.ActionModeAutomatic
	f.q.SkillReferences = []chat.SkillReference{{CapabilityID: "skill", ReleaseVersion: "1.0.0"}}
	if _, err := f.x.Execute(t.Context(), f.p, "execute", f.q); err != nil {
		t.Fatal(err)
	}
	if len(f.chats.modeUpdates) != 1 || f.chats.modeUpdates[0].ExpectedRevision != 3 || f.chats.modeUpdates[0].Scope != chat.ActionModeScopeConversation {
		t.Fatalf("mode did not use original CAS: %+v", f.chats.modeUpdates)
	}
	submitted := f.chats.submitted[0]
	if !strings.Contains(submitted.Text, `"materials":["inputs/brief.txt"]`) || !strings.Contains(submitted.Text, `"workingRepository":"repositories/project"`) || len(submitted.SkillReferences) != 1 || submitted.SkillReferences[0].CapabilityID != "skill" {
		t.Fatalf("execution options lost: %+v", submitted)
	}
	snap, err := f.service.Context(t.Context(), f.p, groups.ReadRequest{GroupChatID: f.g.ID, TopicID: f.g.TopicID})
	if err != nil || snap.Messages[0].Text != "只执行这条任务" {
		t.Fatalf("private material copied into shared message: %+v %v", snap, err)
	}
}
func TestGroupExecutionRejectsUnownedOrInvalidMaterials(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"missing-file", "traversal", "absolute", "other-conversation", "unknown-repository", "spoofed-skill", "no-prepared-conversation"} {
		t.Run(mode, func(t *testing.T) {
			f := newGroupExecutionFixture(t)
			f.q.Materials = []string{"inputs/missing.txt"}
			switch mode {
			case "traversal":
				f.q.Materials = []string{"inputs/../private.txt"}
			case "absolute":
				f.q.Materials = []string{"/tmp/private.txt"}
			case "other-conversation":
				f.q.Materials = []string{"inputs/conversations/other/private.txt"}
			case "unknown-repository":
				f.q.Materials = nil
				f.q.WorkingRepository = "repositories/not-cloned"
			case "spoofed-skill":
				f.q.Materials = nil
				f.q.SkillReferences = []chat.SkillReference{{CapabilityID: "skill", ReleaseVersion: "1", Content: "forged"}}
			case "no-prepared-conversation":
				f.q.ConversationID = ""
			}
			if _, err := f.x.Execute(t.Context(), f.p, "execute", f.q); err == nil {
				t.Fatal("invalid materials accepted")
			}
			if len(f.chats.submitted) != 0 {
				t.Fatal("invalid material submitted Turn")
			}
		})
	}
}

// 连续两条群消息必须准备同一个执行容器，而不是把消息幂等键当成会话身份。
func TestGroupExecutionReusesConversationAcrossMessages(t *testing.T) {
	t.Parallel()
	f := newGroupExecutionFixture(t)
	f.q.ConversationID = ""
	if _, err := f.x.Execute(t.Context(), f.p, "first-work", f.q); err != nil {
		t.Fatal(err)
	}
	sent, err := f.service.Send(t.Context(), f.p, groups.SendRequest{GroupChatID: f.g.ID, TopicID: f.g.TopicID, Text: "继续上一条讨论", ActorID: f.q.EmployeeID, IdempotencyKey: "second-message"})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := f.service.Context(t.Context(), f.p, groups.ReadRequest{GroupChatID: f.g.ID, TopicID: f.g.TopicID})
	if err != nil {
		t.Fatal(err)
	}
	f.q.MessageID, f.q.SnapshotID, f.q.CutoffSeq = sent.Event.MessageID, snapshot.SnapshotID, snapshot.CutoffSeq
	if _, err = f.x.Execute(t.Context(), f.p, "second-work", f.q); err != nil {
		t.Fatal(err)
	}
	if len(f.chats.prepared) != 2 || f.chats.prepared[0].IdempotencyKey != f.chats.prepared[1].IdempotencyKey {
		t.Fatalf("group messages prepared different conversations: %+v", f.chats.prepared)
	}
	if len(f.chats.submitted) != 2 || f.chats.submitted[0].IdempotencyKey == f.chats.submitted[1].IdempotencyKey {
		t.Fatalf("individual turns lost message identity: %+v", f.chats.submitted)
	}
}

func TestGroupExecutionConversationIdentityKeepsExecutionScopesSeparate(t *testing.T) {
	t.Parallel()
	base := grouphttp.ExecuteRequest{WorkspaceID: "workspace", GroupChatID: "group", TopicID: "topic", EmployeeID: "employee", ProjectID: "project"}
	original := groupExecutionConversationKey("owner", base)
	for _, dimension := range []string{"owner", "workspace", "group", "topic", "employee", "project", "runtime"} {
		t.Run(dimension, func(t *testing.T) {
			q, owner := base, "owner"
			switch dimension {
			case "owner":
				owner = "other"
			case "workspace":
				q.WorkspaceID = "other"
			case "group":
				q.GroupChatID = "other"
			case "topic":
				q.TopicID = "other"
			case "employee":
				q.EmployeeID = "other"
			case "project":
				q.ProjectID = "other"
			case "runtime":
				q.RuntimeID = "claude"
			}
			if groupExecutionConversationKey(owner, q) == original {
				t.Fatal("different execution scope reused a container")
			}
		})
	}
	base.RuntimeID = "codex"
	if groupExecutionConversationKey("owner", base) != original {
		t.Fatal("default runtime split one conversation")
	}
}

func TestGroupExecutionRetryPreservesPersistedLegacyConversation(t *testing.T) {
	t.Parallel()
	f := newGroupExecutionFixture(t)
	f.chats.detail.Conversation.ID, f.q.ConversationID = "legacy-message-container", "legacy-message-container"
	f.chats.submitErr = errors.New("runner temporarily unavailable")
	if _, err := f.x.Execute(t.Context(), f.p, "old-work", f.q); err == nil {
		t.Fatal("runner failure was ignored")
	}
	f.q.ConversationID, f.chats.submitErr = "", nil
	if _, err := f.x.Execute(t.Context(), f.p, "old-work", f.q); err != nil {
		t.Fatal(err)
	}
	if len(f.chats.prepared) != 0 || len(f.chats.submitted) != 2 || f.chats.submitted[1].ConversationID != "legacy-message-container" || f.chats.submitted[0].IdempotencyKey != f.chats.submitted[1].IdempotencyKey {
		t.Fatalf("upgrade changed the original work identity: prepared=%v submitted=%v", f.chats.prepared, f.chats.submitted)
	}
}

func TestGroupExecutionConversationIndexIsScopedAndIncludesHistoricalContainers(t *testing.T) {
	t.Parallel()
	f := newGroupExecutionFixture(t)
	store := f.x.receipts.(postgresGroupExecutions)
	for i, row := range []groupExecutionIntent{
		{OwnerID: "owner", WorkspaceID: "workspace", ConversationID: "historical"},
		{OwnerID: "owner", WorkspaceID: "workspace", ConversationID: "current"},
		{OwnerID: "owner", WorkspaceID: "workspace", ConversationID: "current"},
		{OwnerID: "another-owner", WorkspaceID: "workspace", ConversationID: "other-owner"},
		{OwnerID: "owner", WorkspaceID: "another-workspace", ConversationID: "other-workspace"},
	} {
		row.ID, row.NativeKey, row.Fingerprint = fmt.Sprintf("intent-%d", i), fmt.Sprintf("key-%d", i), fmt.Sprintf("digest-%d", i)
		row.GroupID = f.g.ID
		if err := store.SaveIntent(t.Context(), row); err != nil {
			t.Fatal(err)
		}
	}
	ids, err := store.ConversationIDs(t.Context(), "owner", "workspace")
	if err != nil || !reflect.DeepEqual(ids, map[string]struct{}{"historical": {}, "current": {}}) {
		t.Fatalf("wrong owner/workspace index: %v %v", ids, err)
	}
}

func TestGroupExecutionRegistersPreparedContainerBeforeFailedContextApply(t *testing.T) {
	t.Parallel()
	f := newGroupExecutionFixture(t)
	f.q.ConversationID = ""
	f.x.runner = executionRunnerFixture{steps: &f.steps, onApply: func(context.Context, gc.Binding, gc.Snapshot) (gc.Ack, error) { return gc.Ack{}, errors.New("offline") }}
	if _, err := f.x.Execute(t.Context(), f.p, "offline-work", f.q); !errors.Is(err, groups.ErrWaitingContext) {
		t.Fatalf("wrong failure: %v", err)
	}
	store := f.x.receipts.(postgresGroupExecutions)
	ids, err := store.ConversationIDs(t.Context(), f.p.SubjectID, f.q.WorkspaceID)
	if err != nil || len(ids) != 1 {
		t.Fatalf("prepared group container leaked to personal navigation: %v %v", ids, err)
	}
	if _, ok := ids[f.chats.detail.Conversation.ID]; !ok {
		t.Fatal("prepared container not classified")
	}
	var intents int
	if err = store.pool.QueryRow(t.Context(), `SELECT count(*) FROM fusion_group_executions`).Scan(&intents); err != nil || intents != 0 {
		t.Fatalf("context failure accepted execution: %d %v", intents, err)
	}
}

func TestGroupExecutionRejectsExplicitConversationOfAnotherEmployee(t *testing.T) {
	t.Parallel()
	f := newGroupExecutionFixture(t)
	f.chats.detail.Turns[0].Instructions.Sources[1].ID = "another-employee"
	if _, err := f.x.Execute(t.Context(), f.p, "cross-employee", f.q); !errors.Is(err, groups.ErrForbidden) {
		t.Fatalf("another employee history was reused: %v", err)
	}
	if len(f.chats.submitted) != 0 {
		t.Fatal("cross-employee history executed")
	}
}

func TestGroupConversationRegistrationRejectsConcurrentDifferentEmployee(t *testing.T) {
	t.Parallel()
	f := newGroupExecutionFixture(t)
	store := f.x.receipts.(postgresGroupExecutions)
	v := groupExecutionIntent{OwnerID: f.p.SubjectID, WorkspaceID: f.q.WorkspaceID, GroupID: f.q.GroupChatID, TopicID: f.q.TopicID, EmployeeID: "employee", ConversationID: "empty-container"}
	results := make(chan error, 2)
	for _, emp := range []string{"employee", "other"} {
		go func(emp string) {
			row := v
			row.EmployeeID = emp
			results <- store.RegisterConversation(t.Context(), row)
		}(emp)
	}
	a, b := <-results, <-results
	if !(a == nil && errors.Is(b, groups.ErrConflict) || b == nil && errors.Is(a, groups.ErrConflict)) {
		t.Fatalf("concurrent employee binding accepted twice: %v %v", a, b)
	}
}
