package application

import (
	"context"
	"errors"
	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
	"strings"
	"testing"
	"time"
)

type employeeAssetsFixture struct{ asset assetlibrary.Asset }

func (a employeeAssetsFixture) Get(context.Context, identity.Principal, string) (assetlibrary.Asset, error) {
	return a.asset, nil
}

type employeeRolesFixture struct {
	lock        collaboration.AgentLock
	denied      bool
	unavailable bool
}

func (a *employeeRolesFixture) PublishedManagedRelease(context.Context, identity.Principal, string, string, string) (collaboration.AgentLock, error) {
	if a.unavailable {
		return collaboration.AgentLock{}, collaboration.ErrAgentUnavailable
	}
	if a.denied {
		return collaboration.AgentLock{}, collaboration.ErrForbidden
	}
	return a.lock, nil
}
func TestEmployeeTemplateCopiesCurrentDefinition(t *testing.T) {
	t.Parallel()
	role := &assetlibrary.ManagedRoleSpec{DisplayName: "检查员", Description: "检查发布", Instructions: "检查产物", CapabilityRefs: []assetlibrary.ManagedCapabilityReference{}}
	roles := &employeeRolesFixture{lock: collaboration.AgentLock{AssetID: "template", ReleaseID: "published", ManagedRole: role, DisplayName: "检查员"}}
	assets := employeeAssetsFixture{asset: assetlibrary.Asset{ID: "template", Kind: assetlibrary.KindAgent, Status: assetlibrary.StatusActive, LatestVersion: "1.0.0", Releases: []assetlibrary.Release{{ID: "published", Version: "1.0.0"}}}}
	config, err := (employeeRoleResolver{assets: assets, roles: roles}).ResolveTemplate(t.Context(), identity.Principal{SubjectID: "owner", WorkspaceIDs: []string{"ws"}}, "template", employee.ExecutionScope{WorkspaceID: "ws"})
	if err != nil || config.Configuration.Instructions != "检查产物" {
		t.Fatalf("template: %#v %v", config, err)
	}
	role.Instructions = "template changed"
	if config.Configuration.Instructions != "检查产物" {
		t.Fatal("template edit changed copied employee")
	}
	roles.denied = true
	if _, err := (employeeRoleResolver{assets: assets, roles: roles}).ResolveTemplate(t.Context(), identity.Principal{SubjectID: "owner"}, "template", employee.ExecutionScope{WorkspaceID: "ws"}); !errors.Is(err, employee.ErrForbidden) {
		t.Fatalf("revoked template: %v", err)
	}
}

type employeeWorkFixture struct {
	root     collaborationrun.Root
	delivery collaborationrun.DeliveryJudgment
}

func (f employeeWorkFixture) GetRoot(context.Context, string) (collaborationrun.Root, error) {
	return f.root, nil
}
func (f employeeWorkFixture) CurrentDelivery(context.Context, string) (collaborationrun.DeliveryJudgment, error) {
	return f.delivery, nil
}
func TestEmployeeSourcesOnlyRealWorkAndDeliveryReceipt(t *testing.T) {
	t.Parallel()
	p := identity.Principal{SubjectID: "owner", Status: identity.UserActive, WorkspaceIDs: []string{"ws"}}
	chat := &learningChatFake{detail: workspaceagent.ConversationDetail{Conversation: workspaceagent.Conversation{ID: "c", UserID: "owner", WorkspaceID: "ws", Type: workspaceagent.ConversationTypeAgentSession}, Turns: []workspaceagent.Turn{{ID: "t", Status: workspaceagent.TurnFailed, FailureCode: "test_failed", FailureMessage: "检查失败"}}}}
	source := employeelearning.Source{WorkspaceID: "ws", ConversationID: "c", TurnID: "t"}
	resolver := employeeLearningSources{chat: chat}
	unknown, err := resolver.Resolve(t.Context(), p, source)
	if err != nil || unknown.WorkID != "" || unknown.WorkAssociation != "unresolved" || unknown.TestsExecuted || !strings.Contains(unknown.Text, "test_failed") {
		t.Fatalf("unlinked work fabricated %+v %v", unknown, err)
	}
	chat.detail.Turns[0].Status = workspaceagent.TurnSucceeded
	chat.detail.Turns[0].WorkRootID = "work"
	resolver.runs = employeeWorkFixture{root: collaborationrun.Root{ID: "work", OwnerUserID: "owner", WorkspaceID: "ws", ConversationID: "c", RequirementRevision: 3}, delivery: collaborationrun.DeliveryJudgment{RootID: "work", RequirementRevision: 3, Tested: true, ArtifactDigest: "artifact", ReviewReceiptID: "review"}}
	proved, err := resolver.Resolve(t.Context(), p, source)
	if err != nil || proved.WorkID != "work" || !proved.TestsExecuted {
		t.Fatalf("real receipt not applied %+v %v", proved, err)
	}
	stale := resolver.runs.(employeeWorkFixture)
	stale.delivery.RequirementRevision = 2
	resolver.runs = stale
	proved, err = resolver.Resolve(t.Context(), p, source)
	if err != nil || proved.TestsExecuted {
		t.Fatalf("stale delivery proved method %+v %v", proved, err)
	}
	stale.root.OwnerUserID = "another"
	resolver.runs = stale
	if _, err = resolver.Resolve(t.Context(), p, source); !errors.Is(err, employee.ErrForbidden) {
		t.Fatalf("cross owner work %v", err)
	}
}

