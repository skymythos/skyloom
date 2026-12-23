package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
	"github.com/jackc/pgx/v5/pgxpool"
)

// directEnrollMembers 同时提供会话目录、成员执行和发布物读取；委派成功有真实回执。
type directEnrollMembers struct {
	lock     collaboration.AgentLock
	sessions []collaboration.Session
	starts   []collaboration.InvocationRequest
	lookups  []collaboration.InvocationRequest
}

func (m *directEnrollMembers) List(context.Context, identity.Principal, string, string) (collaboration.ConversationState, error) {
	return collaboration.ConversationState{Sessions: m.sessions}, nil
}

func (m *directEnrollMembers) Delegate(_ context.Context, _ identity.Principal, q collaboration.InvocationRequest) (collaboration.InvocationResult, error) {
	m.starts = append(m.starts, q)
	return collaboration.InvocationResult{InvocationID: q.InvocationID, SessionID: q.SessionID, ExecutionID: managedrole.ExecutionID(q.InvocationID), Status: collaboration.SessionWorking}, nil
}

func (m *directEnrollMembers) LookupInvocation(_ context.Context, _ identity.Principal, q collaboration.InvocationRequest) (collaboration.InvocationResult, error) {
	m.lookups = append(m.lookups, q)
	return collaboration.InvocationResult{InvocationID: q.InvocationID, SessionID: q.SessionID, ExecutionID: managedrole.ExecutionID(q.InvocationID), Status: collaboration.SessionReady, Text: "verified result " + q.InvocationID}, nil
}

func (m *directEnrollMembers) PublishedManagedRelease(context.Context, identity.Principal, string, string, string) (collaboration.AgentLock, error) {
	return m.lock, nil
}

type directEnrollFixture struct {
	auto      *roleAutoRuntime
	root      collaborationrun.Root
	principal identity.Principal
	lock      collaboration.AgentLock
	session   collaboration.Session
	members   *directEnrollMembers
}

