package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestEmployeeEnrollmentReplayKeepsInitialConfiguration(t *testing.T) {
	t.Parallel()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repo, err := collaborationrun.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	auth, principals, _, chat, proof := autoAuthorityFixture()
	chat.detail.Conversation.AgentBotID = workspaceagent.FusionBotAgentID
	auth.now = repo.Now
	service, err := collaborationrun.New(collaborationrun.Config{BudgetMode: collaborationrun.BudgetNone, Repository: repo, Authority: auth, Targets: auth, Checker: auth, ManagedRoles: ensureManaged{}, ProofMaxAge: time.Minute, LeaseTTL: time.Minute, Owner: "employee-replay"})
	if err != nil {
		t.Fatal(err)
	}
	root, err := service.OpenRoot(t.Context(), principals.principal, collaborationrun.OpenRootRequest{Proof: proof, ContractVersion: collaborationrun.ContractFusionBot, CoordinatorSessionID: "conv"})
	if err != nil {
		t.Fatal(err)
	}
	value := employee.Instance{EmployeeID: "worker", OwnerUserID: "owner", Kind: employee.Professional, Lifecycle: employee.Active, Configuration: &employee.Configuration{Instructions: "old"}}
	directory := &workNodeDirectoryFixture{view: employee.View{Instance: value, Readiness: employee.Readiness{State: employee.Ready}}}
	previous := employeeRuntimeLock(value, "ws")
	roles := &ensurePreparer{lock: previous, previous: previous}
	auto := &roleAutoRuntime{repo: repo, service: service, authority: auth, roles: roles, employees: directory, resolveProfile: func(context.Context, identity.Principal, collaborationrun.ProfileQuery) (collaborationrun.ProfileResolution, error) {
		return collaborationrun.ProfileResolution{Status: "blocked", Profile: collaborationrun.RoleUseProfile{EmployeeID: "worker", AgentID: "worker", ReleaseID: previous.ReleaseID}}, nil
	}}
	profile, err := repo.SaveRoleProfile(t.Context(), collaborationrun.RoleUseProfile{EmployeeID: "worker", AgentID: "worker", OwnerUserID: "owner", OrganizationID: "org", WorkspaceID: "ws", ReleaseID: previous.ReleaseID, CapabilityDigest: "capabilities", ProfileDigest: "frozen-profile"})
	if err != nil {
		t.Fatal(err)
	}
	// Store the same frozen profile used by the enrollment, so retry verifies employee ownership.
	auto.resolveProfile = func(context.Context, identity.Principal, collaborationrun.ProfileQuery) (collaborationrun.ProfileResolution, error) {
		return collaborationrun.ProfileResolution{Status: "blocked", Profile: profile}, nil
	}
	raw := json.RawMessage(`{"employeeId":"worker","commandId":"employee-command"}`)
	first, err := auto.ensureLedMember(t.Context(), principals.principal, root, raw)
	if err != nil {
		t.Fatal(err)
	}
	directory.view.Configuration = &employee.Configuration{Instructions: "new"}
	roles.lock = employeeRuntimeLock(directory.view.Instance, "ws")
	prepares := directory.prepares
	replay, err := auto.ensureLedMember(t.Context(), principals.principal, root, raw)
	if err != nil || string(first) != string(replay) || directory.prepares != prepares {
		t.Fatalf("replay replaced original configuration: %s %v prepares=%d", replay, err, directory.prepares)
	}
	if roles.previous.ManagedRole.Instructions != "old" || roles.lock.ManagedRole.Instructions != "new" {
		t.Fatal("test did not change current configuration")
	}
}