func TestHostedAssistantTurnIsLearningSourceWithoutInventedWorkProof(t *testing.T) {
	t.Parallel()
	p := identity.Principal{SubjectID: "owner", Status: identity.UserActive, WorkspaceIDs: []string{"ws"}}
	chat := &learningChatFake{detail: workspaceagent.ConversationDetail{Conversation: workspaceagent.Conversation{ID: "hosted", UserID: "owner", WorkspaceID: "ws", Type: workspaceagent.ConversationTypeAssistantChat}, Turns: []workspaceagent.Turn{{ID: "turn", Status: workspaceagent.TurnSucceeded}}, Messages: []workspaceagent.Message{{ID: "reply", ConversationID: "hosted", TurnID: "turn", Role: "assistant", Text: "完成"}}}}
	resolved, err := (employeeLearningSources{chat: chat}).Resolve(t.Context(), p, employeelearning.Source{WorkspaceID: "ws", ConversationID: "hosted", TurnID: "turn"})
	if err != nil || resolved.Outcome != "success" || resolved.WorkAssociation != "unresolved" || resolved.WorkID != "" || resolved.TestsExecuted || !strings.Contains(resolved.Text, "完成") {
		t.Fatalf("hosted source = %+v, err = %v", resolved, err)
	}
	chat.detail.Conversation.UserID = "another"
	if _, err = (employeeLearningSources{chat: chat}).Resolve(t.Context(), p, employeelearning.Source{WorkspaceID: "ws", ConversationID: "hosted", TurnID: "turn"}); !errors.Is(err, employee.ErrForbidden) {
		t.Fatalf("cross-owner source = %v", err)
	}
}

type delegationMetadataFixture struct{ title string }

func (f delegationMetadataFixture) ResolveEmployeeDelegation(context.Context, identity.Principal, employeelearning.Source) (employeelearning.ResolvedSource, error) {
	return employeelearning.ResolvedSource{Title: f.title, WorkID: "work", Outcome: "success"}, nil
}
func (delegationMetadataFixture) EmployeeDelegationSources(context.Context, identity.Principal, string, string) ([]employeelearning.AssignedSource, error) {
	return nil, nil
}

