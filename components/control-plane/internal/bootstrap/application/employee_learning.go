package application

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnosticexecution"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

type employeeWorkReader interface {
	GetRoot(context.Context, string) (collaborationrun.Root, error)
	CurrentDelivery(context.Context, string) (collaborationrun.DeliveryJudgment, error)
}
type employeeTaskReader interface {
	Snapshot(context.Context, string, string) (taskcontract.Snapshot, error)
}
type employeeLearningSources struct {
	memorySince time.Time
	diagnostics *diagnosticexecution.Service
	chat        learningConversationReader
	runs        employeeWorkReader
	tasks       employeeTaskReader
	employees   interface {
		EnsureRoot(context.Context, iam.Principal) (employee.Instance, error)
	}
	uses    employeeMethodUseReader
	members interface {
		ResolveEmployeeDelegation(context.Context, iam.Principal, employeelearning.Source) (employeelearning.ResolvedSource, error)
		EmployeeDelegationSources(context.Context, iam.Principal, string, string) ([]employeelearning.AssignedSource, error)
	}
	groups interface {
		Get(context.Context, iam.Principal, string) (groupchat.Group, error)
		GetTopic(context.Context, iam.Principal, string, string) (groupchat.Group, error)
	}
}

func (a employeeLearningSources) resolveSource(ctx context.Context, p iam.Principal, s employeelearning.Source) (employeelearning.ResolvedSource, error) {
	if s.DiagnosticExecutionID != "" || s.DiagnosticDelegationID != "" {
		return a.resolveDiagnosticSource(ctx, p, s)
	}
	if s.TaskID != "" {
		return a.resolveTaskSource(ctx, p, s)
	}
	if s.DelegationID != "" {
		return a.resolveDelegationSource(ctx, p, s)
	}
	return a.resolveConversationSource(ctx, p, s)
}
func (a employeeLearningSources) resolveDelegationSource(ctx context.Context, p iam.Principal, s employeelearning.Source) (employeelearning.ResolvedSource, error) {
	if a.members == nil {
		return employeelearning.ResolvedSource{}, employee.ErrUnavailable
	}
	parent := s
	parent.DelegationID = ""
	parentSource, err := a.Resolve(ctx, p, parent)
	if err != nil {
		return employeelearning.ResolvedSource{}, err
	}
	resolved, err := a.members.ResolveEmployeeDelegation(ctx, p, s)
	if err != nil {
		return employeelearning.ResolvedSource{}, err
	}
	resolved.SourceTitle, resolved.SourceUserName, resolved.SourceMessageID = parentSource.SourceTitle, parentSource.SourceUserName, parentSource.SourceMessageID
	if resolved.Title == "" {
		resolved.Title = parentSource.Title
	}
	return resolved, nil
}
func (a employeeLearningSources) resolveConversationSource(ctx context.Context, p iam.Principal, s employeelearning.Source) (employeelearning.ResolvedSource, error) {
	if a.chat == nil || p.Status != iam.UserActive || !p.CanAccessWorkspace(s.WorkspaceID) {
		return employeelearning.ResolvedSource{}, employee.ErrForbidden
	}
	d, err := a.learningConversation(ctx, p, s)
	if err != nil {
		return employeelearning.ResolvedSource{}, err
	}
	var source *workspaceagent.Turn
	for i := range d.Turns {
		if d.Turns[i].ID == s.TurnID {
			source = &d.Turns[i]
			break
		}
	}
	if source == nil {
		return employeelearning.ResolvedSource{}, employee.ErrNotFound
	}

	groupID, err := a.authorizeConversationSource(ctx, p, s, source)
	if err != nil {
		return employeelearning.ResolvedSource{}, err
	}
	result, err := conversationLearningResult(p, s, d, source, groupID)
	if err != nil {
		return employeelearning.ResolvedSource{}, err
	}
	return a.associateSourceWork(ctx, p, s, source, result)
}
func (a employeeLearningSources) authorizeConversationSource(ctx context.Context, p iam.Principal, s employeelearning.Source, source *workspaceagent.Turn) (string, error) {
	groupID, topicID, err := learningGroupBinding(source)
	if err != nil {
		return "", err
	}
	if groupID == "" {
		if s.AudienceKind == "group" || s.AudienceID != "" {
			return "", employee.ErrForbidden
		}
		return "", nil
	}
	return a.authorizeLearningGroup(ctx, p, s, source, groupID, topicID)
}
func (a employeeLearningSources) authorizeLearningGroup(ctx context.Context, p iam.Principal, s employeelearning.Source, source *workspaceagent.Turn, groupID, topicID string) (string, error) {
	if s.AudienceKind != "group" || s.AudienceID != groupID || a.groups == nil {
		return "", employee.ErrForbidden
	}
	group, err := a.groups.GetTopic(ctx, p, groupID, topicID)
	if err = learningGroupError(err); err != nil {
		return "", err
	}
	if !validLearningGroup(group, groupID, topicID, p.SubjectID) || !groupHistoryPermitted(source.Instructions, group.Membership.HistoryFrom) {
		return "", employee.ErrForbidden
	}
	return groupID, nil
}

