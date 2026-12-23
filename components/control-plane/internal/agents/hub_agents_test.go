package agentsservice

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/recovery"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

type hubResolverFunc func(context.Context, iam.Principal, string, automation.AgentReference, string) (HubAgent, error)

func (f hubResolverFunc) Resolve(ctx context.Context, p iam.Principal, w string, ref automation.AgentReference, runtimeOverride string) (HubAgent, error) {
	return f(ctx, p, w, ref, runtimeOverride)
}

func TestHubPlanCannotBeReplacedByAuthorExecutionFields(t *testing.T) {
	s, _, _, _ := credentialFixture(t)
	def := definition()
	node := &def.Graph.WorkNodes[0]
	node.Prompt, node.Model, node.RuntimeID = "override role", "attacker::model", "attacker-cli"
	node.Task = "Task: {{input.value}}"
	revision, err := s.Check(t.Context(), principal(iam.WorkspaceMember), def)
	if err != nil {
		t.Fatal(err)
	}
	frozen := revision.Definition.Graph.WorkNodes[0]
	if frozen.Prompt != node.Task || frozen.Model != "gateway::model" || frozen.RuntimeID != "codex" || frozen.RolePrompt != "Fixture Hub Agent" || *frozen.AgentRef != *node.AgentRef {
		t.Fatal(frozen)
	}
	node.AgentRef = nil
	if _, err = s.Check(t.Context(), principal(iam.WorkspaceMember), def); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	s.Agents = nil
	if _, err = s.Check(t.Context(), principal(iam.WorkspaceMember), definition()); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestRunUsesFrozenExecutorAndRechecksHubAtDispatch(t *testing.T) {
	s, store, worker, _ := credentialFixture(t)
	caller := principal(iam.WorkspaceMember)
	caller.SubjectID = "trigger-user"
	seen := ""
	s.Agents = hubResolverFunc(func(ctx context.Context, p iam.Principal, w string, ref automation.AgentReference, runtimeOverride string) (HubAgent, error) {
		seen = p.SubjectID
		return fixtureHubAgents{}.Resolve(ctx, p, w, ref, runtimeOverride)
	})
	run, err := s.invokeDirect(t.Context(), caller, "w", store.revision.Definition.ID, 1, map[string]any{"value": "a"}, "k", nil)
	if err != nil || run.CreatedBy != "trigger-user" || run.RunAs != "member" || seen != "member" {
		t.Fatal(run, seen, err)
	}
	s.Agents = hubResolverFunc(func(context.Context, iam.Principal, string, automation.AgentReference, string) (HubAgent, error) {
		return HubAgent{}, ErrForbidden
	})
	if err = s.reconcile(t.Context(), run); err != nil || worker.starts != 0 || store.run.Status != "failed" {
		t.Fatal(store.run, worker.starts, err)
	}
}

func TestAttemptAuthorizationRejectsRevocationTamperingAndStaleGeneration(t *testing.T) {
	s, store, _, _ := credentialFixture(t)
	run := invokeFixture(t, s)
	gate, err := s.signAttempts(run, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	check := automation.AttemptAuthorizationCheck{RunID: run.ID, Digest: run.Digest, NodeID: "agent"}
	if err = s.AuthorizeAttempt(t.Context(), gate.Token.Reveal(), check); err != nil {
		t.Fatal(err)
	}
	if err = s.AuthorizeAttempt(t.Context(), gate.Token.Reveal()+"x", check); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	for _, bad := range []automation.AttemptAuthorizationCheck{{RunID: "another", Digest: run.Digest, NodeID: "agent"}, {RunID: run.ID, Digest: "other", NodeID: "agent"}, {RunID: run.ID, Digest: run.Digest, NodeID: "other"}} {
		if err = s.AuthorizeAttempt(t.Context(), gate.Token.Reveal(), bad); err == nil {
			t.Fatal(bad)
		}
	}
	s.Principals = func(context.Context, string) (iam.Principal, error) {
		return iam.Principal{}, iam.ErrAuthenticationFailed
	}
	if err = s.AuthorizeAttempt(t.Context(), gate.Token.Reveal(), check); err == nil {
		t.Fatal("revoked executor accepted")
	}
	s.Principals = fixturePrincipals
	store.run.ExecutionGeneration = 2
	if err = s.AuthorizeAttempt(t.Context(), gate.Token.Reveal(), check); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	store.run = run
	s.Gate.Now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	if err = s.AuthorizeAttempt(t.Context(), gate.Token.Reveal(), check); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
}

func TestAttemptAuthorizationAllowsOnlyItsPendingRecovery(t *testing.T) {
	s, store, _ := recoveryFixture(t)
	run := store.run
	check := automation.AttemptAuthorizationCheck{RunID: run.ID, Digest: run.Digest, NodeID: "agent"}
	gate, err := s.signAttempts(run, "resume", 2)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.AuthorizeAttempt(t.Context(), gate.Token.Reveal(), check); err == nil {
		t.Fatal("unaccepted recovery authorized")
	}
	command := recovery.Command{Key: recovery.Key{WorkspaceID: "w", Kind: agentsRecoveryKind, RunID: run.ID, CommandID: "resume"}, ActorID: "member", ExpectedGeneration: 1, Payload: []byte(`{}`)}
	if _, err = s.Recoveries.Accept(t.Context(), command); err != nil {
		t.Fatal(err)
	}
	if err = s.AuthorizeAttempt(t.Context(), gate.Token.Reveal(), check); err != nil {
		t.Fatal(err)
	}
	store.run.Status = "running"
	store.run.ExecutionGeneration = 2
	if err = s.AuthorizeAttempt(t.Context(), gate.Token.Reveal(), check); err != nil {
		t.Fatal(err)
	}
	store.run.Status = "canceled"
	if err = s.AuthorizeAttempt(t.Context(), gate.Token.Reveal(), check); err == nil {
		t.Fatal("canceled generation authorized")
	}
}

func TestHubAdmissionFailsClosedForInvalidReleaseAndExecutor(t *testing.T) {
	s, store, _, _ := credentialFixture(t)
	def := definition()
	s.Agents = hubResolverFunc(func(context.Context, iam.Principal, string, automation.AgentReference, string) (HubAgent, error) {
		return HubAgent{Instructions: "Role", Model: "gateway::model"}, nil
	})
	if _, err := s.Check(t.Context(), principal(iam.WorkspaceMember), def); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	s.Agents = fixtureHubAgents{}
	def.Graph.WorkNodes[0].Task = " "
	if _, err := s.Check(t.Context(), principal(iam.WorkspaceMember), def); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	def = store.revision.Definition
	caller := principal(iam.WorkspaceMember)
	caller.SubjectID = "trigger"
	s.Principals = nil
	if _, err := s.agentPrincipal(t.Context(), caller, def); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	s.Principals = func(context.Context, string) (iam.Principal, error) {
		return iam.Principal{}, errors.New("identity store unavailable")
	}
	if _, err := s.agentPrincipal(t.Context(), caller, def); err == nil {
		t.Fatal("missing executor accepted")
	}
	s.Principals = func(context.Context, string) (iam.Principal, error) { return principal(iam.WorkspaceViewer), nil }
	if _, err := s.agentPrincipal(t.Context(), caller, def); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if err := verifyAgentCapabilities(capabilityDefinition(testSkill), nil); err == nil {
		t.Fatal("missing lock accepted")
	}
}

func TestAssignmentRejectsInvalidUnauthorizedAndUnavailableRequests(t *testing.T) {
	s, _, _, _ := credentialFixture(t)
	actor := principal(iam.WorkspaceMember)
	q := Assignment{WorkspaceID: "w", DefinitionID: "d", NodeID: "agent", AgentRef: fixtureEmployeeReference(), ExpectedRevision: 1}
	if _, err := s.AssignHubAgent(t.Context(), actor, "", q); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := s.AssignHubAgent(t.Context(), actor, "key", q); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	s.Agents = nil
	if _, err := s.AssignHubAgent(t.Context(), actor, "key", q); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	s.Agents = hubResolverFunc(func(context.Context, iam.Principal, string, automation.AgentReference, string) (HubAgent, error) {
		return HubAgent{}, ErrForbidden
	})
	if _, err := s.AssignHubAgent(t.Context(), actor, "key", q); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
}

func TestDraftAllowsUnassignedNodesButRejectsIncompleteReferences(t *testing.T) {
	s, store, _, _ := credentialFixture(t)
	def := definition()
	def.Graph.WorkNodes[0].AgentRef = nil
	saved, err := s.Save(t.Context(), principal(iam.WorkspaceMember), def, store.definition.Revision)
	if err != nil || saved.Graph.WorkNodes[0].AgentRef != nil || saved.Graph.WorkNodes[0].Task != def.Graph.WorkNodes[0].Task {
		t.Fatalf("unassigned draft was not preserved: %#v, %v", saved, err)
	}
	if _, err = s.Publish(t.Context(), principal(iam.WorkspaceMember), def.WorkspaceID, def.ID, saved.Revision); !errors.Is(err, ErrInvalid) {
		t.Fatalf("published unassigned node: %v", err)
	}
	def = definition()
	def.Graph.WorkNodes[0].AgentRef = &automation.AgentReference{AssetID: "a"}
	if _, err := s.Save(t.Context(), principal(iam.WorkspaceMember), def, 0); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

func TestRuntimeOverrideSurvivesSaveAndFreezesOnlyItsNode(t *testing.T) {
	service, store, _, _ := credentialFixture(t)
	def := definition()
	def.Graph.WorkNodes[0].RuntimeOverride = "claude"
	def.Graph.WorkNodes[0].RuntimeID = "untrusted-execution-field"
	saved, err := service.Save(t.Context(), principal(iam.WorkspaceMember), def, 1)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Graph.WorkNodes[0].RuntimeOverride != "claude" || saved.Graph.WorkNodes[0].RuntimeID != "" {
		t.Fatalf("author override lost or derived value persisted: %+v", saved.Graph.WorkNodes[0])
	}
	revision, err := service.Check(t.Context(), principal(iam.WorkspaceMember), saved)
	if err != nil {
		t.Fatal(err)
	}
	node := revision.Definition.Graph.WorkNodes[0]
	if node.RuntimeID != "claude" || node.RuntimeOverride != "claude" || node.Model != "gateway::model" {
		t.Fatalf("wrong frozen override: %+v", node)
	}
	if err = service.verifyHubPlan(t.Context(), principal(iam.WorkspaceMember), revision); err != nil {
		t.Fatalf("override did not survive dispatch revalidation: %v", err)
	}
	store.revision = revision
	run, err := service.invokeDirect(t.Context(), principal(iam.WorkspaceMember), "w", saved.ID, revision.Definition.Revision, map[string]any{"value": "a"}, "runtime-override", nil)
	if err != nil || len(run.Models) != 1 || run.Models[0].RuntimeID != "claude" {
		t.Fatalf("run did not freeze overridden binding: %+v, %v", run.Models, err)
	}
	saved.Graph.WorkNodes[0].RuntimeOverride = ""
	automatic, err := service.Check(t.Context(), principal(iam.WorkspaceMember), saved)
	if err != nil || automatic.Definition.Graph.WorkNodes[0].RuntimeID != "codex" || revision.Definition.Graph.WorkNodes[0].RuntimeID != "claude" {
		t.Fatalf("new automatic selection rewrote prior revision: %+v, %v", automatic, err)
	}
}