// 只把对应轮次的人类请求作为标题，不能混入助手回复或其他轮次。
func TestEmployeeSourceWorkRecordMetadata(t *testing.T) {
	t.Parallel()
	p := identity.Principal{SubjectID: "owner", DisplayName: "真实发起人", Status: identity.UserActive, WorkspaceIDs: []string{"ws"}}
	chat := &learningChatFake{detail: workspaceagent.ConversationDetail{
		Conversation: workspaceagent.Conversation{ID: "c", UserID: "owner", WorkspaceID: "ws", Title: "真实会话", Type: workspaceagent.ConversationTypeAssistantChat},
		Turns:        []workspaceagent.Turn{{ID: "t", UserID: "owner", Status: workspaceagent.TurnSucceeded}},
		Messages:     []workspaceagent.Message{{ID: "other", TurnID: "other", Role: "user", Text: "其他请求"}, {ID: "a", TurnID: "t", Role: "assistant", Text: "助手回复"}, {ID: "u", TurnID: "t", Role: "user", Text: "  发布\n 检查 "}},
	}}
	resolved, err := (employeeLearningSources{chat: chat}).Resolve(t.Context(), p, employeelearning.Source{WorkspaceID: "ws", ConversationID: "c", TurnID: "t"})
	if err != nil || resolved.Title != "发布 检查" || resolved.SourceTitle != "真实会话" || resolved.SourceUserName != "真实发起人" || resolved.SourceMessageID != "u" || resolved.WorkID != "" {
		t.Fatalf("来源展示信息错误: %+v %v", resolved, err)
	}
	chat.detail.Messages = chat.detail.Messages[:2]
	resolved, err = (employeeLearningSources{chat: chat}).Resolve(t.Context(), p, employeelearning.Source{WorkspaceID: "ws", ConversationID: "c", TurnID: "t"})
	if err != nil || resolved.Title != "" || resolved.SourceTitle != "真实会话" || resolved.SourceMessageID != "" || resolved.WorkID != "" {
		t.Fatalf("缺少用户消息时捏造标题: %+v %v", resolved, err)
	}
	chat.detail.Messages = append(chat.detail.Messages, workspaceagent.Message{ID: "u", TurnID: "t", Role: "user", Text: "发布检查"})
	delegation := employeelearning.Source{WorkspaceID: "ws", ConversationID: "c", TurnID: "t", DelegationID: "d"}
	resolved, err = (employeeLearningSources{chat: chat, members: delegationMetadataFixture{title: "委派目标"}}).Resolve(t.Context(), p, delegation)
	if err != nil || resolved.Title != "委派目标" || resolved.SourceTitle != "真实会话" || resolved.SourceUserName != "真实发起人" || resolved.SourceMessageID != "u" || resolved.WorkID != "work" {
		t.Fatalf("委派来源展示信息错误: %+v %v", resolved, err)
	}
	resolved, err = (employeeLearningSources{chat: chat, members: delegationMetadataFixture{}}).Resolve(t.Context(), p, delegation)
	if err != nil || resolved.Title != "发布检查" {
		t.Fatalf("委派缺目标时未使用同轮请求: %+v %v", resolved, err)
	}
	chat.detail.Turns[0].UserID = "other"
	resolved, err = (employeeLearningSources{chat: chat}).Resolve(t.Context(), p, employeelearning.Source{WorkspaceID: "ws", ConversationID: "c", TurnID: "t"})
	if err != nil || resolved.SourceUserName != "" {
		t.Fatalf("为未知发起人编造姓名: %+v %v", resolved, err)
	}
	chat.detail.Conversation.UserID = "other"
	if _, err = (employeeLearningSources{chat: chat, members: delegationMetadataFixture{}}).Resolve(t.Context(), p, delegation); !errors.Is(err, employee.ErrForbidden) {
		t.Fatalf("父会话授权撤销后仍能读取委派: %v", err)
	}
}

func TestWorkRecordTitleNormalizesAndTruncatesUnicode(t *testing.T) {
	t.Parallel()
	input := "  " + strings.Repeat("中", 159) + "😀\n  后续内容  "
	want := strings.Repeat("中", 159) + "😀…"
	if got := workRecordTitle(input); got != want {
		t.Fatalf("Unicode 截断错误: got %q, want %q", got, want)
	}
	if got := workRecordTitle("  第一行\n\t第二行  "); got != "第一行 第二行" {
		t.Fatalf("空白归一化错误: %q", got)
	}
}

