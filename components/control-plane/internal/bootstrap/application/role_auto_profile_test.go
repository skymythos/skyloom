package application

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	roleimhttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/roleim"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestConfiguredProfileReachesOwnerRunnerWithoutRewritingFrozenContext(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repo, err := collaborationrun.NewPostgresRepository(pool)
	if err != nil || repo.Migrate(t.Context()) != nil {
		t.Fatal(err)
	}
	catalog, goRef, javaRef := profileRunnerSkillCatalog(t)
	reviewRef := publishedCapability("mcp", "review", "c")
	lock := collaboration.AgentLock{
		AssetID: "agent-dev", ReleaseID: "release-1", ReleaseVersion: "1.0.0", ReleaseDigest: "digest-server", WorkspaceID: "ws",
		ManagedRole: &assetlibrary.ManagedRoleSpec{DefaultModel: &assetlibrary.ManagedModelRecommendation{GatewayID: "gateway", Model: "model"}, CapabilityRefs: []assetlibrary.ManagedCapabilityReference{goRef, javaRef, reviewRef}},
	}
	alice := profilePrincipal("alice")
	alice.Organizations = append([]identity.Organization{{ID: "other-org", Status: identity.OrganizationActive}}, alice.Organizations...)
	carol := profilePrincipal("carol")
	chat := profileChat{details: map[string]workspaceagent.ConversationDetail{
		"conv-alice":      profileConversation("alice", "conv-alice", "turn-alice"),
		"conv-alice-next": profileConversation("alice", "conv-alice-next", "turn-alice-next"),
		"conv-carol":      profileConversation("carol", "conv-carol", "turn-carol"),
	}}
	auth := roleAutoAuthority{
		principals: profilePrincipals{byID: map[string]identity.Principal{"alice": alice, "carol": carol}},
		users:      &autoUsers{user: identity.User{Status: identity.UserActive}},
		chat:       chat,
		roles:      ownerTarget{lock: lock},
		scopes:     ownerScope{},
		now:        repo.Now,
	}
	service, err := collaborationrun.New(collaborationrun.Config{BudgetMode: collaborationrun.BudgetNone, Repository: repo, Authority: auth, Targets: auth, Checker: auth, ManagedRoles: ensureManaged{}, ProofMaxAge: time.Minute, LeaseTTL: time.Minute, Owner: "profile-config"})
	if err != nil {
		t.Fatal(err)
	}
	preparer := &ensurePreparer{lock: lock, session: collaboration.Session{ID: "unused", Agent: lock}}
	connectors := profileOAuthConnectors(t, carol)
	auto := &roleAutoRuntime{repo: repo, service: service, authority: auth, roles: profilePreparer{ensurePreparer: preparer}, control: roleAutoExecution{connectors: &capabilityConnectors{
		selected: connectors.SelectedAuthorization,
		allow: func(ctx context.Context, p identity.Principal, ws, ref string) (bool, error) {
			_, err := connectors.SelectedAuthorization(ctx, p, ws, ref)
			if err == customconnector.ErrNotFound || err == customconnector.ErrAuthorization {
				return false, nil
			}
			return err == nil, err
		},
	}}}
	handler := roleimhttp.NewLedCommands(auto)

	if status, _ := postProfile(t, handler, alice, `{"workspaceId":"ws","agentId":"agent-dev","releaseId":"release-1","expectedRevision":0,"selections":[{"kind":"skill","name":"go","digest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}]}`); status != http.StatusBadRequest {
		t.Fatalf("selection digest status = %d", status)
	}
	if status, _ := postProfile(t, handler, alice, `{"workspaceId":"ws","agentId":"agent-dev","releaseId":"release-1","expectedRevision":0,"capabilityDigest":"trusted","selections":[{"kind":"skill","name":"go"}]}`); status != http.StatusBadRequest {
		t.Fatalf("capability digest status = %d", status)
	}
	if status, _ := postProfile(t, handler, alice, `{"workspaceId":"ws","agentId":"agent-dev","releaseId":"release-1","expectedRevision":0,"ownerUserId":"carol","selections":[{"kind":"skill","name":"go"}]}`); status != http.StatusBadRequest {
		t.Fatalf("owner claim status = %d", status)
	}
	if status, _ := postProfile(t, handler, alice, `{"workspaceId":"ws","agentId":"agent-dev","releaseId":"release-1","expectedRevision":0,"secret":"carol-token-value","selections":[{"kind":"skill","name":"go"}]}`); status != http.StatusBadRequest {
		t.Fatalf("secret claim status = %d", status)
	}
	if status, _ := postProfile(t, handler, alice, `{"workspaceId":"ws","agentId":"agent-dev","releaseId":"missing","expectedRevision":0,"selections":[{"kind":"skill","name":"go"}]}`); status != http.StatusForbidden {
		t.Fatalf("missing release status = %d", status)
	}
	if status, _ := postProfile(t, handler, alice, `{"workspaceId":"ws","agentId":"agent-dev","releaseId":"release-1","expectedRevision":0,"selections":[{"kind":"skill","name":"rust"}]}`); status != http.StatusForbidden {
		t.Fatalf("unpublished skill status = %d", status)
	}
	if status, _ := postProfile(t, handler, alice, `{"workspaceId":"ws","agentId":"agent-dev","releaseId":"release-1","expectedRevision":0,"connectionRef":"conn-alice","selections":[{"kind":"skill","name":"go"}]}`); status != http.StatusBadRequest {
		t.Fatalf("skill connection status = %d", status)
	}
	if count := profileRowCount(t, pool, ""); count != 0 {
		t.Fatalf("rejected commands wrote profiles: %d", count)
	}

	aliceSaved := saveProfile(t, handler, alice, `{"workspaceId":"ws","agentId":"agent-dev","releaseId":"release-1","expectedRevision":0,"selections":[{"kind":"skill","name":"go"}]}`)
	carolSaved := saveProfile(t, handler, carol, `{"workspaceId":"ws","agentId":"agent-dev","releaseId":"release-1","expectedRevision":0,"connectionRef":"conn-carol","selections":[{"kind":"mcp","name":"review"}]}`)
	if aliceSaved.Revision != 1 || carolSaved.Revision != 1 || aliceSaved.ReleaseDigest != "digest-server" || carolSaved.ReleaseDigest != "digest-server" || aliceSaved.CapabilityDigest == carolSaved.CapabilityDigest || aliceSaved.Selections[0].Digest != goRef.Digest || carolSaved.Selections[0].Digest != reviewRef.Digest || aliceSaved.ConnectionRef != "" || carolSaved.ConnectionRef != "conn-carol" {
		t.Fatalf("saved profiles = %+v %+v", aliceSaved, carolSaved)
	}
	if status, _ := postProfile(t, handler, alice, `{"workspaceId":"ws","agentId":"agent-dev","releaseId":"release-1","expectedRevision":0,"selections":[{"kind":"skill","name":"go"}]}`); status != http.StatusConflict {
		t.Fatalf("stale revision status = %d", status)
	}
	aliceResolved, err := service.ResolveRoleProfile(t.Context(), alice, collaborationrun.ProfileQuery{OwnerUserID: alice.SubjectID, WorkspaceID: "ws", AgentID: "agent-dev"})
	if err != nil || aliceResolved.Profile.Revision != 1 || aliceResolved.Profile.CapabilityDigest != aliceSaved.CapabilityDigest || aliceResolved.Profile.OwnerUserID != "alice" {
		t.Fatalf("alice resolve = %+v %v", aliceResolved, err)
	}
	carolResolved, err := service.ResolveRoleProfile(t.Context(), carol, collaborationrun.ProfileQuery{OwnerUserID: carol.SubjectID, WorkspaceID: "ws", AgentID: "agent-dev"})
	if err != nil || carolResolved.Profile.CapabilityRefs[0].Name != "review" || carolResolved.Profile.OwnerUserID != "carol" {
		t.Fatalf("carol resolve = %+v %v", carolResolved, err)
	}

	aliceRoot := openProfileRoot(t, service, alice, "conv-alice", "turn-alice")
	carolRoot := openProfileRoot(t, service, carol, "conv-carol", "turn-carol")
	aliceJoined := ensureProfile(t, auto, alice, aliceRoot, "ensure-alice")
	carolJoined := ensureProfile(t, auto, carol, carolRoot, "ensure-carol")
	if aliceJoined["state"] != collaborationrun.EnrollmentJoined || carolJoined["state"] != collaborationrun.EnrollmentJoined || preparer.calls != 2 {
		t.Fatalf("joined = %+v %+v calls=%d", aliceJoined, carolJoined, preparer.calls)
	}
	if profileDigest(t, pool, aliceRoot.ID, "ensure-alice") != aliceSaved.ProfileDigest || releaseDigest(t, pool, aliceRoot.ID, "ensure-alice") != "digest-server" {
		t.Fatal("alice enrollment did not freeze the configured profile and published release")
	}
	if profileDigest(t, pool, carolRoot.ID, "ensure-carol") != carolSaved.ProfileDigest {
		t.Fatal("carol enrollment used alice's profile")
	}

	execution := roleAutoExecution{repo: repo, roles: preparer, connectors: auto.control.connectors}
	aliceAllowance := freezeProfile(t, execution, alice, aliceRoot, aliceJoined["sessionId"])
	carolAllowance := freezeProfile(t, execution, carol, carolRoot, carolJoined["sessionId"])
	if aliceAllowance.Refs[0].Name != "go" || carolAllowance.Refs[0].Name != "review" || aliceAllowance.ConnectorAuthorized || !carolAllowance.ConnectorAuthorized || carolAllowance.ConnectionRef != "conn-carol" {
		t.Fatalf("frozen allowances = %+v %+v", aliceAllowance, carolAllowance)
	}
	const carolToken = "carol-token-value"
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	now := time.Date(2026, 10, 2, 6, 0, 0, 0, time.UTC)
	broker := &loseExchangeBroker{MemorySecretLeaseBroker: sandbox.NewMemorySecretLeaseBroker(func() time.Time { return now }), lost: 1}
	lease := ownerConnectorLease{resolve: connectors.ResolveSelected, broker: broker}
	aliceWire := materializeOwnerCapability(t, "alice", aliceAllowance, lease, "ws")
	if _, err = materializeOwnerCapabilityResult(t, "carol", carolAllowance, lease, "ws"); err == nil {
		t.Fatal("lost connector response was prepared")
	}
	carolWire := materializeOwnerCapability(t, "carol", carolAllowance, lease, "ws")
	if len(aliceWire.Capabilities.Skills) != 1 || aliceWire.Capabilities.Skills[0].SkillName != "go" || len(aliceWire.MCPSecrets) != 0 || carolWire.MCPSecrets["review"]["JIRA_TOKEN"] != carolToken || carolWire.Capabilities.RemoteMCP[0].ID != "review" {
		t.Fatalf("runner preparation = %#v %#v", aliceWire.Capabilities, carolWire.MCPSecrets)
	}

	aliceActual, err := materializeOwnerCapabilityFrom(t, "alice", aliceAllowance, lease, "ws", catalog)
	if err != nil {
		t.Fatal(err)
	}
	carolActual, err := materializeOwnerCapabilityFrom(t, "carol", carolAllowance, lease, "ws", catalog)
	if err != nil {
		t.Fatal(err)
	}
	assertConfiguredProfilesInRunner(t, aliceActual, carolActual)
	javaSaved := saveProfile(t, handler, alice, `{"workspaceId":"ws","agentId":"agent-dev","releaseId":"release-1","expectedRevision":1,"selections":[{"kind":"skill","name":"java"}]}`)
	if javaSaved.Revision != 2 || javaSaved.CapabilityDigest == aliceSaved.CapabilityDigest || javaSaved.Selections[0].Name != "java" {
		t.Fatalf("edited profile = %+v", javaSaved)
	}
	var storedDigest string
	var storedRefs string
	if err = pool.QueryRow(t.Context(), `SELECT capability_digest, capability_refs::text FROM role_use_profiles WHERE owner_user_id='alice' AND revision=1`).Scan(&storedDigest, &storedRefs); err != nil || storedDigest != aliceSaved.CapabilityDigest || !strings.Contains(storedRefs, `"name": "go"`) && !strings.Contains(storedRefs, `"name":"go"`) {
		t.Fatalf("revision 1 changed = %s %s %v", storedDigest, storedRefs, err)
	}
	if profileDigest(t, pool, aliceRoot.ID, "ensure-alice") != aliceSaved.ProfileDigest {
		t.Fatal("profile edit rewrote the frozen enrollment")
	}
	members, err := repo.ListParticipants(t.Context(), aliceRoot.ID)
	if err != nil || len(members) != 1 || members[0].ProfileDigest != aliceSaved.ProfileDigest || members[0].ReleaseDigest != "digest-server" {
		t.Fatalf("participant changed = %+v %v", members, err)
	}
	refrozen := freezeProfile(t, execution, alice, aliceRoot, aliceJoined["sessionId"])
	if refrozen.Refs[0].Name != "go" || refrozen.SnapshotDigest != aliceAllowance.SnapshotDigest || aliceWire.Capabilities.Skills[0].SkillName != "go" {
		t.Fatal("frozen runner context followed the edited profile")
	}
	nextRoot := openProfileRoot(t, service, alice, "conv-alice-next", "turn-alice-next")
	nextJoined := ensureProfile(t, auto, alice, nextRoot, "ensure-alice-next")
	if profileDigest(t, pool, nextRoot.ID, "ensure-alice-next") != javaSaved.ProfileDigest || nextJoined["state"] != collaborationrun.EnrollmentJoined {
		t.Fatalf("new work did not resolve the edited profile: %+v", nextJoined)
	}
	nextAllowance := freezeProfile(t, execution, alice, nextRoot, nextJoined["sessionId"])
	nextWire := materializeOwnerCapability(t, "alice", nextAllowance, lease, "ws")
	if nextAllowance.Refs[0].Name != "java" || nextWire.Capabilities.Skills[0].SkillName != "java" || nextWire.MCPSecrets["review"]["JIRA_TOKEN"] != "" {
		t.Fatal("new work did not prepare the edited skill")
	}
	// HTTP GET 供写响应丢失后的 CAS 恢复，组织来自目标 Workspace 而不是第一个组织。
	request := httptest.NewRequest(http.MethodGet, "/api/v1/role-im/profiles?workspaceId=ws&agentId=agent-dev", nil)
	request = request.WithContext(identity.WithPrincipal(request.Context(), alice))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	var envelope struct {
		Data roleimhttp.RoleProfileResult `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil || response.Code != http.StatusOK || envelope.Data.Revision != 2 || envelope.Data.ProfileDigest != javaSaved.ProfileDigest {
		t.Fatalf("read profile: status=%d body=%s err=%v", response.Code, response.Body, err)
	}
	var org string
	if err := pool.QueryRow(t.Context(), `SELECT organization_id FROM role_use_profiles WHERE owner_user_id='alice' AND revision=1`).Scan(&org); err != nil || org != "org-1" {
		t.Fatalf("workspace organization: %s %v", org, err)
	}
	nextCarol := saveProfile(t, handler, carol, `{"workspaceId":"ws","agentId":"agent-dev","releaseId":"release-1","expectedRevision":1,"connectionRef":"conn-carol-next","selections":[{"kind":"mcp","name":"review"}]}`)
	if nextCarol.CapabilityDigest != carolSaved.CapabilityDigest || nextCarol.ProfileDigest == carolSaved.ProfileDigest {
		t.Fatal("changing only the connection did not change the frozen profile identity")
	}
	frozenCarol := freezeProfile(t, execution, carol, carolRoot, carolJoined["sessionId"])
	if frozenCarol.ConnectionRef != "conn-carol" || frozenCarol.ConnectionRevision != 1 {
		t.Fatalf("connection edit rewrote frozen work: %+v", frozenCarol)
	}
	revoked, err := connectors.Revoke(t.Context(), carol, "ws", "conn-carol", 1)
	if err != nil || revoked.Configured {
		t.Fatalf("revoke: %+v %v", revoked, err)
	}
	if _, _, _, err := execution.freezeOwnerProfile(t.Context(), carol, collaborationrun.DispatchExecution{Root: carolRoot, Delegation: collaborationrun.Delegation{TargetSessionID: carolJoined["sessionId"]}}); err == nil {
		t.Fatal("revoked frozen connection was authorized")
	}
	var stored string
	if err = pool.QueryRow(t.Context(), `SELECT coalesce(string_agg(capability_refs::text || capability_digest || connection_ref, ''), '') FROM role_use_profiles`).Scan(&stored); err != nil || strings.Contains(stored, carolToken) || strings.Contains(logs.String(), carolToken) {
		t.Fatal("profile table or log stored the connector secret")
	}
}

type profilePreparer struct{ *ensurePreparer }

func (p profilePreparer) PrepareDirectMember(_ context.Context, principal identity.Principal, _ collaboration.DirectDispatchRequest, _ *collaboration.ExecutionBinding) (collaboration.Session, error) {
	p.calls++
	return collaboration.Session{ID: "session-" + principal.SubjectID, Agent: p.lock}, nil
}

type profilePrincipals struct {
	byID map[string]identity.Principal
}

func (p profilePrincipals) ResolveActivePrincipal(_ context.Context, id string) (identity.Principal, error) {
	principal, ok := p.byID[id]
	if !ok {
		return identity.Principal{}, identity.ErrNotFound
	}
	return principal, nil
}

func (profilePrincipals) WorkspaceOrganization(context.Context, string) (string, error) {
	return "org-1", nil
}

type profileChat struct {
	details map[string]workspaceagent.ConversationDetail
}

func (c profileChat) GetConversation(_ context.Context, _ identity.Principal, _, conversationID string) (workspaceagent.ConversationDetail, error) {
	detail, ok := c.details[conversationID]
	if !ok {
		return workspaceagent.ConversationDetail{}, workspaceagent.ErrNotFound
	}
	return detail, nil
}

type ownerScope struct{}

func (ownerScope) ResolveConversationScope(_ context.Context, principal identity.Principal, workspaceID, conversationID string) (collaboration.ConversationScope, error) {
	return collaboration.ConversationScope{OwnerUserID: principal.SubjectID, WorkspaceID: workspaceID, ConversationID: conversationID, Audience: collaboration.ConversationAudienceOwnerPrivate}, nil
}

type ownerTarget struct{ lock collaboration.AgentLock }

func (o ownerTarget) AutomaticTarget(_ context.Context, principal identity.Principal, _, _, sessionID string) (collaboration.Session, collaboration.ExecutionTarget, error) {
	want := "session-" + principal.SubjectID
	if sessionID != "" && sessionID != want {
		return collaboration.Session{}, collaboration.ExecutionTarget{}, collaboration.ErrNotFound
	}
	return collaboration.Session{ID: want, Agent: o.lock}, collaboration.ExecutionTarget{Kind: collaboration.ExecutionTargetMachine, MachineID: "machine-" + principal.SubjectID, OwnerID: principal.SubjectID, Generation: 2}, nil
}

func profilePrincipal(id string) identity.Principal {
	return identity.Principal{SubjectID: id, Status: identity.UserActive, WorkspaceIDs: []string{"ws"}, Organizations: []identity.Organization{{ID: "org-1", Status: identity.OrganizationActive}}}
}

func publishedCapability(kind, name, fill string) assetlibrary.ManagedCapabilityReference {
	optional := false
	return assetlibrary.ManagedCapabilityReference{Required: &optional, Kind: kind, Name: name, Version: "1.0.0", Digest: "sha256:" + strings.Repeat(fill, 64)}
}

func profileConversation(owner, conversationID, turnID string) workspaceagent.ConversationDetail {
	return workspaceagent.ConversationDetail{
		Conversation: workspaceagent.Conversation{ID: conversationID, UserID: owner, WorkspaceID: "ws", Type: workspaceagent.ConversationTypeAgentSession, AgentBotID: workspaceagent.FusionBotAgentID},
		Turns:        []workspaceagent.Turn{{ID: turnID, UserID: owner, WorkspaceID: "ws", ConversationID: conversationID, MessageID: "message-" + turnID, Status: workspaceagent.TurnRunning}},
		Messages:     []workspaceagent.Message{{ID: "message-" + turnID, TurnID: turnID, ConversationID: conversationID, Role: "user", Text: "继续"}},
	}
}

func postProfile(t *testing.T, handler http.Handler, principal identity.Principal, body string) (int, roleimhttp.RoleProfileResult) {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/role-im/profiles", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request = request.WithContext(identity.WithPrincipal(request.Context(), principal))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	var envelope struct {
		Data roleimhttp.RoleProfileResult `json:"data"`
	}
	raw, _ := io.ReadAll(recorder.Result().Body)
	_ = json.Unmarshal(raw, &envelope)
	return recorder.Code, envelope.Data
}

func saveProfile(t *testing.T, handler http.Handler, principal identity.Principal, body string) roleimhttp.RoleProfileResult {
	t.Helper()
	status, result := postProfile(t, handler, principal, body)
	if status != http.StatusOK || result.Revision == 0 || result.CapabilityDigest == "" || result.ReleaseDigest == "" {
		t.Fatalf("profile command = %d %+v", status, result)
	}
	return result
}

func openProfileRoot(t *testing.T, service *collaborationrun.Service, principal identity.Principal, conversationID, turnID string) collaborationrun.Root {
	t.Helper()
	root, err := service.OpenRoot(t.Context(), principal, collaborationrun.OpenRootRequest{
		Proof:                collaborationrun.RootProofRequest{Source: collaborationrun.SourceWebTurn, WorkspaceID: "ws", ConversationID: conversationID, TurnID: turnID},
		ContractVersion:      collaborationrun.ContractFusionBot,
		CoordinatorSessionID: conversationID,
	})
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func ensureProfile(t *testing.T, auto *roleAutoRuntime, principal identity.Principal, root collaborationrun.Root, commandID string) map[string]string {
	t.Helper()
	raw, err := auto.ensureLedMember(t.Context(), principal, root, json.RawMessage(`{"agentId":"agent-dev","commandId":"`+commandID+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	var joined map[string]string
	if json.Unmarshal(raw, &joined) != nil {
		t.Fatalf("enrollment = %s", raw)
	}
	return joined
}

func freezeProfile(t *testing.T, execution roleAutoExecution, principal identity.Principal, root collaborationrun.Root, sessionID string) *collaboration.CapabilityAllowance {
	t.Helper()
	_, _, allowance, err := execution.freezeOwnerProfile(t.Context(), principal, collaborationrun.DispatchExecution{Root: root, Delegation: collaborationrun.Delegation{TargetSessionID: sessionID}})
	if err != nil || allowance == nil || len(allowance.Refs) != 1 {
		t.Fatalf("allowance = %+v %v", allowance, err)
	}
	return allowance
}

func profileDigest(t *testing.T, pool *pgxpool.Pool, rootID, commandID string) string {
	t.Helper()
	var digest string
	if err := pool.QueryRow(t.Context(), `SELECT profile_digest FROM collaboration_enrollment_intents WHERE root_id=$1 AND command_id=$2`, rootID, commandID).Scan(&digest); err != nil {
		t.Fatal(err)
	}
	return digest
}

func releaseDigest(t *testing.T, pool *pgxpool.Pool, rootID, commandID string) string {
	t.Helper()
	var digest string
	if err := pool.QueryRow(t.Context(), `SELECT release_digest FROM collaboration_enrollment_intents WHERE root_id=$1 AND command_id=$2`, rootID, commandID).Scan(&digest); err != nil {
		t.Fatal(err)
	}
	return digest
}

func profileRowCount(t *testing.T, pool *pgxpool.Pool, owner string) int {
	t.Helper()
	var count int
	var err error
	if owner == "" {
		err = pool.QueryRow(t.Context(), `SELECT count(*) FROM role_use_profiles`).Scan(&count)
	} else {
		err = pool.QueryRow(t.Context(), `SELECT count(*) FROM role_use_profiles WHERE owner_user_id=$1`, owner).Scan(&count)
	}
	if err != nil {
		t.Fatal(err)
	}
	return count
}

func TestProfileSelectionPreservesPublishedRequiredCapabilities(t *testing.T) {
	t.Parallel()
	base := publishedCapability("skill", "base", "a")
	base.Required = nil
	optional := publishedCapability("skill", "optional", "b")
	lock := collaboration.AgentLock{ManagedRole: &assetlibrary.ManagedRoleSpec{DefaultModel: &assetlibrary.ManagedModelRecommendation{GatewayID: "gateway", Model: "model"}, CapabilityRefs: []assetlibrary.ManagedCapabilityReference{base, optional}}}
	refs, err := selectPublishedCapabilities(lock, []roleimhttp.RoleProfileSelection{{Kind: "skill", Name: "optional"}})
	if err != nil || len(refs) != 2 || refs[1].Name != "base" {
		t.Fatalf("required base removed: %+v %v", refs, err)
	}
}
