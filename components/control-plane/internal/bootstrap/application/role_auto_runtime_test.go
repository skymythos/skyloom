package application

import (
	"context"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/managedruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
	"github.com/jackc/pgx/v5/pgxpool"
)

type autoRuntimeExecutions struct {
	states  map[string]managedruntime.State
	targets []collaboration.ExecutionTarget
	cancels int
}

func (e *autoRuntimeExecutions) Get(_ context.Context, _ identity.Principal, _, _, id string, target *collaboration.ExecutionTarget) (managedruntime.Execution, error) {
	e.targets = append(e.targets, *target)
	state := e.states[id]
	if state == "" {
		state = managedruntime.StateWorking
	}
	return managedruntime.Execution{ID: id, State: state}, nil
}
func (e *autoRuntimeExecutions) Reconcile(_ context.Context, _ identity.Principal, _, _, id string, target *collaboration.ExecutionTarget) (managedruntime.State, error) {
	e.cancels++
	e.targets = append(e.targets, *target)
	return e.states[id], nil
}

type autoExecutionReferences struct {
	starts  []collaboration.InvocationRequest
	lookups []collaboration.InvocationRequest
}

func (r *autoExecutionReferences) List(context.Context, identity.Principal, string, string) (collaboration.ConversationState, error) {
	return collaboration.ConversationState{}, nil
}
func (r *autoExecutionReferences) Delegate(_ context.Context, _ identity.Principal, q collaboration.InvocationRequest) (collaboration.InvocationResult, error) {
	r.starts = append(r.starts, q)
	return collaboration.InvocationResult{InvocationID: q.InvocationID, SessionID: q.SessionID, ExecutionID: managedrole.ExecutionID(q.InvocationID), Status: collaboration.SessionWorking}, nil
}
func (r *autoExecutionReferences) LookupInvocation(_ context.Context, _ identity.Principal, q collaboration.InvocationRequest) (collaboration.InvocationResult, error) {
	r.lookups = append(r.lookups, q)
	return collaboration.InvocationResult{InvocationID: q.InvocationID, SessionID: q.SessionID, ExecutionID: managedrole.ExecutionID(q.InvocationID), Status: collaboration.SessionReady, Text: "verified result " + q.InvocationID}, nil
}

type autoRuntimeTarget struct{ participant collaborationrun.Participant }

func (t autoRuntimeTarget) CurrentTarget(context.Context, identity.Principal, collaborationrun.TargetScope, string) (collaborationrun.Participant, error) {
	return t.participant, nil
}

func autoRuntimeFixture(t *testing.T, setup ...func(*roleAutoAuthority, *pgxpool.Pool, *collaborationrun.RootProofRequest)) (*roleAutoRuntime, collaborationrun.Root, collaborationrun.CoordinatorActivation, *autoExecutionReferences, *autoRuntimeExecutions, identity.Principal) {
	t.Helper()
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
	auth, principals, _, _, proof := autoAuthorityFixture()
	auth.now = repo.Now
	for _, configure := range setup {
		configure(&auth, pool, &proof)
	}
	target := collaborationrun.ExecutionTarget{Kind: collaborationrun.TargetDevelopmentEnvironment, ID: "environment-original", Generation: 9}
	participant := collaborationrun.Participant{SessionID: "child", AgentID: "role-child", ReleaseID: "release", ReleaseVersion: "1.0.0", ReleaseDigest: "digest", OwnerUserID: "owner", OrganizationID: "org", WorkspaceID: "ws", Project: collaborationrun.ProjectRef{Authority: collaborationrun.ProjectConversationWorkspace, ID: "conv"}, AudienceDigest: collaborationrun.AudienceDigest(collaborationrun.Audience{Kind: collaborationrun.AudienceDirect, ID: "owner"}), Execution: target}
	service, err := collaborationrun.New(collaborationrun.Config{BudgetMode: collaborationrun.BudgetNone, Repository: repo, Authority: auth, Targets: autoRuntimeTarget{participant}, Checker: auth, ProofMaxAge: time.Minute, LeaseTTL: time.Minute, Owner: "test"})
	if err != nil {
		t.Fatal(err)
	}
	root, err := service.OpenRoot(t.Context(), principals.principal, collaborationrun.OpenRootRequest{Proof: proof, SessionIDs: []string{"child"}})
	if err != nil {
		t.Fatal(err)
	}
	activation := collaborationrun.CoordinatorActivation{ID: "initial", RootID: root.ID, SessionID: "parent", InvocationID: "initial-parent", Target: target, State: "running"}
	if err = repo.BindCoordinator(t.Context(), activation); err != nil {
		t.Fatal(err)
	}
	roles := &autoExecutionReferences{}
	executions := &autoRuntimeExecutions{states: map[string]managedruntime.State{}}
	a := &roleAutoRuntime{repo: repo, service: service, authority: auth, roles: roles, control: roleAutoExecution{repo: repo, principals: principals, roles: roles, executions: executions}}
	return a, root, activation, roles, executions, principals.principal
}
func TestAutoCoordinatorCapabilityCannotMoveToChildOrAnotherTarget(t *testing.T) {
	t.Parallel()
	a, root, parent, _, _, p := autoRuntimeFixture(t)
	target, err := autoExecutionTarget(p.SubjectID, parent.Target)
	if err != nil {
		t.Fatal(err)
	}
	in := managedruntime.StartRequest{InvocationID: parent.InvocationID, SessionID: "child", TurnID: root.SourceTurnID, Target: &target, Workspace: managedruntime.WorkspaceBinding{WorkspaceID: root.WorkspaceID, ConversationID: root.ConversationID}, Definition: managedruntime.Definition{AgentID: root.CoordinatorID}}
	if capability, err := a.Prepare(t.Context(), p, in); err == nil || capability != nil {
		t.Fatal("child inherited coordinator capability")
	}
	in.SessionID = parent.SessionID
	target.Generation++
	if capability, err := a.Prepare(t.Context(), p, in); err == nil || capability != nil {
		t.Fatal("changed machine generation inherited coordinator capability")
	}
}

func TestAutomaticWebRuntimeStartsWithoutIM(t *testing.T) {
	t.Parallel()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	authority, principals, _, chat, proof := autoAuthorityFixture()
	chat.detail.Conversation.AgentBotID = workspaceagent.FusionBotAgentID
	automatic, err := configureRoleAutoRuntime(pool, nil, authority, managedRoleExecutionClient{}, cloudCapabilityBridge{}, "web-only", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	root, err := (webLedBridge{auto: automatic}).fusionRoot(t.Context(), principals.principal, proof.WorkspaceID, proof.ConversationID, proof.TurnID, true)
	if err != nil || root.ContractVersion != collaborationrun.ContractFusionBot || root.Source != collaborationrun.SourceWebTurn {
		t.Fatalf("web-only root: %+v %v", root, err)
	}
	if coordinator, err := automatic.Prepare(t.Context(), principals.principal, managedruntime.StartRequest{InvocationID: "member-not-main"}); err != nil || coordinator != nil {
		t.Fatalf("member upgraded to coordinator: %+v %v", coordinator, err)
	}
	if err := automatic.Publish(t.Context(), collaborationrun.Event{RootID: root.ID, Type: "delegation.admitted"}); err != nil {
		t.Fatal(err)
	}
}