func newDirectEnrollFixture(t *testing.T, withRoot bool) directEnrollFixture {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repo, err := collaborationrun.NewPostgresRepository(pool)
	if err != nil || repo.Migrate(t.Context()) != nil {
		t.Fatal(err)
	}
	auth, principals, _, chat, proof := autoAuthorityFixture()
	chat.detail.Conversation.AgentBotID = workspaceagent.FusionBotAgentID
	auth.now = repo.Now
	auth.scopes = autoScope{collaboration.ConversationScope{OwnerUserID: "owner", WorkspaceID: "ws", ConversationID: "conv", Audience: collaboration.ConversationAudienceOwnerPrivate}}
	lock := collaboration.AgentLock{
		AssetID: "role-weather", ReleaseID: "release-1", ReleaseVersion: "1.0.0", ReleaseDigest: "digest-1",
		ExecutionKind: assetlibrary.AgentExecutionManagedRole, ManagedRole: &assetlibrary.ManagedRoleSpec{},
	}
	session := collaboration.Session{ID: "direct-session", Status: collaboration.SessionReady, UserID: "owner", WorkspaceID: "ws", ConversationID: "conv", Agent: lock}
	auth.roles = &autoMemberAuthority{session: session, target: collaboration.ExecutionTarget{Kind: collaboration.ExecutionTargetMachine, MachineID: "machine", OwnerID: "owner", Generation: 2}}
	service, err := collaborationrun.New(collaborationrun.Config{
		BudgetMode: collaborationrun.BudgetNone, Repository: repo, Authority: auth, Targets: auth,
		Checker: auth, ManagedRoles: ensureManaged{}, ProofMaxAge: time.Minute, LeaseTTL: time.Minute, Owner: "direct-enroll-test",
	})
	if err != nil {
		t.Fatal(err)
	}
	var root collaborationrun.Root
	if withRoot {
		root, err = service.OpenRoot(t.Context(), principals.principal, collaborationrun.OpenRootRequest{
			Proof: proof, ContractVersion: collaborationrun.ContractFusionBot, CoordinatorSessionID: "conv",
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	members := &directEnrollMembers{lock: lock, sessions: []collaboration.Session{session}}
	auto := &roleAutoRuntime{
		repo: repo, service: service, authority: auth, roles: members,
		control: roleAutoExecution{repo: repo, principals: principals, roles: members, executions: &autoRuntimeExecutions{}},
	}
	return directEnrollFixture{auto: auto, root: root, principal: principals.principal, lock: lock, session: session, members: members}
}

func TestPrepareWorkDirectAutoEnrollsDirectSession(t *testing.T) {
	t.Parallel()
	fixture := newDirectEnrollFixture(t, true)
	request := collaboration.DirectDispatchRequest{WorkspaceID: "ws", ConversationID: "conv", WorkIntent: "assignment", Instruction: "查询杭州天气"}
	rootID, err := fixture.auto.PrepareWorkDirect(t.Context(), fixture.principal, request, fixture.session)
	if err != nil || rootID != fixture.root.ID {
		t.Fatalf("direct assignment root = %q, %v", rootID, err)
	}
	participants, err := fixture.auto.repo.ListParticipants(t.Context(), fixture.root.ID)
	if err != nil || len(participants) != 1 {
		t.Fatalf("participants = %+v, %v", participants, err)
	}
	member := participants[0]
	if member.SessionID != fixture.session.ID || member.AgentID != fixture.lock.AssetID || member.ReleaseID != fixture.lock.ReleaseID ||
		member.ProfileDigest != "release-default:"+fixture.lock.ReleaseDigest || member.EmployeeID != "" {
		t.Fatalf("auto-enrolled member = %+v", member)
	}
	// 重复直接 @ 不产生第二个绑定或新的会话。
	if rootID, err = fixture.auto.PrepareWorkDirect(t.Context(), fixture.principal, request, fixture.session); err != nil || rootID != fixture.root.ID {
		t.Fatalf("repeated assignment root = %q, %v", rootID, err)
	}
	if participants, err = fixture.auto.repo.ListParticipants(t.Context(), fixture.root.ID); err != nil || len(participants) != 1 {
		t.Fatalf("repeated participants = %+v, %v", participants, err)
	}
}

func TestPrepareWorkDirectKeepsDiscussionOutsideCollaboration(t *testing.T) {
	t.Parallel()
	fixture := newDirectEnrollFixture(t, true)
	rootID, err := fixture.auto.PrepareWorkDirect(t.Context(), fixture.principal, collaboration.DirectDispatchRequest{WorkspaceID: "ws", ConversationID: "conv", WorkIntent: "discussion", Instruction: "随便聊聊"}, fixture.session)
	if err != nil || rootID != "" {
		t.Fatalf("discussion root = %q, %v", rootID, err)
	}
	if participants, err := fixture.auto.repo.ListParticipants(t.Context(), fixture.root.ID); err != nil || len(participants) != 0 {
		t.Fatalf("discussion joined collaboration: %+v, %v", participants, err)
	}
}

func TestDelegateLedAutoEnrollsDirectSessionAndRetriesOnce(t *testing.T) {
	t.Parallel()
	fixture := newDirectEnrollFixture(t, true)
	bridge := webLedBridge{auto: fixture.auto}
	raw, err := bridge.DelegateLed(t.Context(), fixture.principal, "ws", "conv", "turn", json.RawMessage(`{"sessionId":"direct-session","instruction":"查询杭州天气"}`))
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]any
	if json.Unmarshal(raw, &result) != nil || result["sessionId"] != fixture.session.ID || result["status"] == "" {
		t.Fatalf("delegate result = %s", raw)
	}
	if len(fixture.members.starts) != 1 || fixture.members.starts[0].SessionID != fixture.session.ID {
		t.Fatalf("starts = %+v", fixture.members.starts)
	}
	participants, err := fixture.auto.repo.ListParticipants(t.Context(), fixture.root.ID)
	if err != nil || len(participants) != 1 || participants[0].SessionID != fixture.session.ID {
		t.Fatalf("participants = %+v, %v", participants, err)
	}
}

func (m *directEnrollMembers) PublishedManagedRole(context.Context, identity.Principal, string, string, string) (collaboration.AgentLock, error) {
	return m.lock, nil
}

func (m *directEnrollMembers) PrepareDirectMember(context.Context, identity.Principal, collaboration.DirectDispatchRequest, *collaboration.ExecutionBinding) (collaboration.Session, error) {
	return collaboration.Session{}, errors.New("existing member should not be prepared again")
}

type directEnrollEmployee struct{ value employee.View }

func (e directEnrollEmployee) Get(context.Context, identity.Principal, string, employee.ExecutionScope) (employee.View, error) {
	return e.value, nil
}

func (e directEnrollEmployee) PrepareExecution(context.Context, identity.Principal, string, employee.ExecutionScope) (employee.View, error) {
	return e.value, nil
}

func TestDelegateLedStartsWorkForExistingEmployeeSession(t *testing.T) {
	f := newDirectEnrollFixture(t, false)
	ctx := t.Context()
	value := employee.View{Instance: employee.Instance{
		EmployeeID: "employee-stable-id", OwnerUserID: f.principal.SubjectID, Kind: employee.Professional, Lifecycle: employee.Active,
		Configuration: &employee.Configuration{Instructions: "Review test results"},
	}, Readiness: employee.Readiness{State: employee.Ready}}
	ref := value.ExecutionReference()
	f.members.lock.AssetID, f.members.lock.ReleaseID, f.members.lock.ReleaseVersion, f.members.lock.ReleaseDigest = ref.AssetID, ref.ReleaseID, ref.Version, ref.Digest
	f.members.lock.IdentitySource = "employee"
	f.members.sessions[0].Agent = f.members.lock
	f.auto.authority.roles.(*autoMemberAuthority).session = f.members.sessions[0]
	f.auto.employees = directEnrollEmployee{value: value}
	f.auto.mainTargets = threadMainTarget{owner: f.principal.SubjectID}
	profile, err := f.auto.service.SaveRoleProfile(ctx, f.principal, collaborationrun.RoleUseProfile{OwnerUserID: f.principal.SubjectID, OrganizationID: "org", WorkspaceID: "ws",
		AgentID: ref.AssetID, EmployeeID: value.EmployeeID, ReleaseID: ref.ReleaseID})
	if err != nil {
		t.Fatal(err)
	}

	bridge := webLedBridge{auto: f.auto}
	overlong := json.RawMessage(`{"sessionId":"direct-session","instruction":" ` + strings.Repeat("审", 5334) + ` "}`)
	if _, err := bridge.DelegateLed(ctx, f.principal, "ws", "conv", "turn", overlong); !errors.Is(err, collaborationrun.ErrInvalid) {
		t.Fatalf("delegate instruction exceeding 16000 UTF-8 bytes = %v", err)
	}
	workQuery := collaborationrun.WorkRouteQuery{OwnerUserID: f.principal.SubjectID, WorkspaceID: "ws", ConversationID: "conv"}
	if _, err := f.auto.service.ResolveOwnerWork(ctx, f.principal, workQuery); !errors.Is(err, collaborationrun.ErrNotFound) || len(f.members.starts) != 0 {
		t.Fatalf("overlong instruction opened Work or started execution: %v, %+v", err, f.members.starts)
	}

	args := json.RawMessage(`{"sessionId":"direct-session","instruction":" ` + strings.Repeat("审", 5333) + `A "}`)
	raw, err := bridge.DelegateLed(ctx, f.principal, "ws", "conv", "turn", args)
	var result map[string]string
	if err != nil || json.Unmarshal(raw, &result) != nil || result["sessionId"] != f.session.ID || result["status"] == "" {
		t.Fatalf("delegate result = %s, %v", raw, err)
	}
	replay, err := bridge.DelegateLed(ctx, f.principal, "ws", "conv", "turn", args)
	if err != nil || string(replay) != string(raw) || len(f.members.starts) != 1 || f.members.starts[0].SessionID != f.session.ID {
		t.Fatalf("replay = %s, %v; starts=%+v", replay, err, f.members.starts)
	}

	root, err := f.auto.service.ResolveOwnerWork(ctx, f.principal, workQuery)
	if err != nil || root.SourceTurnID != "turn" {
		t.Fatalf("Work = %+v, %v", root, err)
	}
	activation, err := f.auto.repo.Coordinator(ctx, root.ID)
	if err != nil || activation.NativeTurnID != root.SourceTurnID {
		t.Fatalf("coordinator activation = %+v, %v", activation, err)
	}
	participants, err := f.auto.repo.ListParticipants(ctx, root.ID)
	if err != nil || len(participants) != 1 || participants[0].SessionID != f.session.ID ||
		participants[0].ProfileDigest != collaborationrun.ProfileSnapshotDigest(profile) {
		t.Fatalf("participants = %+v, %v", participants, err)
	}
}

func TestDelegateLedRejectsUnscopedTargetsBeforeOpeningWork(t *testing.T) {
	f := newDirectEnrollFixture(t, false)
	other, external, left := f.session, f.session, f.session
	other.ID, other.ConversationID = "other", "other-chat"
	external.ID, external.Agent.ExecutionKind = "external", ""
	left.ID, left.Status = "left", collaboration.SessionLeft
	foreign := f.session
	foreign.ID, foreign.UserID = "foreign", "other-user"
	temporary := f.session
	temporary.ID, temporary.Agent.IdentitySource, temporary.Agent.AssetID = "temporary", "temporary", ""
	f.members.sessions = []collaboration.Session{f.session, other, external, left, foreign, temporary}
	bridge := webLedBridge{auto: f.auto}
	for _, id := range []string{f.session.Agent.AssetID, other.ID, external.ID, left.ID, foreign.ID, temporary.ID} {
		raw, err := json.Marshal(map[string]string{"sessionId": id, "instruction": "Review tests"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := bridge.DelegateLed(t.Context(), f.principal, "ws", "conv", "turn", raw); !errors.Is(err, collaborationrun.ErrTargetNotInRoot) {
			t.Fatalf("unscoped target %s returned %v", id, err)
		}
	}
	call := json.RawMessage(`{"sessionId":"direct-session","instruction":"Review tests"}`)
	if _, err := bridge.DelegateLed(t.Context(), f.principal, "ws", "conv", "unproven-turn", call); !errors.Is(err, collaborationrun.ErrRootAuthorityRejected) {
		t.Fatalf("delegate without current human turn = %v", err)
	}
	for _, args := range []string{`{}`, `{"agentId":"  "}`, `{"employeeId":"a","agentId":"b"}`} {
		if _, err := bridge.EnsureLedMember(t.Context(), f.principal, "ws", "conv", "turn", json.RawMessage(args)); !errors.Is(err, collaborationrun.ErrInvalid) {
			t.Fatalf("ensure without a valid identity = %v", err)
		}
	}
	_, err := f.auto.service.ResolveOwnerWork(t.Context(), f.principal, collaborationrun.WorkRouteQuery{OwnerUserID: f.principal.SubjectID, WorkspaceID: "ws", ConversationID: "conv"})
	if !errors.Is(err, collaborationrun.ErrNotFound) || len(f.members.starts) != 0 {
		t.Fatalf("unscoped delegate opened Work or started execution: %v %+v", err, f.members.starts)
	}
}

func TestDelegateLedRejectsStaleEmployeeBeforeOpeningWork(t *testing.T) {
	f := newDirectEnrollFixture(t, false)
	f.members.sessions[0].Agent.IdentitySource = "employee"
	f.auto.employees = directEnrollEmployee{value: employee.View{Instance: employee.Instance{
		EmployeeID: f.lock.AssetID, OwnerUserID: f.principal.SubjectID, Kind: employee.Professional, Lifecycle: employee.Active,
		Configuration: &employee.Configuration{Instructions: "The Employee has since been edited"},
	}, Readiness: employee.Readiness{State: employee.Ready}}}
	bridge := webLedBridge{auto: f.auto}
	call := json.RawMessage(`{"sessionId":"direct-session","instruction":"Review tests"}`)
	if _, err := bridge.DelegateLed(t.Context(), f.principal, "ws", "conv", "turn", call); !errors.Is(err, collaborationrun.ErrTargetMismatch) {
		t.Fatalf("stale member delegate = %v", err)
	}
	_, err := f.auto.service.ResolveOwnerWork(t.Context(), f.principal, collaborationrun.WorkRouteQuery{OwnerUserID: f.principal.SubjectID, WorkspaceID: "ws", ConversationID: "conv"})
	if !errors.Is(err, collaborationrun.ErrNotFound) || len(f.members.starts) != 0 {
		t.Fatalf("stale member opened Work or started execution: %v, %+v", err, f.members.starts)
	}
}

func TestWebRoleSearchOmitsEmployeeInstructionsAndBoundsDirectory(t *testing.T) {
	longInstructions := strings.Repeat("private instruction ", 4096)
	employees := make([]employee.View, 24)
	for i := range employees {
		employees[i] = employee.View{Instance: employee.Instance{EmployeeID: "employee-id", DisplayName: "Reviewer",
			Configuration: &employee.Configuration{Instructions: longInstructions}}, Responsibility: strings.Repeat("架", 1024),
			Readiness: employee.Readiness{State: employee.Ready}}
	}
	summary := webRoleSearchEmployees(employees, "review")
	raw, err := json.Marshal(summary)
	if err != nil || len(summary) != 20 || len(raw) >= 64<<10 || strings.Contains(string(raw), "private instruction") ||
		summary[0]["readiness"] != "ready" || summary[0]["employeeId"] != "employee-id" {
		t.Fatalf("employee search exposed instructions or lost its bounds: count=%d bytes=%d, %v", len(summary), len(raw), err)
	}
	if len(webRoleSearchEmployees(employees, "nomatch")) != 0 {
		t.Fatal("employee query matched an unrelated entry")
	}
}