func TestCurrentEmployeeEnrollmentReplacesEditedConfigurationForNextExecution(t *testing.T) {
	t.Parallel()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repo, err := collaborationrun.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	auth, principals, _, chat, proof := autoAuthorityFixture()
	chat.detail.Conversation.AgentBotID = workspaceagent.FusionBotAgentID
	auth.now = repo.Now
	auth.scopes = autoScope{collaboration.ConversationScope{OwnerUserID: "owner", WorkspaceID: "ws", ConversationID: "conv", Audience: collaboration.ConversationAudienceOwnerPrivate}}
	value := employee.Instance{EmployeeID: "worker", OwnerUserID: "owner", Kind: employee.Professional, Lifecycle: employee.Active, Configuration: &employee.Configuration{Instructions: "old"}}
	value.Configuration.DefaultModel = &employee.ModelRef{GatewayID: "gateway", Model: "model"}
	lock := employeeRuntimeLock(value, "ws")
	session := collaboration.Session{ID: "employee-session", Agent: lock}
	authority := &autoMemberAuthority{session: session, target: collaboration.ExecutionTarget{Kind: collaboration.ExecutionTargetMachine, MachineID: "machine", OwnerID: "owner", Generation: 2}}
	auth.roles = authority
	service, err := collaborationrun.New(collaborationrun.Config{BudgetMode: collaborationrun.BudgetNone, Repository: repo, Authority: auth, Targets: auth, Checker: auth, ManagedRoles: ensureManaged{}, ProofMaxAge: time.Minute, LeaseTTL: time.Minute, Owner: "employee-update"})
	if err != nil {
		t.Fatal(err)
	}
	root, err := service.OpenRoot(t.Context(), principals.principal, collaborationrun.OpenRootRequest{Proof: proof, ContractVersion: collaborationrun.ContractFusionBot, CoordinatorSessionID: "conv"})
	if err != nil {
		t.Fatal(err)
	}
	directory := &workNodeDirectoryFixture{view: employee.View{Instance: value, Readiness: employee.Readiness{State: employee.Ready}}}
	roles := &ensurePreparer{lock: lock, previous: lock, session: session}
	profile, err := repo.SaveRoleProfile(t.Context(), collaborationrun.RoleUseProfile{OwnerUserID: "owner", OrganizationID: "org", WorkspaceID: "ws", EmployeeID: "worker", AgentID: "worker", ReleaseID: lock.ReleaseID, CapabilityDigest: "caps", ProfileDigest: "old-profile"})
	if err != nil {
		t.Fatal(err)
	}
	auto := &roleAutoRuntime{repo: repo, service: service, authority: auth, roles: roles, employees: directory, control: roleAutoExecution{connectors: &capabilityConnectors{}}, resolveProfile: func(context.Context, identity.Principal, collaborationrun.ProfileQuery) (collaborationrun.ProfileResolution, error) {
		return collaborationrun.ProfileResolution{Status: "ready", Profile: profile}, nil
	}}
	first, err := auto.ensureLedMember(t.Context(), principals.principal, root, json.RawMessage(`{"employeeId":"worker","commandId":"first"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(first), `"state":"joined"`) {
		t.Fatalf("employee did not join: %s", first)
	}
	directory.view.Configuration = &employee.Configuration{Instructions: "new", DefaultModel: value.Configuration.DefaultModel}
	roles.lock = employeeRuntimeLock(directory.view.Instance, "ws")
	roles.session = collaboration.Session{ID: "new-employee-session", Agent: roles.lock}
	authority.session = roles.session
	profile, err = repo.SaveRoleProfile(t.Context(), collaborationrun.RoleUseProfile{OwnerUserID: "owner", OrganizationID: "org", WorkspaceID: "ws", EmployeeID: "worker", AgentID: "worker", ReleaseID: roles.lock.ReleaseID, CapabilityDigest: "caps", ProfileDigest: "new-profile", ExpectedRevision: profile.Revision})
	if err != nil {
		t.Fatal(err)
	}
	authority.err = collaboration.ErrAgentUnavailable
	if _, err := auto.ensureLedMember(t.Context(), principals.principal, root, json.RawMessage(`{"employeeId":"worker","commandId":"next"}`)); err == nil {
		t.Fatal("unavailable target completed replacement")
	}
	pending, err := repo.GetEnrollment(t.Context(), root.ID, "next")
	if err != nil || pending.State != collaborationrun.EnrollmentPrepared || pending.ReplacementOf != "employee-session" {
		t.Fatalf("replacement intent not recoverable: %+v %v", pending, err)
	}
	authority.err = nil
	next, err := auto.ensureLedMember(t.Context(), principals.principal, root, json.RawMessage(`{"employeeId":"worker","commandId":"next"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(next), `"sessionId":"new-employee-session"`) {
		t.Fatalf("edited employee reused original session: %s", next)
	}
	replay, err := auto.ensureLedMember(t.Context(), principals.principal, root, json.RawMessage(`{"employeeId":"worker","commandId":"next"}`))
	if err != nil || string(replay) != string(next) {
		t.Fatalf("replacement replay: %s %v", replay, err)
	}
	selected := auto.employees
	auto.employees = nil
	if _, err := auto.ensureLedMember(t.Context(), principals.principal, root, json.RawMessage(`{"employeeId":"worker","commandId":"no-authority"}`)); !errors.Is(err, collaborationrun.ErrAuthorityDependency) {
		t.Fatalf("missing employee authority: %v", err)
	}
	auto.employees = selected
	directory.err = employee.ErrUnavailable
	if _, err := auto.ensureLedMember(t.Context(), principals.principal, root, json.RawMessage(`{"employeeId":"worker","commandId":"unavailable"}`)); !errors.Is(err, employee.ErrUnavailable) {
		t.Fatalf("employee unavailable: %v", err)
	}
	directory.err = nil
	directory.view.Readiness.State = employee.Blocked
	if _, err := auto.ensureLedMember(t.Context(), principals.principal, root, json.RawMessage(`{"employeeId":"worker","commandId":"blocked"}`)); !errors.Is(err, employee.ErrNotReady) {
		t.Fatalf("blocked employee accepted: %v", err)
	}
	directory.view.Readiness.State = employee.Ready
	if _, err := auto.ensureLedMember(t.Context(), principals.principal, root, json.RawMessage(`{"employeeId":"worker","commandId":"forged-snapshot","releaseId":"forged"}`)); !errors.Is(err, collaborationrun.ErrConflict) {
		t.Fatalf("forged configuration accepted: %v", err)
	}
	members, err := repo.ListParticipants(t.Context(), root.ID)
	if err != nil || len(members) != 2 {
		t.Fatalf("history not retained: %+v %v", members, err)
	}
	if _, err := auto.ensureLedMember(t.Context(), principals.principal, root, json.RawMessage(`{"employeeId":"worker","agentId":"foreign"}`)); !errors.Is(err, collaborationrun.ErrInvalid) {
		t.Fatalf("foreign employee override: %v", err)
	}
}
