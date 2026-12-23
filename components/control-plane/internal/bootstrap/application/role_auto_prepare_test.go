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
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	collaborationtest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/collaborationtest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

type ensureManaged struct{}

func (ensureManaged) IsFusionManagedRole(context.Context, identity.Principal, string, string, string) (bool, error) {
	return true, nil
}

type ensurePreparer struct {
	autoExecutionReferences
	calls        int
	releaseReads int
	forbid       bool
	lock         collaboration.AgentLock
	previous     collaboration.AgentLock
	session      collaboration.Session
}

func (p *ensurePreparer) PublishedManagedRole(_ context.Context, _ identity.Principal, _, _, version string) (collaboration.AgentLock, error) {
	if p.lock.IdentitySource == "employee" {
		return p.lock, nil
	}
	if version != "" && version == p.previous.ReleaseVersion && p.previous.ReleaseID != "" {
		return p.previous, nil
	}
	if version == "" || version == p.lock.ReleaseVersion || p.lock.ReleaseVersion == "" {
		return p.lock, nil
	}
	return collaboration.AgentLock{}, collaboration.ErrAgentUnavailable
}

func (p *ensurePreparer) PublishedManagedRelease(_ context.Context, _ identity.Principal, _, _, releaseID string) (collaboration.AgentLock, error) {
	p.releaseReads++
	if releaseID == p.previous.ReleaseID && p.previous.ReleaseID != "" {
		return p.previous, nil
	}
	if releaseID == p.lock.ReleaseID {
		return p.lock, nil
	}
	return collaboration.AgentLock{}, collaboration.ErrAgentUnavailable
}

func (p *ensurePreparer) PrepareDirectMember(context.Context, identity.Principal, collaboration.DirectDispatchRequest, *collaboration.ExecutionBinding) (collaboration.Session, error) {
	p.calls++
	if p.forbid {
		return collaboration.Session{}, collaboration.ErrForbidden
	}
	return p.session, nil
}