func TestEmployeeGroupHistoryWatermarkAndLoadedOnlyAdoption(t *testing.T) {
	t.Parallel()
	snapshot := &workspaceagent.InstructionSnapshot{Sources: []workspaceagent.InstructionSource{{Kind: "group_context", Enabled: true, Content: `资料
{"summary":"摘要","summaryReferences":[{"seq":5}],"messages":[{"seq":7}]}`}}}
	if !groupHistoryPermitted(snapshot, 5) || groupHistoryPermitted(snapshot, 6) {
		t.Fatal("current history grant did not fence frozen content")
	}
	p := identity.Principal{SubjectID: "owner", Status: identity.UserActive, WorkspaceIDs: []string{"ws"}}
	chat := &learningChatFake{detail: workspaceagent.ConversationDetail{Conversation: workspaceagent.Conversation{ID: "c", UserID: "owner", WorkspaceID: "ws", Type: workspaceagent.ConversationTypeAgentSession}, Turns: []workspaceagent.Turn{{ID: "t", Status: workspaceagent.TurnSucceeded, WorkRootID: "work", Instructions: &workspaceagent.InstructionSnapshot{Sources: []workspaceagent.InstructionSource{{Kind: "employee_experience", ID: "entry", Version: "2", Enabled: true}}}}}}}
	resolver := employeeLearningSources{chat: chat, runs: employeeWorkFixture{root: collaborationrun.Root{ID: "work", OwnerUserID: "owner", WorkspaceID: "ws", ConversationID: "c", RequirementRevision: 1}, delivery: collaborationrun.DeliveryJudgment{RootID: "work", RequirementRevision: 1, Tested: true, ArtifactDigest: "artifact", ReviewReceiptID: "review"}}}
	proof, err := resolver.ResolveAdoption(t.Context(), p, employeelearning.Source{WorkspaceID: "ws", ConversationID: "c", TurnID: "t"}, "entry", 2)
	if err != nil || !proof.Loaded || proof.Applied || !proof.TestsExecuted {
		t.Fatalf("loaded snapshot fabricated adoption %+v %v", proof, err)
	}
}