func conversationLearningResult(p iam.Principal, s employeelearning.Source, d workspaceagent.ConversationDetail, source *workspaceagent.Turn, groupID string) (employeelearning.ResolvedSource, error) {
	outcome := "unknown"
	switch source.Status {
	case workspaceagent.TurnSucceeded:
		outcome = "success"
	case workspaceagent.TurnFailed:
		outcome = "failure"
	case workspaceagent.TurnCanceled:
		outcome = "cancelled"
	default:
		return employeelearning.ResolvedSource{}, employee.ErrNotReady
	}
	text := strings.Builder{}
	text.WriteString("执行权威结果：" + outcome + "\n")
	if outcome == "failure" {
		text.WriteString("失败分类：" + source.FailureCode + "\n失败详情：" + source.FailureMessage + "\n")
	}
	if outcome == "cancelled" {
		text.WriteString("工作已取消；不能按成功工作提炼或累计验证。\n")
	}
	title, messageID := appendLearningMessages(&text, d.Messages, s.TurnID)
	result := employeelearning.ResolvedSource{Unconfirmed: conversationHasUnconfirmedQuestions(d, s.TurnID), OccurredAt: source.CreatedAt, Outcome: outcome, Text: text.String(), WorkAssociation: "unresolved", Title: title, SourceTitle: d.Conversation.Title, SourceMessageID: messageID}
	if messageID != "" && groupID == "" && source.UserID == p.SubjectID {
		result.SourceUserName = strings.TrimSpace(p.DisplayName)
	}

	return result, nil
}
func (a employeeLearningSources) associateSourceWork(ctx context.Context, p iam.Principal, s employeelearning.Source, source *workspaceagent.Turn, result employeelearning.ResolvedSource) (employeelearning.ResolvedSource, error) {
	// 旧会话没有 Work 根关联时保留未解析状态，不能把 Turn 或 Conversation 数冒充独立工作。
	if source.WorkRootID == "" || a.runs == nil {
		return result, nil
	}
	root, err := a.runs.GetRoot(ctx, source.WorkRootID)
	if err != nil {
		return employeelearning.ResolvedSource{}, err
	}
	if root.OwnerUserID != p.SubjectID || root.WorkspaceID != s.WorkspaceID || root.ConversationID != s.ConversationID {
		return employeelearning.ResolvedSource{}, employee.ErrForbidden
	}
	result.WorkID, result.WorkAssociation = root.ID, "resolved"
	delivery, err := a.runs.CurrentDelivery(ctx, root.ID)
	if errors.Is(err, collaborationrun.ErrNotFound) {
		return result, nil
	}
	if err != nil {
		return employeelearning.ResolvedSource{}, err
	}
	// tested 只来自通过当前需求/审查核对的持久交付回执，不读取模型口头测试结论。
	result.TestsExecuted = learningDeliveryTested(delivery, root)
	return result, nil
}

