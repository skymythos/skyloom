package application

import (
	"context"
	"strings"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/managedruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	questions "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
)

func TestTwoOwnersFreezeDifferentCapabilitiesAndRejectUnauthorizedMCP(t *testing.T) {
	t.Parallel()
	goRef := collaborationrun.CapabilityRef{Kind: "skill", Name: "go", Version: "1.0.0", Digest: "sha256:" + strings.Repeat("a", 64)}
	javaRef := collaborationrun.CapabilityRef{Kind: "skill", Name: "java", Version: "1.0.0", Digest: "sha256:" + strings.Repeat("b", 64)}
	mcpRef := collaborationrun.CapabilityRef{Kind: "mcp", Name: "review", Version: "1.0.0", Digest: "sha256:" + strings.Repeat("c", 64)}
	repo := &profileRepo{byOwner: map[string]collaborationrun.RoleUseProfile{
		"alice": profileWith(goRef, ""),
		"bob":   profileWith(javaRef, ""),
		"carol": profileWith(mcpRef, ""),
	}}
	execution := roleAutoExecution{repo: repo, roles: &profileCapabilityAuthority{capturingRoles: &capturingRoles{}, repo: repo}, connectors: &capabilityConnectors{allow: func(context.Context, identity.Principal, string, string) (bool, error) {
		return false, nil
	}}}
	_, _, alice, err := execution.freezeOwnerProfile(t.Context(), identity.Principal{SubjectID: "alice"}, dispatchFor("alice"))
	if err != nil || alice == nil || len(alice.Refs) != 1 || alice.Refs[0].Name != "go" {
		t.Fatalf("alice = %+v %v", alice, err)
	}
	_, _, bob, err := execution.freezeOwnerProfile(t.Context(), identity.Principal{SubjectID: "bob"}, dispatchFor("bob"))
	if err != nil || bob == nil || len(bob.Refs) != 1 || bob.Refs[0].Name != "java" || bob.Refs[0] == alice.Refs[0] {
		t.Fatalf("bob = %+v %v", bob, err)
	}
	if _, _, _, err = execution.freezeOwnerProfile(t.Context(), identity.Principal{SubjectID: "carol"}, dispatchFor("carol")); err == nil {
		t.Fatal("mcp without an authorized connector was frozen")
	}
	execution.connectors.allow = func(context.Context, identity.Principal, string, string) (bool, error) { return true, nil }
	repo.byOwner["carol"] = profileWith(mcpRef, "conn-carol")
	_, _, carol, err := execution.freezeOwnerProfile(t.Context(), identity.Principal{SubjectID: "carol"}, dispatchFor("carol"))
	if err != nil || carol == nil || !carol.ConnectorAuthorized || carol.Refs[0].Kind != "mcp" {
		t.Fatalf("authorized mcp = %+v %v", carol, err)
	}
}