func TestPostgresFormationPublisherRealAssetsAndRetryProfile(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = identity.NewPostgresRepository(pool).Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	owner := "e211c1e8-20f5-4f51-b8f6-c5a82b1d3705"
	now := time.Now().UTC()
	if _, err = pool.Exec(ctx, `INSERT INTO users(id,email,display_name,status,password_hash,created_at,updated_at) VALUES($1,'formation-owner@example.test','Formation Owner','active','test',$2,$2)`, owner, now); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO workspaces(id,name,is_public,created_at,organization_id,region,status,revision,updated_at) VALUES('ws','Formation Workspace',false,$1,$2,'test','active',1,$1)`, now, identity.DefaultOrganizationID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO workspace_memberships(user_id,workspace_id,role,created_at) VALUES($1,'ws','workspace_admin',$2)`, owner, now); err != nil {
		t.Fatal(err)
	}
	assetRepo, err := assetlibrary.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = assetRepo.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	metadata, err := capabilityregistry.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = metadata.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	blobs, err := capabilityregistry.NewFileBlobStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	capabilities, err := capabilityregistry.New(metadata, blobs)
	if err != nil {
		t.Fatal(err)
	}
	assets, err := assetlibrary.New(assetRepo)
	if err != nil {
		t.Fatal(err)
	}
	if err = assets.SetAgentCapabilityValidator(managedRoleCapabilities{registry: capabilities}); err != nil {
		t.Fatal(err)
	}
	p := profilePrincipal(owner)
	p.Roles = []identity.Role{identity.RoleWorkspaceAdmin}
	p.Memberships = []identity.Membership{{UserID: owner, WorkspaceID: "ws", Role: identity.WorkspaceAdmin}}
	f := employeelearning.Formation{ID: strings.Repeat("a", 64), AssetScope: "workspace", Confirmed: true, Plan: &employeelearning.FormationPlan{Name: "发布检查员", Responsibility: "核对已完成的发布结果"}, Request: employeelearning.FormRequest{RequireConfirmation: true, Name: "请从经验创建一个负责核对发布结果的员工", Intent: "请从经验创建一个负责核对发布结果的员工", WorkspaceID: "ws"}}
	publisher := employeeFormationPublisher{assets: assets, capabilities: capabilities}
	entries := []employee.Experience{{ID: "instruction", Title: "发布检查", Kind: "instruction", State: "active", WorkspaceID: "ws", Content: "核对发布测试和回滚产物。"}}
	skill, err := publisher.Skill(ctx, p, f, entries)
	if err != nil {
		t.Fatal(err)
	}
	secondMethod := f
	secondMethod.ID = strings.Repeat("b", 64)
	secondMethod.Request.Name = "回滚核验"
	secondMethod.Request.Intent = "核对回滚条件"
	secondSkill, err := publisher.Skill(ctx, p, secondMethod, []employee.Experience{{ID: "rollback", Title: "回滚核验", Kind: "instruction", State: "active", WorkspaceID: "ws", Content: "核对回滚产物与恢复条件。"}})
	if err != nil {
		t.Fatal(err)
	}
	f.Artifacts = []employeelearning.Artifact{skill, secondSkill}
	role, err := publisher.RoleWithSkills(ctx, p, f, entries, []employeelearning.Artifact{skill, secondSkill})
	if err != nil {
		t.Fatal(err)
	}
	f.Artifacts = append(f.Artifacts, role)
	replay, err := publisher.RoleWithSkills(ctx, p, f, entries, []employeelearning.Artifact{secondSkill, skill})
	if err != nil || replay != role {
		t.Fatalf("JSONB normalization broke role retry %+v %v", replay, err)
	}
	replaySkill, err := publisher.Skill(ctx, p, f, entries)
	if err != nil || replaySkill != skill {
		t.Fatalf("real skill retry %+v %v", replaySkill, err)
	}
	sameMethodDifferentParent := f
	sameMethodDifferentParent.Plan = &employeelearning.FormationPlan{Name: "另一名员工", Responsibility: "另一项父职责"}
	reusedSkill, reuseErr := publisher.Skill(ctx, p, sameMethodDifferentParent, entries)
	if reuseErr != nil || reusedSkill != skill {
		t.Fatalf("parent goal changed fixed method skill: %+v %v", reusedSkill, reuseErr)
	}
	asset, err := assets.Get(ctx, p, role.ID)
	if err != nil {
		t.Fatal(err)
	}
	if asset.Releases[0].Scope != assetlibrary.ScopeWorkspace || asset.Releases[0].WorkspaceID != "ws" {
		t.Fatalf("scope widened %+v", asset.Releases[0])
	}
	parsed, err := assetlibrary.ParseAgentContent(asset.Releases[0].Content)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.ManagedRole == nil || len(parsed.ManagedRole.CapabilityRefs) != 2 {
		t.Fatal("formed role lost an independent method")
	}
	if asset.DisplayName != f.Plan.Name || parsed.ManagedRole.Description != f.Plan.Responsibility || !strings.Contains(parsed.ManagedRole.Instructions, "职责目标："+f.Plan.Responsibility) || strings.Contains(parsed.ManagedRole.Instructions, f.Request.Intent) {
		t.Fatalf("confirmed plan not published: name=%s role=%+v", asset.DisplayName, parsed.ManagedRole)
	}
	lock := collaboration.AgentLock{AssetID: role.ID, ReleaseID: role.ReleaseID, ReleaseVersion: role.Version, ReleaseDigest: role.Digest, DisplayName: asset.DisplayName, WorkspaceID: "ws", ManagedRole: parsed.ManagedRole}
	roles := &employeeRolesFixture{lock: lock}
	if _, err = pool.Exec(ctx, employee.SchemaSQL); err != nil {
		t.Fatal(err)
	}
	employees := employee.New(employee.Config{Store: employee.NewPostgresStore(pool), Roles: employeeRoleResolver{assets: assets, roles: roles}})
	publisher.employees = employees
	id, err := publisher.Hire(ctx, p, f, role)
	if err != nil {
		t.Fatal(err)
	}
	formed, err := employees.Get(ctx, p, id, employee.ExecutionScope{WorkspaceID: "ws"})
	if err != nil || formed.DisplayName != f.Plan.Name || formed.Responsibility != f.Plan.Responsibility {
		t.Fatalf("confirmed employee differs from preview: %+v %v", formed, err)
	}
	next, err := publisher.Hire(ctx, p, f, role)
	if err != nil || next != id {
		t.Fatalf("successful lost-profile receipt did not converge %s %v", next, err)
	}
	if len(formed.Configuration.Capabilities) != 2 || formed.TemplateID != role.ID {
		t.Fatalf("formed current configuration: %#v", formed)
	}
}

func TestEmployeeLearningSourcesMapsAgentServerUnavailable(t *testing.T) {
	t.Parallel()
	p := identity.Principal{SubjectID: "owner", Status: identity.UserActive, WorkspaceIDs: []string{"ws"}}
	chat := &learningChatFake{err: workspaceagent.ErrAgentServerUnavailable}
	_, err := (employeeLearningSources{chat: chat}).Resolve(t.Context(), p, employeelearning.Source{WorkspaceID: "ws", ConversationID: "c", TurnID: "t"})
	if !errors.Is(err, employee.ErrSourceRuntimeUnavailable) {
		t.Fatalf("expected ErrSourceRuntimeUnavailable, got %v", err)
	}
}