func workRecordTitle(text string) string {
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) > 160 {
		return string(runes[:160]) + "…"
	}
	return string(runes)
}

type employeeFormationPublisher struct {
	learning       *employeelearning.Service
	capabilities   *capabilityregistry.Registry
	skillWorkspace *skillworkspace.Service
	assets         *assetlibrary.Service
	employees      *employee.Service
}

// Improve 完善已有员工的授权经验并保留稳定身份。
func (a *employeeFormationPublisher) Improve(ctx context.Context, p iam.Principal, f employeelearning.Formation, entries []employee.Experience, target string) error {
	if a.learning == nil {
		return employee.ErrUnavailable
	}
	return a.learning.ImproveEmployee(ctx, p, f, entries, target)
}

// formationDisplayName 只对显式确认流程采用固定方案，旧 automatic/legacy 保持原合同。
func formationDisplayName(f employeelearning.Formation) string {
	if f.Request.RequireConfirmation && f.Plan != nil {
		return f.Plan.Name
	}
	return f.Request.Name
}
func formationResponsibility(f employeelearning.Formation) string {
	if f.Request.RequireConfirmation && f.Plan != nil {
		return f.Plan.Responsibility
	}
	return f.Request.Intent
}

// formationRoleInstructions 只在 Role 发布边界使用确认职责，子 Skill 仍使用各自的方法目标。
func formationRoleInstructions(f employeelearning.Formation, entries []employee.Experience) string {
	f.Request.Intent = formationResponsibility(f)
	return experienceInstructions(f, entries)
}
func formationName(f employeelearning.Formation) string { return "formed-" + f.ID[:24] }
func experienceInstructions(f employeelearning.Formation, entries []employee.Experience) string {
	b := strings.Builder{}
	b.WriteString("职责目标：" + f.Request.Intent + "\n\n")
	for _, v := range entries {
		b.WriteString("## " + v.Title + "\n" + v.Content + "\n\n")
	}
	b.WriteString("仅在当前用户与工作范围授权内采用以上方法；检查适用前提并用真实结果验证。")
	return b.String()
}
func validateFormedAsset(p iam.Principal, f employeelearning.Formation, entries []employee.Experience) error {
	if f.AssetScope != "workspace" || !p.CanWriteWorkspace(f.Request.WorkspaceID) {
		return employee.ErrForbidden
	}
	return employeelearning.ValidateWorkspacePublication(f.Request.WorkspaceID, entries)
}