func TestEnsureLedMemberPreparesJoinsAndRecoversWithoutModelDigest(t *testing.T) {
	t.Parallel()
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
	lock := collaboration.AgentLock{AssetID: "role-child", ReleaseID: "release-1", ReleaseVersion: "1.0.0", ReleaseDigest: "digest-server", ManagedRole: &assetlibrary.ManagedRoleSpec{DefaultModel: &assetlibrary.ManagedModelRecommendation{GatewayID: "gateway", Model: "model"}, CapabilityRefs: []assetlibrary.ManagedCapabilityReference{publishedCapability("skill", "go", "a")}}}
	session := collaboration.Session{ID: "prepared-session", Agent: lock}
	auth.roles = &autoMemberAuthority{session: session, target: collaboration.ExecutionTarget{Kind: collaboration.ExecutionTargetMachine, MachineID: "machine", OwnerID: "owner", Generation: 2}}
	service, err := collaborationrun.New(collaborationrun.Config{BudgetMode: collaborationrun.BudgetNone, Repository: repo, Authority: auth, Targets: auth, Checker: auth, ManagedRoles: ensureManaged{}, ProofMaxAge: time.Minute, LeaseTTL: time.Minute, Owner: "ensure-test"})
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := service.OpenRoot(t.Context(), principals.principal, collaborationrun.OpenRootRequest{Proof: proof, SessionIDs: []string{"prepared-session"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `UPDATE collaboration_roots SET state='completed', terminal_at=clock_timestamp() WHERE id=$1`, legacy.ID); err != nil {
		t.Fatal(err)
	}
	chat.detail.Turns = []workspaceagent.Turn{{ID: "turn-2", UserID: "owner", WorkspaceID: "ws", ConversationID: "conv", MessageID: "message-2", Status: workspaceagent.TurnRunning}}
	chat.detail.Messages = append(chat.detail.Messages, workspaceagent.Message{ID: "message-2", TurnID: "turn-2", ConversationID: "conv", Role: "user", Text: "继续"})
	proof.TurnID = "turn-2"
	root, err := service.OpenRoot(t.Context(), principals.principal, collaborationrun.OpenRootRequest{Proof: proof, ContractVersion: collaborationrun.ContractFusionBot, CoordinatorSessionID: "conv"})
	if err != nil {
		t.Fatal(err)
	}
	preparer := &ensurePreparer{lock: lock, session: session}
	auto := &roleAutoRuntime{repo: repo, service: service, authority: auth, roles: preparer}
	raw, err := auto.ensureLedMember(t.Context(), principals.principal, root, json.RawMessage(`{"agentId":"role-child"}`))
	if err != nil {
		t.Fatal(err)
	}
	var joined map[string]string
	if json.Unmarshal(raw, &joined) != nil || joined["state"] != collaborationrun.EnrollmentJoined || joined["sessionId"] != "prepared-session" || joined["releaseId"] != "release-1" || preparer.calls != 1 {
		t.Fatalf("joined = %s calls=%d", raw, preparer.calls)
	}
	frozenExecution := roleAutoExecution{repo: repo, roles: preparer}
	_, _, allowance, freezeErr := frozenExecution.freezeOwnerProfile(t.Context(), principals.principal, collaborationrun.DispatchExecution{Root: root, Delegation: collaborationrun.Delegation{TargetSessionID: joined["sessionId"]}})
	if freezeErr != nil || allowance == nil || len(allowance.Refs) != 1 || allowance.Refs[0].Name != "go" || !strings.HasPrefix(allowance.ProfileDigest, "release-default:") {
		t.Fatalf("release default did not reach execution: %+v %v", allowance, freezeErr)
	}
	if _, err = auto.ensureLedMember(t.Context(), principals.principal, root, json.RawMessage(`{"agentId":"role-child","releaseDigest":"model-digest"}`)); !errors.Is(err, collaborationrun.ErrForbidden) {
		t.Fatalf("model digest was trusted: %v", err)
	}
	if err = auto.AdvanceEnrollment(t.Context(), collaborationrun.Enrollment{RootID: root.ID, CommandID: joined["commandId"], AgentID: "role-child", ReleaseID: "release-1"}); err != nil || preparer.calls != 1 {
		t.Fatalf("restart prepared again: %v calls=%d", err, preparer.calls)
	}
	if _, err = auto.ensureLedMember(t.Context(), principals.principal, legacy, json.RawMessage(`{"agentId":"role-child","commandId":"legacy-ensure"}`)); !errors.Is(err, collaborationrun.ErrConflict) {
		t.Fatalf("legacy root was prepared: %v", err)
	}
	preparer.forbid = true
	auth.roles.(*autoMemberAuthority).err = collaboration.ErrForbidden
	auto.authority = auth
	if _, err = auto.ensureLedMember(t.Context(), principals.principal, root, json.RawMessage(`{"agentId":"role-child","commandId":"revoked-ensure"}`)); !errors.Is(err, collaboration.ErrForbidden) {
		t.Fatalf("revocation = %v", err)
	}
	preparer.forbid = false
	auth.roles.(*autoMemberAuthority).err = nil
	before := preparer.calls
	raw, err = auto.ensureLedMember(t.Context(), principals.principal, root, json.RawMessage(`{"agentId":"role-child","commandId":"revoked-ensure"}`))
	if err != nil || preparer.calls != before {
		t.Fatalf("revoked enrollment was retried: %s %v calls=%d", raw, err, preparer.calls)
	}
	if json.Unmarshal(raw, &joined) != nil || joined["state"] != collaborationrun.EnrollmentBlocked {
		t.Fatalf("blocked = %s", raw)
	}
}

func TestEnsureLedMemberRestoresFrozenReleaseAndProfile(t *testing.T) {
	t.Parallel()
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
	previous := collaboration.AgentLock{AssetID: "role-child", ReleaseID: "release-1", ReleaseVersion: "1.0.0", ReleaseDigest: "digest-v1", ManagedRole: &assetlibrary.ManagedRoleSpec{DefaultModel: &assetlibrary.ManagedModelRecommendation{GatewayID: "gateway", Model: "model"}}}
	latest := previous
	latest.ReleaseID, latest.ReleaseVersion, latest.ReleaseDigest = "release-2", "2.0.0", "digest-v2"
	session := collaboration.Session{ID: "prepared-session", Agent: previous}
	roles := &autoMemberAuthority{session: session, target: collaboration.ExecutionTarget{Kind: collaboration.ExecutionTargetMachine, MachineID: "machine", OwnerID: "owner", Generation: 2}, err: collaboration.ErrNotFound}
	auth.roles = roles
	service, err := collaborationrun.New(collaborationrun.Config{BudgetMode: collaborationrun.BudgetNone, Repository: repo, Authority: auth, Targets: auth, Checker: auth, ManagedRoles: ensureManaged{}, ProofMaxAge: time.Minute, LeaseTTL: time.Minute, Owner: "ensure-freeze"})
	if err != nil {
		t.Fatal(err)
	}
	root, err := service.OpenRoot(t.Context(), principals.principal, collaborationrun.OpenRootRequest{Proof: proof, ContractVersion: collaborationrun.ContractFusionBot, CoordinatorSessionID: "conv"})
	if err != nil {
		t.Fatal(err)
	}
	preparer := &ensurePreparer{lock: latest, previous: previous, session: session}
	auto := &roleAutoRuntime{repo: repo, service: service, authority: auth, roles: preparer}
	if _, err = auto.ensureLedMember(t.Context(), principals.principal, root, json.RawMessage(`{"agentId":"role-child","commandId":"freeze-1","releaseVersion":"1.0.0"}`)); !errors.Is(err, collaboration.ErrNotFound) || preparer.calls != 1 {
		t.Fatalf("prepare did not stop before join: %v calls=%d", err, preparer.calls)
	}
	if _, err = repo.SaveRoleProfile(t.Context(), collaborationrun.RoleUseProfile{OwnerUserID: "owner", OrganizationID: "org", WorkspaceID: "ws", AgentID: "role-child", ReleaseID: "release-2", CapabilityDigest: "profile-new"}); err != nil {
		t.Fatal(err)
	}
	roles.err = nil
	if err = auto.AdvanceEnrollment(t.Context(), collaborationrun.Enrollment{RootID: root.ID, CommandID: "freeze-1", AgentID: "role-child", ReleaseID: "release-1"}); err != nil || preparer.releaseReads == 0 {
		t.Fatalf("frozen recovery = %v reads=%d", err, preparer.releaseReads)
	}
	members, err := repo.ListParticipants(t.Context(), root.ID)
	if err != nil || len(members) != 1 || members[0].ReleaseID != "release-1" || members[0].ReleaseDigest != "digest-v1" || members[0].ProfileDigest != "release-default:digest-v1" {
		t.Fatalf("joined latest profile or release: %+v %v", members, err)
	}
}

func TestProfileBlockedEnrollmentIsRestorable(t *testing.T) {
	t.Parallel()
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
	service, err := collaborationrun.New(collaborationrun.Config{BudgetMode: collaborationrun.BudgetNone, Repository: repo, Authority: auth, Targets: auth, Checker: auth, ManagedRoles: ensureManaged{}, ProofMaxAge: time.Minute, LeaseTTL: time.Minute, Owner: "ensure-blocked"})
	if err != nil {
		t.Fatal(err)
	}
	root, err := service.OpenRoot(t.Context(), principals.principal, collaborationrun.OpenRootRequest{Proof: proof, ContractVersion: collaborationrun.ContractFusionBot, CoordinatorSessionID: "conv"})
	if err != nil {
		t.Fatal(err)
	}
	preparer := &ensurePreparer{lock: collaboration.AgentLock{AssetID: "role-child", ReleaseID: "release-1", ReleaseVersion: "1.0.0", ReleaseDigest: "digest-server", ManagedRole: &assetlibrary.ManagedRoleSpec{DefaultModel: &assetlibrary.ManagedModelRecommendation{GatewayID: "gateway", Model: "model"}}}}
	auto := &roleAutoRuntime{repo: repo, service: service, authority: auth, roles: preparer, resolveProfile: func(context.Context, identity.Principal, collaborationrun.ProfileQuery) (collaborationrun.ProfileResolution, error) {
		return collaborationrun.ProfileResolution{Status: "blocked"}, nil
	}}
	raw, err := auto.ensureLedMember(t.Context(), principals.principal, root, json.RawMessage(`{"agentId":"role-child","commandId":"blocked-1"}`))
	if err != nil || preparer.calls != 0 {
		t.Fatalf("blocked prepare ran: %s %v calls=%d", raw, err, preparer.calls)
	}
	stored, err := repo.GetEnrollment(t.Context(), root.ID, "blocked-1")
	if err != nil || stored.State != collaborationrun.EnrollmentBlocked || stored.Reason != "profile_blocked" || stored.ReleaseID != "release-1" {
		t.Fatalf("stored blocked enrollment = %+v %v", stored, err)
	}
	preparer.previous = preparer.lock
	preparer.lock.ReleaseID, preparer.lock.ReleaseDigest = "release-2", "digest-v2"
	again, err := auto.ensureLedMember(t.Context(), principals.principal, root, json.RawMessage(`{"agentId":"role-child","commandId":"blocked-1"}`))
	if err != nil || string(again) != string(raw) || preparer.releaseReads == 0 {
		t.Fatalf("blocked recovery used the latest release: %s %v reads=%d", again, err, preparer.releaseReads)
	}
}

type allowManagedCapabilities struct{}

func (allowManagedCapabilities) ValidateManagedRoleCapabilities(context.Context, identity.Principal, string, []assetlibrary.ManagedCapabilityReference) error {
	return nil
}

type allowManagedModel struct{}

func (allowManagedModel) ValidateManagedRoleModel(context.Context, identity.Principal, assetlibrary.ManagedModelRecommendation, string) error {
	return nil
}

type conversationAuthorizer struct{}

func (conversationAuthorizer) AuthorizeRoleAgentConversation(_ context.Context, principal identity.Principal, workspaceID, conversationID string) error {
	if principal.SubjectID == "owner" && workspaceID == "ws" && conversationID == "conv" {
		return nil
	}
	return collaboration.ErrForbidden
}

type listedSessionTarget struct {
	roles  *collaboration.Service
	target collaboration.ExecutionTarget
}

func (s listedSessionTarget) AutomaticTarget(ctx context.Context, principal identity.Principal, workspaceID, conversationID, sessionID string) (collaboration.Session, collaboration.ExecutionTarget, error) {
	state, err := s.roles.List(ctx, principal, workspaceID, conversationID)
	if err != nil {
		return collaboration.Session{}, collaboration.ExecutionTarget{}, err
	}
	for _, session := range state.Sessions {
		if session.ID == sessionID {
			return session, s.target, nil
		}
	}
	return collaboration.Session{}, collaboration.ExecutionTarget{}, collaboration.ErrNotFound
}

func TestEnsureLedMemberRecruitsManagedReleaseWithoutAgentBot(t *testing.T) {
	t.Parallel()
	t.Run("template inherits authorized conversation model", func(t *testing.T) { testRecruitManagedReleaseModel(t, false) })
	t.Run("agent model uses configured CLI", func(t *testing.T) { testRecruitManagedReleaseModel(t, true) })
}

func testRecruitManagedReleaseModel(t *testing.T, configuredModel bool) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repo, err := collaborationrun.NewPostgresRepository(pool)
	if err != nil || repo.Migrate(t.Context()) != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "owner", Status: identity.UserActive, WorkspaceIDs: []string{"ws"}}
	marketplace, err := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	if err = marketplace.SetAgentCapabilityValidator(allowManagedCapabilities{}); err != nil || marketplace.SetAgentModelRecommendationValidator(allowManagedModel{}) != nil {
		t.Fatal(err)
	}
	content := []byte(`{"agentKind":"fusion_managed_role","schemaVersion":"v1","name":"managed-reviewer","description":"Reviews a requested change.","version":"1.0.0","instructions":"Review the requested change."}`)
	expected := collaboration.ExecutionBinding{RuntimeID: "codex", GatewayID: "gateway-main", Model: "owner-main"}
	if configuredModel {
		content = []byte(strings.Replace(string(content), `"instructions":`, `"defaultModel":{"gatewayId":"agent-models","model":"reviewer"},"instructions":`, 1))
		expected = collaboration.ExecutionBinding{RuntimeID: "pi", GatewayID: "agent-models", Model: "reviewer"}
	}
	created, err := marketplace.Create(t.Context(), principal, assetlibrary.CreateRequest{WorkspaceID: "ws", Kind: assetlibrary.KindAgent, Name: "managed-reviewer", DisplayName: "Managed Reviewer", Content: content})
	if err != nil {
		t.Fatal(err)
	}
	published, err := marketplace.Publish(t.Context(), principal, assetlibrary.PublishRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.0.0", Notes: "initial", ExpectedRevision: created.Revision})
	if err != nil || len(published.Releases) != 1 {
		t.Fatalf("publish = %+v %v", published, err)
	}
	hub, err := collaboration.New(collaboration.Config{ResolveModelExecutionBinding: func(_ context.Context, _ identity.Principal, _ string, model assetlibrary.ManagedModelRecommendation) (collaboration.ExecutionBinding, error) {
		if model.GatewayID != "agent-models" || model.Model != "reviewer" {
			return collaboration.ExecutionBinding{}, collaboration.ErrInvalid
		}
		return expected, nil
	}, Repository: collaborationtest.NewMemoryRepository(), Marketplace: marketplace, Conversations: conversationAuthorizer{}, ManagedCapabilities: allowManagedCapabilities{}, ValidateExecutionBinding: func(_ context.Context, _ identity.Principal, workspaceID string, binding collaboration.ExecutionBinding) error {
		if workspaceID != "ws" || !binding.Equal(expected) {
			return collaboration.ErrForbidden
		}
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	auth, principals, _, chat, proof := autoAuthorityFixture()
	chat.detail.Conversation.AgentBotID = workspaceagent.FusionBotAgentID
	chat.detail.Conversation.RuntimeID = "codex"
	chat.detail.Turns[0].Model = workspaceagent.ModelLock{GatewayID: "gateway-main", LogicalModel: "owner-main"}
	auth.now = repo.Now
	auth.scopes = autoScope{collaboration.ConversationScope{OwnerUserID: "owner", WorkspaceID: "ws", ConversationID: "conv", Audience: collaboration.ConversationAudienceOwnerPrivate}}
	auth.roles = listedSessionTarget{roles: hub, target: collaboration.ExecutionTarget{Kind: collaboration.ExecutionTargetMachine, MachineID: "machine", OwnerID: "owner", Generation: 2}}
	service, err := collaborationrun.New(collaborationrun.Config{BudgetMode: collaborationrun.BudgetNone, Repository: repo, Authority: auth, Targets: auth, Checker: auth, ManagedRoles: ensureManaged{}, ProofMaxAge: time.Minute, LeaseTTL: time.Minute, Owner: "ensure-botless"})
	if err != nil {
		t.Fatal(err)
	}
	root, err := service.OpenRoot(t.Context(), principals.principal, collaborationrun.OpenRootRequest{Proof: proof, ContractVersion: collaborationrun.ContractFusionBot, CoordinatorSessionID: "conv"})
	if err != nil {
		t.Fatal(err)
	}
	auto := &roleAutoRuntime{repo: repo, service: service, authority: auth, roles: hub, conversations: chat}
	raw, err := auto.ensureLedMember(t.Context(), principal, root, json.RawMessage(`{"agentId":"`+created.ID+`","releaseVersion":"1.0.0"}`))
	if err != nil {
		t.Fatal(err)
	}
	var joined map[string]string
	if json.Unmarshal(raw, &joined) != nil || joined["state"] != collaborationrun.EnrollmentJoined || joined["releaseId"] != published.Releases[0].ID {
		t.Fatalf("botless recruit = %s", raw)
	}
	state, err := hub.List(t.Context(), principal, "ws", "conv")
	if err != nil || len(state.Sessions) != 1 || state.Sessions[0].ExecutionBinding == nil || !state.Sessions[0].ExecutionBinding.Equal(expected) {
		t.Fatalf("Agent binding selection: %+v %v", state.Sessions, err)
	}
	next := []byte(`{"agentKind":"fusion_managed_role","schemaVersion":"v1","name":"managed-reviewer","description":"Reviews a requested change.","version":"1.1.0","instructions":"Review the newer change."}`)
	draft, err := marketplace.SaveDraft(t.Context(), principal, assetlibrary.SaveDraftRequest{AssetID: published.ID, Scope: assetlibrary.ScopeWorkspace, Content: next, ExpectedRevision: published.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = marketplace.Publish(t.Context(), principal, assetlibrary.PublishRequest{AssetID: draft.ID, Scope: assetlibrary.ScopeWorkspace, Version: "1.1.0", Notes: "next", ExpectedRevision: draft.Revision}); err != nil {
		t.Fatal(err)
	}
	if err = auto.AdvanceEnrollment(t.Context(), collaborationrun.Enrollment{RootID: root.ID, CommandID: joined["commandId"], AgentID: created.ID, ReleaseID: published.Releases[0].ID}); err != nil {
		t.Fatal(err)
	}
	members, err := repo.ListParticipants(t.Context(), root.ID)
	if err != nil || len(members) != 1 || members[0].ReleaseID != published.Releases[0].ID || members[0].ReleaseVersion != "1.0.0" {
		t.Fatalf("recovery switched release: %+v %v", members, err)
	}
	state, err = hub.List(t.Context(), principal, "ws", "conv")
	if err != nil || len(state.Sessions) != 1 || state.Sessions[0].Agent.ReleaseVersion != "1.0.0" {
		t.Fatalf("recovery created another session: %+v %v", state.Sessions, err)
	}
}

func TestMissingOrRevokedConnectorEnrollmentStaysBlocked(t *testing.T) {
	t.Parallel()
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
	service, err := collaborationrun.New(collaborationrun.Config{BudgetMode: collaborationrun.BudgetNone, Repository: repo, Authority: auth, Targets: auth, Checker: auth, ManagedRoles: ensureManaged{}, ProofMaxAge: time.Minute, LeaseTTL: time.Minute, Owner: "ensure-connector"})
	if err != nil {
		t.Fatal(err)
	}
	root, err := service.OpenRoot(t.Context(), principals.principal, collaborationrun.OpenRootRequest{Proof: proof, ContractVersion: collaborationrun.ContractFusionBot, CoordinatorSessionID: "conv"})
	if err != nil {
		t.Fatal(err)
	}
	ref := collaborationrun.CapabilityRef{Kind: "mcp", Name: "review", Version: "1.0.0", Digest: "sha256:" + strings.Repeat("c", 64)}
	digest := collaboration.CapabilitySnapshotDigest([]assetlibrary.ManagedCapabilityReference{{Kind: ref.Kind, Name: ref.Name, Version: ref.Version, Digest: ref.Digest}})
	profile := collaborationrun.ProfileResolution{Status: "ready", Profile: collaborationrun.RoleUseProfile{OwnerUserID: "owner", WorkspaceID: "ws", AgentID: "role-child", ReleaseID: "release-1", CapabilityDigest: digest, CapabilityRefs: []collaborationrun.CapabilityRef{ref}, ConnectionRef: "conn-carol"}}
	allowErr := errors.New("connection response lost")
	allowCalls := 0
	preparer := &ensurePreparer{lock: collaboration.AgentLock{AssetID: "role-child", ReleaseID: "release-1", ReleaseVersion: "1.0.0", ReleaseDigest: "digest-server", ManagedRole: &assetlibrary.ManagedRoleSpec{DefaultModel: &assetlibrary.ManagedModelRecommendation{GatewayID: "gateway", Model: "model"}, CapabilityRefs: []assetlibrary.ManagedCapabilityReference{{Kind: ref.Kind, Name: ref.Name, Version: ref.Version, Digest: ref.Digest}}}}}
	auto := &roleAutoRuntime{repo: repo, service: service, authority: auth, roles: preparer, resolveProfile: func(context.Context, identity.Principal, collaborationrun.ProfileQuery) (collaborationrun.ProfileResolution, error) {
		return profile, nil
	}, control: roleAutoExecution{connectors: &capabilityConnectors{allow: func(context.Context, identity.Principal, string, string) (bool, error) {
		allowCalls++
		if allowCalls == 1 {
			return false, allowErr
		}
		return false, nil
	}}}}
	if _, err = auto.ensureLedMember(t.Context(), principals.principal, root, json.RawMessage(`{"agentId":"role-child","commandId":"connector-1"}`)); !errors.Is(err, allowErr) || preparer.calls != 0 {
		t.Fatalf("lost authorization became ready: %v calls=%d", err, preparer.calls)
	}
	if _, err = repo.GetEnrollment(t.Context(), root.ID, "connector-1"); !errors.Is(err, collaborationrun.ErrNotFound) {
		t.Fatalf("response loss persisted an enrollment: %v", err)
	}
	raw, err := auto.ensureLedMember(t.Context(), principals.principal, root, json.RawMessage(`{"agentId":"role-child","commandId":"connector-1"}`))
	if err != nil || preparer.calls != 0 {
		t.Fatalf("revoked connector prepared a member: %s %v calls=%d", raw, err, preparer.calls)
	}
	stored, err := repo.GetEnrollment(t.Context(), root.ID, "connector-1")
	if err != nil || stored.State != collaborationrun.EnrollmentBlocked || stored.Reason != "connector_unauthorized" {
		t.Fatalf("revoked enrollment = %+v %v", stored, err)
	}
	profile.Profile.ConnectionRef = ""
	missing, err := auto.ensureLedMember(t.Context(), principals.principal, root, json.RawMessage(`{"agentId":"role-child","commandId":"connector-missing"}`))
	if err != nil || preparer.calls != 0 || allowCalls != 2 {
		t.Fatalf("missing connection was treated as ready: %s %v calls=%d allow=%d", missing, err, preparer.calls, allowCalls)
	}
	missingStored, err := repo.GetEnrollment(t.Context(), root.ID, "connector-missing")
	if err != nil || missingStored.State != collaborationrun.EnrollmentBlocked || missingStored.Reason != "connector_unauthorized" {
		t.Fatalf("missing connection enrollment = %+v %v", missingStored, err)
	}
	again, err := auto.ensureLedMember(t.Context(), principals.principal, root, json.RawMessage(`{"agentId":"role-child","commandId":"connector-1"}`))
	if err != nil || string(again) != string(raw) || preparer.calls != 0 {
		t.Fatalf("blocked recovery became ready: %s %v calls=%d", again, err, preparer.calls)
	}
}

func TestSearchLedNilBridgeDoesNotPanic(t *testing.T) {
	t.Parallel()
	_, err := (webLedBridge{}).SearchLed(t.Context(), identity.Principal{SubjectID: "owner"}, "ws", "conv", "review")
	if !errors.Is(err, collaborationrun.ErrInvalid) {
		t.Fatal(err)
	}
}