func TestStartDelegationPrefixesStoredGroupContext(t *testing.T) {
	t.Parallel()
	repo := &profileRepo{contextText: "选中的结论", contextDigest: "digest-selected"}
	roles := &capturingRoles{}
	execution := roleAutoExecution{repo: repo, principals: resolvingPrincipals{}, roles: roles, executions: workingExecutions{}, connectors: &capabilityConnectors{}}
	root := collaborationrun.Root{ID: "root-group", OwnerUserID: "alice", WorkspaceID: "ws-1", ConversationID: "conv-group", ContractVersion: collaborationrun.ContractFusionBot}
	delegation := collaborationrun.Delegation{ID: "invoke-1", RootID: root.ID, TargetSessionID: "session-1", State: collaborationrun.DelegationDispatching, Execution: collaborationrun.ExecutionTarget{Kind: collaborationrun.TargetDevelopmentEnvironment, ID: "env-1", Generation: 1}}
	if _, err := execution.StartDelegation(t.Context(), identity.Principal{SubjectID: "alice"}, collaborationrun.DispatchExecution{Root: root, Delegation: delegation, Instruction: "继续做"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(roles.instruction, "选中的结论") || strings.Contains(roles.instruction, "后来的私人消息") {
		t.Fatalf("instruction = %s", roles.instruction)
	}
}

func TestOwnerQuestionPortsStayOnTheirInstance(t *testing.T) {
	t.Parallel()
	first := larkChatActions{ownerQuestions: markQuestions("web")}
	second := larkChatActions{ownerQuestions: markQuestions("im")}
	if first.ownerQuestions == nil || second.ownerQuestions == nil || first.ownerQuestions == second.ownerQuestions {
		t.Fatal("question ports were shared or missing")
	}
}

func profileWith(ref collaborationrun.CapabilityRef, connection string) collaborationrun.RoleUseProfile {
	converted := []assetlibrary.ManagedCapabilityReference{{Kind: ref.Kind, Name: ref.Name, Version: ref.Version, Digest: ref.Digest}}
	return collaborationrun.RoleUseProfile{ID: "profile", Revision: 2, AgentID: "agent-dev", CapabilityDigest: collaboration.CapabilitySnapshotDigest(converted), CapabilityRefs: []collaborationrun.CapabilityRef{ref}, ConnectionRef: connection}
}

func dispatchFor(owner string) collaborationrun.DispatchExecution {
	return collaborationrun.DispatchExecution{
		Root:       collaborationrun.Root{ID: "root-" + owner, OwnerUserID: owner, WorkspaceID: "ws-1", OrganizationID: "org-1"},
		Delegation: collaborationrun.Delegation{TargetSessionID: "session-1"},
	}
}

type profileRepo struct {
	collaborationrun.Repository
	byOwner       map[string]collaborationrun.RoleUseProfile
	contextText   string
	contextDigest string
}

func (r *profileRepo) ListParticipants(context.Context, string) ([]collaborationrun.Participant, error) {
	return []collaborationrun.Participant{{SessionID: "session-1", AgentID: "agent-dev"}}, nil
}

func (r *profileRepo) ResolveRoleProfile(_ context.Context, query collaborationrun.ProfileQuery) (collaborationrun.ProfileResolution, error) {
	profile, ok := r.byOwner[query.OwnerUserID]
	if !ok {
		profile = collaborationrun.RoleUseProfile{ID: "release", CapabilityDigest: "release-default"}
	}
	if query.CapabilityDigest != "" && profile.CapabilityDigest != query.CapabilityDigest {
		return collaborationrun.ProfileResolution{Status: "blocked", Source: "missing"}, nil
	}
	return collaborationrun.ProfileResolution{Status: "ready", Profile: profile, Source: "workspace"}, nil
}

func (r *profileRepo) GroupContext(context.Context, string) (string, string, error) {
	return r.contextText, r.contextDigest, nil
}

type resolvingPrincipals struct{}

func (resolvingPrincipals) ResolveActivePrincipal(_ context.Context, subject string) (identity.Principal, error) {
	return identity.Principal{SubjectID: subject}, nil
}

type capturingRoles struct{ instruction string }

func (c *capturingRoles) Delegate(_ context.Context, _ identity.Principal, request collaboration.InvocationRequest) (collaboration.InvocationResult, error) {
	c.instruction = request.Instruction
	return collaboration.InvocationResult{InvocationID: request.InvocationID, SessionID: request.SessionID, ExecutionID: managedrole.ExecutionID(request.InvocationID)}, nil
}

func (c *capturingRoles) LookupInvocation(context.Context, identity.Principal, collaboration.InvocationRequest) (collaboration.InvocationResult, error) {
	return collaboration.InvocationResult{}, nil
}

type workingExecutions struct{}

func (workingExecutions) Get(_ context.Context, _ identity.Principal, _, _, executionID string, _ *collaboration.ExecutionTarget) (managedruntime.Execution, error) {
	return managedruntime.Execution{ID: executionID, State: managedruntime.StateWorking}, nil
}

func (workingExecutions) Reconcile(context.Context, identity.Principal, string, string, string, *collaboration.ExecutionTarget) (managedruntime.State, error) {
	return managedruntime.StateWorking, nil
}

type markQuestions string

func (markQuestions) ListUserQuestions(context.Context, identity.Principal, string, string) ([]questions.Question, error) {
	return nil, nil
}

func (markQuestions) RespondUserQuestion(context.Context, identity.Principal, string, string, questions.RespondRequest) (questions.Question, error) {
	return questions.Question{}, nil
}

func (markQuestions) DeliverUserQuestion(context.Context, identity.Principal, workspaceagent.DeliverUserQuestionRequest) (questions.Question, error) {
	return questions.Question{}, nil
}

// profileCapabilityAuthority 模拟已经重新鉴权的Agent发布物，而非从Profile自授能力。
type profileCapabilityAuthority struct {
	*capturingRoles
	repo  *profileRepo
	locks map[string]collaboration.AgentLock
}

func (a *profileCapabilityAuthority) PublishedManagedRelease(_ context.Context, p identity.Principal, _, _, _ string) (collaboration.AgentLock, error) {
	if lock, ok := a.locks[p.SubjectID]; ok {
		return lock, nil
	}
	refs := a.repo.byOwner[p.SubjectID].CapabilityRefs
	role := &assetlibrary.ManagedRoleSpec{}
	for _, ref := range refs {
		role.CapabilityRefs = append(role.CapabilityRefs, assetlibrary.ManagedCapabilityReference{Kind: ref.Kind, Name: ref.Name, Version: ref.Version, Digest: ref.Digest})
	}
	return collaboration.AgentLock{ManagedRole: role}, nil
}

func TestFreezeOwnerProfileChecksLegacyDigestBeforeRestoringAssetIdentity(t *testing.T) {
	t.Parallel()
	ref := collaborationrun.CapabilityRef{Kind: "mcp", Name: "issues", Version: "1.0.0", Digest: "sha256:" + strings.Repeat("a", 64)}
	exact := assetlibrary.ManagedCapabilityReference{Kind: ref.Kind, Name: ref.Name, Version: ref.Version, Digest: ref.Digest, AssetID: managedAssetID}
	repo := &profileRepo{byOwner: map[string]collaborationrun.RoleUseProfile{"alice": profileWith(ref, "")}}
	authority := &profileCapabilityAuthority{capturingRoles: &capturingRoles{}, repo: repo, locks: map[string]collaboration.AgentLock{"alice": {ManagedRole: &assetlibrary.ManagedRoleSpec{CapabilityRefs: []assetlibrary.ManagedCapabilityReference{exact}}}}}
	execution := roleAutoExecution{repo: repo, roles: authority, connectors: &capabilityConnectors{requires: func(_ context.Context, _ identity.Principal, _ string, refs []assetlibrary.ManagedCapabilityReference) (bool, error) {
		if len(refs) != 1 || refs[0].AssetID != managedAssetID {
			t.Fatal("requires lost exact UUID")
		}
		return false, nil
	}}}
	_, snapshot, allowance, err := execution.freezeOwnerProfile(t.Context(), identity.Principal{SubjectID: "alice"}, dispatchFor("alice"))
	if err != nil || allowance == nil {
		t.Fatalf("freeze: %v", err)
	}
	if snapshot != collaboration.CapabilitySnapshotDigest(allowance.Refs) || snapshot == repo.byOwner["alice"].CapabilityDigest {
		t.Fatal("legacy profile digest confused with exact execution snapshot")
	}
	profile := repo.byOwner["alice"]
	profile.CapabilityDigest = "tampered"
	repo.byOwner["alice"] = profile
	if _, _, _, err = execution.freezeOwnerProfile(t.Context(), identity.Principal{SubjectID: "alice"}, dispatchFor("alice")); err == nil {
		t.Fatal("tampered legacy profile accepted")
	}
}