func (a employeeFormationPublisher) Skill(ctx context.Context, p iam.Principal, f employeelearning.Formation, entries []employee.Experience) (employeelearning.Artifact, error) {
	if err := validateFormedAsset(p, f, entries); err != nil {
		return employeelearning.Artifact{}, err
	}
	if hasExecutableExperience(entries) {
		return a.skillExecutable(ctx, p, f, entries)
	}
	name := formationName(f)
	version := "1.0.0"
	text := experienceInstructions(f, entries)
	manifest := "apiVersion: fusion.io/v1alpha1\nkind: Skill\nmetadata:\n  name: " + name + "\n  owner: " + p.SubjectID + "\n  version: " + version + "\n  origin: employee_internal\n"
	compiler, err := skillbundle.New(skillbundle.DefaultLimits)
	if err != nil {
		return employeelearning.Artifact{}, err
	}
	description, _ := json.Marshal(f.Request.Intent)
	bundle, err := compiler.Compile([]skillbundle.File{{Path: "SKILL.md", Mode: 0644, Content: []byte("---\nname: " + name + "\ndescription: " + string(description) + "\nversion: " + version + "\n---\n\n" + text)}, {Path: "manifest.yaml", Mode: 0644, Content: []byte(manifest)}})
	if err != nil {
		return employeelearning.Artifact{}, err
	}
	visible, err := a.capabilities.List(ctx, p, capabilityregistry.ListRequest{WorkspaceID: f.Request.WorkspaceID, Kind: capabilityregistry.KindSkill, IncludeDeprecated: true, IncludeInternal: true})
	if err != nil {
		return employeelearning.Artifact{}, err
	}
	var current *capabilityregistry.Capability
	for i := range visible {
		v := &visible[i]
		if v.Name == name {
			if v.Scope != capabilityregistry.ScopeWorkspace || v.WorkspaceID != f.Request.WorkspaceID {
				return employeelearning.Artifact{}, employee.ErrIdempotencyConflict
			}
			current = v
			break
		}
	}
	if current != nil {
		for _, r := range current.Releases {
			if r.Version == version {
				if r.SHA256 != bundle.SHA256 {
					return employeelearning.Artifact{}, employee.ErrIdempotencyConflict
				}
				return employeelearning.Artifact{Kind: "skill", ID: current.ID, Name: name, Version: version, Digest: "sha256:" + r.SHA256}, nil
			}
		}
	}
	revision := uint64(0)
	if current != nil && current.Draft != nil {
		revision = current.Draft.Revision
	}
	draft, err := a.capabilities.SaveDraft(ctx, p, capabilityregistry.SaveDraftRequest{Scope: capabilityregistry.ScopeWorkspace, WorkspaceID: f.Request.WorkspaceID, Kind: capabilityregistry.KindSkill, Name: name, DisplayName: f.Request.Name, Manifest: manifest, BlobBase64: base64.StdEncoding.EncodeToString(bundle.Archive), ExpectedRevision: revision})
	if err != nil {
		return employeelearning.Artifact{}, err
	}
	published, err := a.capabilities.Publish(ctx, p, capabilityregistry.PublishRequest{Scope: capabilityregistry.ScopeWorkspace, WorkspaceID: f.Request.WorkspaceID, Kind: capabilityregistry.KindSkill, Name: name, Version: version, ExpectedRevision: draft.Draft.Revision, ExpectedTagRevision: draft.TagRevision, UpdateLatest: true})
	if err != nil {
		return employeelearning.Artifact{}, err
	}
	for _, r := range published.Releases {
		if r.Version == version {
			return employeelearning.Artifact{Kind: "skill", ID: published.ID, Name: name, Version: version, Digest: "sha256:" + r.SHA256}, nil
		}
	}
	return employeelearning.Artifact{}, employee.ErrUnavailable
}
func (a employeeFormationPublisher) Role(ctx context.Context, p iam.Principal, f employeelearning.Formation, entries []employee.Experience, skill employeelearning.Artifact) (employeelearning.Artifact, error) {
	return a.RoleWithSkills(ctx, p, f, entries, []employeelearning.Artifact{skill})
}

// RoleWithSkills 将各个方法的固定 Skill 发布版绑定到同一职责，禁止合并为虚构的单方法。
func (a employeeFormationPublisher) RoleWithSkills(ctx context.Context, p iam.Principal, f employeelearning.Formation, entries []employee.Experience, skills []employeelearning.Artifact) (employeelearning.Artifact, error) {
	if err := validateFormedAsset(p, f, entries); err != nil {
		return employeelearning.Artifact{}, err
	}
	if len(skills) == 0 {
		return employeelearning.Artifact{}, employee.ErrInvalid
	}
	refs := make([]assetlibrary.ManagedCapabilityReference, 0, len(skills))
	for _, skill := range skills {
		if skill.IsDraft || skill.Kind != "skill" || skill.Name == "" || skill.Version == "" || skill.Digest == "" {
			return employeelearning.Artifact{}, employee.ErrInvalid
		}
		refs = append(refs, assetlibrary.ManagedCapabilityReference{Kind: "skill", Name: skill.Name, Version: skill.Version, Digest: skill.Digest})
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].Name < refs[j].Name })
	name := formationName(f) + "-role"
	spec := assetlibrary.ManagedRoleSpec{AgentKind: assetlibrary.AgentExecutionManagedRole, SchemaVersion: "v1", Name: name, DisplayName: formationDisplayName(f), Description: formationResponsibility(f), Version: "1.0.0", Instructions: formationRoleInstructions(f, entries), CapabilityRefs: refs, Roles: []string{}}
	content, err := json.Marshal(spec)
	if err != nil {
		return employeelearning.Artifact{}, fmt.Errorf("formed role authority: %w", err)
	}
	list, err := a.assets.List(ctx, p, assetlibrary.ListRequest{Scope: assetlibrary.ScopeWorkspace, WorkspaceID: f.Request.WorkspaceID, Kind: assetlibrary.KindAgent})
	if err != nil {
		return employeelearning.Artifact{}, fmt.Errorf("formed role authority: %w", err)
	}
	var value *assetlibrary.Asset
	for i := range list {
		if list[i].Name == name {
			value = &list[i]
			break
		}
	}
	if value != nil {
		for _, r := range value.Releases {
			if r.Version == spec.Version {
				if !sameFormedRoleContent(r.Content, content) {
					return employeelearning.Artifact{}, employee.ErrIdempotencyConflict
				}
				return employeelearning.Artifact{Kind: "role", ID: value.ID, Name: name, Version: r.Version, Digest: r.Digest, ReleaseID: r.ID}, nil
			}
		}
		if value.Draft == nil || !sameFormedRoleContent(value.Draft.Content, content) {
			return employeelearning.Artifact{}, employee.ErrIdempotencyConflict
		}
	} else {
		v, e := a.assets.Create(ctx, p, assetlibrary.CreateRequest{Kind: assetlibrary.KindAgent, Name: name, DisplayName: formationDisplayName(f), Content: content, Scope: assetlibrary.ScopeWorkspace, WorkspaceID: f.Request.WorkspaceID})
		if e != nil {
			return employeelearning.Artifact{}, fmt.Errorf("create formed role draft: %w", e)
		}
		value = &v
	}
	pub, err := a.assets.Publish(ctx, p, assetlibrary.PublishRequest{AssetID: value.ID, Scope: assetlibrary.ScopeWorkspace, Version: spec.Version, Notes: "从本人获授权工作经验形成；来源操作 " + f.ID, ExpectedRevision: value.Revision})
	if err != nil {
		return employeelearning.Artifact{}, fmt.Errorf("formed role authority: %w", err)
	}
	for _, r := range pub.Releases {
		if r.Version == spec.Version {
			return employeelearning.Artifact{Kind: "role", ID: pub.ID, Name: name, Version: r.Version, Digest: r.Digest, ReleaseID: r.ID}, nil
		}
	}
	return employeelearning.Artifact{}, employee.ErrUnavailable
}
func (a employeeFormationPublisher) Hire(ctx context.Context, p iam.Principal, f employeelearning.Formation, role employeelearning.Artifact) (string, error) {
	if role.IsDraft {
		return "", employee.ErrNotReady
	}
	scope := employee.ExecutionScope{WorkspaceID: f.Request.WorkspaceID, ProjectID: f.Request.ProjectID}
	value, err := a.employees.HireFormed(ctx, p, "formation-"+f.ID, employee.HireRequest{DisplayName: formationDisplayName(f), TemplateID: role.ID, ExecutionScope: scope}, f.ID, f.ID)
	if err != nil {
		return "", err
	}
	_, err = a.employees.PrepareExecution(ctx, p, value.EmployeeID, scope)
	return value.EmployeeID, err
}

func sameFormedRoleContent(a, b []byte) bool {
	x, e := assetlibrary.ParseAgentContent(a)
	if e != nil || x.ManagedRole == nil {
		return false
	}
	y, e := assetlibrary.ParseAgentContent(b)
	if e != nil || y.ManagedRole == nil {
		return false
	}
	left, _ := json.Marshal(x.ManagedRole)
	right, _ := json.Marshal(y.ManagedRole)
	return string(left) == string(right)
}

type learningConversationLister interface {
	ListConversations(context.Context, iam.Principal, string, workspaceagent.ConversationType) ([]workspaceagent.Conversation, error)
}
type hostedLearningHistoryLister interface {
	ListHostedLearningHistory(context.Context, iam.Principal, string, string, string, int) ([]workspaceagent.HostedLearningReference, error)
}
