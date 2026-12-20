package assistant

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

type assistantPageTaskReader interface {
	Snapshot(context.Context, string, string) (taskcontract.Snapshot, error)
}

type assistantPageKnowledgeReader interface {
	GetDetail(context.Context, knowledge.Principal, string) (knowledge.Detail, error)
}

type assistantPageFlowReader interface {
	Get(context.Context, string, string) (flowregistry.Definition, error)
}

type assistantPageWorkNodeReader interface {
	List(context.Context, string) ([]stageregistry.Definition, error)
}

type assistantPageMarketplaceReader interface {
	Get(context.Context, identity.Principal, string) (assetlibrary.Asset, error)
}

type assistantPageCapabilityReader interface {
	List(context.Context, identity.Principal, capabilityregistry.ListRequest) ([]capabilityregistry.Capability, error)
}

type assistantPageSkillDraftReader interface {
	Get(context.Context, identity.Principal, skillworkspace.GetRequest) (skillworkspace.Draft, error)
}

type assistantPageEnvironmentReader interface {
	GetEnvironment(context.Context, identity.Principal, string) (environmentconfig.Environment, error)
}

type assistantPageObservabilityReader interface {
	Get(context.Context, string, string) (observabilityrun.Run, error)
}

type assistantPageConversationReader interface {
	GetConversation(context.Context, string, string, string) (workspaceagent.ConversationDetail, error)
}

type assistantPageCoworkReader interface {
	GetDefinition(context.Context, string, string) (automation.Definition, error)
	LatestRevision(context.Context, string, string) (automation.Revision, error)
	GetRun(context.Context, string, string) (automation.Run, error)
}

// PageResourceQuery 只组合已有领域读取能力。字段在控制面启动完成前
// 一次性绑定，运行期只读；任何领域对象都必须经显式投影后才能进入模型上下文。
type PageResourceQuery struct {
	ToolPolicy    workspaceagent.AgentToolPolicy
	Tasks         assistantPageTaskReader
	Knowledge     assistantPageKnowledgeReader
	Flows         assistantPageFlowReader
	WorkNodes     assistantPageWorkNodeReader
	Marketplace   assistantPageMarketplaceReader
	Capabilities  assistantPageCapabilityReader
	SkillDrafts   assistantPageSkillDraftReader
	Environments  assistantPageEnvironmentReader
	Observability assistantPageObservabilityReader
	Conversations assistantPageConversationReader
	Threads       assistantThreadReader
	Automation    assistantPageCoworkReader
}

func (query *PageResourceQuery) QueryAssistantPageResource(ctx context.Context, principal identity.Principal, request workspaceagent.AssistantPageResourceQueryRequest) (workspaceagent.AssistantPageResourceDiagnostic, error) {
	if query == nil || principal.SubjectID == "" || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return workspaceagent.AssistantPageResourceDiagnostic{}, workspaceagent.ErrQueryToolAuthorization
	}
	request.Kind = strings.TrimSpace(request.Kind)
	request.ID = strings.TrimSpace(request.ID)
	if err := AuthorizeResourcePolicy(ctx, query.ToolPolicy, request.Kind); err != nil {
		return workspaceagent.AssistantPageResourceDiagnostic{}, err
	}
	return query.dispatchResource(ctx, principal, request)
}

func (query *PageResourceQuery) dispatchResource(ctx context.Context, principal identity.Principal, request workspaceagent.AssistantPageResourceQueryRequest) (workspaceagent.AssistantPageResourceDiagnostic, error) {
	handlers := map[string]func(context.Context, identity.Principal, workspaceagent.AssistantPageResourceQueryRequest) (workspaceagent.AssistantPageResourceDiagnostic, error){
		"task": func(c context.Context, _ identity.Principal, r workspaceagent.AssistantPageResourceQueryRequest) (workspaceagent.AssistantPageResourceDiagnostic, error) {
			return query.task(c, r)
		},
		"thread": query.thread,
		"cowork_definition": func(c context.Context, _ identity.Principal, r workspaceagent.AssistantPageResourceQueryRequest) (workspaceagent.AssistantPageResourceDiagnostic, error) {
			return query.coworkDefinition(c, r)
		},
		"cowork_run": func(c context.Context, _ identity.Principal, r workspaceagent.AssistantPageResourceQueryRequest) (workspaceagent.AssistantPageResourceDiagnostic, error) {
			return query.coworkRun(c, r)
		},
		"knowledge_base": query.knowledgeBase,
		"flow": func(c context.Context, _ identity.Principal, r workspaceagent.AssistantPageResourceQueryRequest) (workspaceagent.AssistantPageResourceDiagnostic, error) {
			return query.flow(c, r)
		},
		"worknode": func(c context.Context, _ identity.Principal, r workspaceagent.AssistantPageResourceQueryRequest) (workspaceagent.AssistantPageResourceDiagnostic, error) {
			return query.worknode(c, r)
		},
		"skill":       query.marketplaceAsset,
		"mcp":         query.marketplaceAsset,
		"agent":       query.marketplaceAsset,
		"environment": query.environment,
		"observability_run": func(c context.Context, _ identity.Principal, r workspaceagent.AssistantPageResourceQueryRequest) (workspaceagent.AssistantPageResourceDiagnostic, error) {
			return query.observabilityRun(c, r)
		},
		"conversation": query.conversation,
	}
	if fn, ok := handlers[request.Kind]; ok {
		return fn(ctx, principal, request)
	}
	return unsupportedAssistantPageResource(request), nil
}

func (query *PageResourceQuery) task(ctx context.Context, request workspaceagent.AssistantPageResourceQueryRequest) (workspaceagent.AssistantPageResourceDiagnostic, error) {
	if query.Tasks == nil {
		return unavailableAssistantPageResource(request), nil
	}
	value, err := query.Tasks.Snapshot(ctx, request.WorkspaceID, request.ID)
	if err != nil {
		return mapAssistantPageResourceError(ctx, request, err)
	}
	status := string(value.Status)
	failureCategory, reason := "", ""
	if value.Creation != nil && value.Creation.Failure != nil {
		failureCategory, reason = "creation_failed", "任务创建阶段失败；taskDiagnosis.creation 提供创建阶段与重试事实，未读取原始错误。"
	} else if value.Status == taskcontract.TaskFailed {
		failureCategory, reason = "execution_failed", "任务执行失败；taskDiagnosis 提供失败节点、最近尝试、错误特征与可用观测证据。"
	}
	result := foundAssistantPageResource(request, value.Title, status, strconv.Itoa(value.ExecutionGeneration), failureCategory, reason,
		"根据 taskDiagnosis 中当前失败节点与最近尝试定位失败阶段。", "结合错误特征及观测指标解释证据，并说明尚未确认的根因。")
	result.TaskDiagnosis, err = query.taskDiagnostic(ctx, value)
	return result, err
}

func (query *PageResourceQuery) coworkDefinition(ctx context.Context, request workspaceagent.AssistantPageResourceQueryRequest) (workspaceagent.AssistantPageResourceDiagnostic, error) {
	if query.Automation == nil {
		return unavailableAssistantPageResource(request), nil
	}
	value, err := query.Automation.GetDefinition(ctx, request.WorkspaceID, request.ID)
	if err != nil {
		return mapAssistantPageResourceError(ctx, request, err)
	}
	status := "draft"
	revision := value.Revision
	if published, publishErr := query.Automation.LatestRevision(ctx, request.WorkspaceID, request.ID); publishErr == nil {
		status = "published"
		if value.Revision > published.Definition.Revision {
			status = "draft_changes"
		}
	} else if !errors.Is(publishErr, agentsservice.ErrNotFound) {
		return mapAssistantPageResourceError(ctx, request, publishErr)
	}
	return foundAssistantPageResource(request, value.Name, status, strconv.FormatUint(revision, 10), "", "",
		"在调度编排详情中检查 WorkNode 与输入输出合同。", "发布后再从服务或事件入口发起运行。"), nil
}

func (query *PageResourceQuery) coworkRun(ctx context.Context, request workspaceagent.AssistantPageResourceQueryRequest) (workspaceagent.AssistantPageResourceDiagnostic, error) {
	if query.Automation == nil {
		return unavailableAssistantPageResource(request), nil
	}
	value, err := query.Automation.GetRun(ctx, request.WorkspaceID, request.ID)
	if err != nil {
		return mapAssistantPageResourceError(ctx, request, err)
	}
	failureCategory, reason := "", ""
	if value.Status == "failed" {
		failureCategory, reason = "run_failed", "运行失败；请在运行详情中查看按权限展示的节点诊断。"
	}
	title := value.DefinitionName
	if title == "" {
		title = value.DefinitionID
	}
	return foundAssistantPageResource(request, title, value.Status, strconv.FormatUint(value.Revision, 10), failureCategory, reason,
		"打开运行详情确认失败或等待中的节点。", "需要更改流程时返回对应调度编排草稿。"), nil
}

func (query *PageResourceQuery) knowledgeBase(ctx context.Context, principal identity.Principal, request workspaceagent.AssistantPageResourceQueryRequest) (workspaceagent.AssistantPageResourceDiagnostic, error) {
	if query.Knowledge == nil {
		return unavailableAssistantPageResource(request), nil
	}
	knowledgePrincipal := knowledge.Principal{
		SubjectID:              principal.SubjectID,
		WorkspaceIDs:           []string{request.WorkspaceID},
		WorkspaceOrganizations: map[string]string{},
		SystemAdmin:            principal.IsPlatformAdmin(),
	}
	for _, membership := range principal.Memberships {
		if membership.OrganizationID != "" && !slices.Contains(knowledgePrincipal.OrganizationIDs, membership.OrganizationID) {
			knowledgePrincipal.OrganizationIDs = append(knowledgePrincipal.OrganizationIDs, membership.OrganizationID)
		}
		if membership.WorkspaceID != request.WorkspaceID {
			continue
		}
		knowledgePrincipal.WorkspaceOrganizations[request.WorkspaceID] = membership.OrganizationID
		if membership.Role == identity.WorkspaceAdmin {
			knowledgePrincipal.WorkspaceAdminIDs = []string{request.WorkspaceID}
		}
	}
	detail, err := query.Knowledge.GetDetail(ctx, knowledgePrincipal, request.ID)
	if err != nil {
		return mapAssistantPageResourceError(ctx, request, err)
	}
	value := detail.KnowledgeBase
	return foundAssistantPageResource(request, value.Name, string(value.Status), strconv.FormatUint(value.Revision, 10), "", "",
		"检查文档索引状态与知识库授权。", "需要内容诊断时仅查询有权读取的已发布文档。"), nil
}

func (query *PageResourceQuery) flow(ctx context.Context, request workspaceagent.AssistantPageResourceQueryRequest) (workspaceagent.AssistantPageResourceDiagnostic, error) {
	if query.Flows == nil {
		return unavailableAssistantPageResource(request), nil
	}
	value, err := query.Flows.Get(ctx, request.WorkspaceID, request.ID)
	if err != nil {
		return mapAssistantPageResourceError(ctx, request, err)
	}
	title, status, revision := value.Name, "draft", ""
	if value.Draft != nil {
		title, revision = value.Draft.Spec.Title, strconv.FormatUint(value.Draft.Revision, 10)
	}
	if len(value.Releases) > 0 {
		status = "published"
		if value.Draft != nil {
			status = "draft_changes"
		} else {
			title, revision = value.Releases[0].Spec.Title, value.Releases[0].Version
		}
	}
	return foundAssistantPageResource(request, title, status, revision, "", "",
		"检查 Flow 草稿、发布版本与 WorkNode 引用。", "需要修改时在编辑页建立当前资源的设计绑定。"), nil
}

func (query *PageResourceQuery) worknode(ctx context.Context, request workspaceagent.AssistantPageResourceQueryRequest) (workspaceagent.AssistantPageResourceDiagnostic, error) {
	if query.WorkNodes == nil {
		return unavailableAssistantPageResource(request), nil
	}
	values, err := query.WorkNodes.List(ctx, request.WorkspaceID)
	if err != nil {
		return mapAssistantPageResourceError(ctx, request, err)
	}
	for _, value := range values {
		if value.Name != request.ID {
			continue
		}
		title, status, revision := value.Name, "draft", ""
		if value.Draft != nil {
			title, revision = value.Draft.Spec.Title, strconv.FormatUint(value.Draft.Revision, 10)
		}
		if len(value.Releases) > 0 {
			status = "published"
			if value.Draft != nil {
				status = "draft_changes"
			} else {
				title, revision = value.Releases[0].Spec.Title, value.Releases[0].Version
			}
		}
		return foundAssistantPageResource(request, title, status, revision, "", "",
			"检查 WorkNode 的模型、能力引用和发布版本。", "需要修改时在编辑页建立当前资源的设计绑定。"), nil
	}
	return notFoundAssistantPageResource(request), nil
}

func (query *PageResourceQuery) marketplaceAsset(ctx context.Context, principal identity.Principal, request workspaceagent.AssistantPageResourceQueryRequest) (workspaceagent.AssistantPageResourceDiagnostic, error) {
	if diagnostic, done, err := query.lookupMarketplaceAsset(ctx, principal, request); done || err != nil {
		return diagnostic, err
	}
	if request.Kind == "skill" {
		if diagnostic, found, err := query.skillDraft(ctx, principal, request); found || err != nil {
			return diagnostic, err
		}
	}
	if query.Capabilities != nil {
		return query.capability(ctx, principal, request)
	}
	if query.Marketplace != nil {
		return notFoundAssistantPageResource(request), nil
	}
	return unavailableAssistantPageResource(request), nil
}

func (query *PageResourceQuery) lookupMarketplaceAsset(ctx context.Context, principal identity.Principal, request workspaceagent.AssistantPageResourceQueryRequest) (workspaceagent.AssistantPageResourceDiagnostic, bool, error) {
	if query.Marketplace == nil {
		return workspaceagent.AssistantPageResourceDiagnostic{}, false, nil
	}
	value, err := query.Marketplace.Get(ctx, principal, request.ID)
	if err != nil {
		if errors.Is(err, assetlibrary.ErrNotFound) {
			return workspaceagent.AssistantPageResourceDiagnostic{}, false, nil
		}
		diagnostic, mapErr := mapAssistantPageResourceError(ctx, request, err)
		return diagnostic, true, mapErr
	}
	if value.Kind != assetlibrary.Kind(request.Kind) || value.Scope == assetlibrary.ScopeWorkspace && value.MaintenanceWorkspaceID != request.WorkspaceID {
		return notFoundAssistantPageResource(request), true, nil
	}
	return foundAssistantPageResource(request, value.DisplayName, marketplaceAssetStatus(value), strconv.FormatUint(value.Revision, 10), "", "",
		"检查资产作用域、草稿和最新发布版本。", "使用前确认当前 Workspace 对该资产仍有读取权限。"), true, nil
}

func marketplaceAssetStatus(value assetlibrary.Asset) string {
	if value.Status != assetlibrary.StatusActive {
		return string(value.Status)
	}
	if value.HasDraftChanges {
		return "draft_changes"
	}
	if len(value.Releases) > 0 {
		return "published"
	}
	return "draft"
}

func (query *PageResourceQuery) skillDraft(ctx context.Context, principal identity.Principal, request workspaceagent.AssistantPageResourceQueryRequest) (workspaceagent.AssistantPageResourceDiagnostic, bool, error) {
	if query.SkillDrafts == nil {
		return workspaceagent.AssistantPageResourceDiagnostic{}, false, nil
	}
	value, err := query.SkillDrafts.Get(ctx, principal, skillworkspace.GetRequest{WorkspaceID: request.WorkspaceID, CapabilityID: request.ID})
	if errors.Is(err, skillworkspace.ErrNotFound) {
		return workspaceagent.AssistantPageResourceDiagnostic{}, false, nil
	}
	if err != nil {
		diagnostic, mappedErr := mapAssistantPageResourceError(ctx, request, err)
		return diagnostic, true, mappedErr
	}
	status := "draft"
	failureCategory, reason := "", ""
	if value.Validation != nil && !value.Validation.Valid {
		status, failureCategory, reason = "invalid", "validation_failed", "Skill 草稿校验未通过；请在编辑页查看受限校验结果。"
	}
	return foundAssistantPageResource(request, value.DisplayName, status, strconv.FormatUint(value.Revision, 10), failureCategory, reason,
		"在 Skill 编辑页检查校验状态。", "校验通过后再发布不可变版本。"), true, nil
}

func (query *PageResourceQuery) capability(ctx context.Context, principal identity.Principal, request workspaceagent.AssistantPageResourceQueryRequest) (workspaceagent.AssistantPageResourceDiagnostic, error) {
	if request.Kind == "agent" {
		return notFoundAssistantPageResource(request), nil
	}
	kind := capabilityregistry.Kind(request.Kind)
	values, err := query.Capabilities.List(ctx, principal, capabilityregistry.ListRequest{WorkspaceID: request.WorkspaceID, Kind: kind, IncludeDeprecated: true})
	if err != nil {
		return mapAssistantPageResourceError(ctx, request, err)
	}
	for _, value := range values {
		if value.ID != request.ID && value.Name != request.ID {
			continue
		}
		status, revision := "draft", ""
		if value.Draft != nil {
			revision = strconv.FormatUint(value.Draft.Revision, 10)
		}
		if len(value.Releases) > 0 {
			status = "published"
			if value.Draft != nil {
				status = "draft_changes"
			} else {
				revision = value.Releases[0].Version
			}
		}
		return foundAssistantPageResource(request, value.DisplayName, status, revision, "", "",
			"检查能力草稿、发布版本和弃用状态。", "在运行环境中引用前确认版本仍可用。"), nil
	}
	return notFoundAssistantPageResource(request), nil
}

func (query *PageResourceQuery) environment(ctx context.Context, principal identity.Principal, request workspaceagent.AssistantPageResourceQueryRequest) (workspaceagent.AssistantPageResourceDiagnostic, error) {
	if query.Environments == nil {
		return unavailableAssistantPageResource(request), nil
	}
	value, err := query.Environments.GetEnvironment(ctx, principal, request.ID)
	if err != nil {
		return mapAssistantPageResourceError(ctx, request, err)
	}
	if value.WorkspaceID != "" && value.WorkspaceID != request.WorkspaceID {
		return forbiddenAssistantPageResource(request), nil
	}
	status := "configured"
	if value.Revision == 0 {
		status = "draft"
	}
	return foundAssistantPageResource(request, value.Name, status, strconv.FormatUint(value.Revision, 10), "", "",
		"检查已绑定能力及缺失配置项；诊断不会读取配置值。", "需要变更时由有管理权限的成员编辑并发布。"), nil
}

func (query *PageResourceQuery) observabilityRun(ctx context.Context, request workspaceagent.AssistantPageResourceQueryRequest) (workspaceagent.AssistantPageResourceDiagnostic, error) {
	if query.Observability == nil {
		return unavailableAssistantPageResource(request), nil
	}
	value, err := query.Observability.Get(ctx, request.WorkspaceID, request.ID)
	if err != nil {
		return mapAssistantPageResourceError(ctx, request, err)
	}
	failureCategory, reason := "", ""
	if value.Status == "failed" {
		failureCategory, reason = "run_failed", "运行失败；请在观测详情中查看按权限保留的 Trace 与指标。"
	} else if value.Availability != observabilityrun.AvailabilityAvailable {
		failureCategory, reason = "telemetry_"+string(value.Availability), "运行索引可用，但部分观测详情当前不可用或已过保留期。"
	}
	return foundAssistantPageResource(request, value.Title, value.Status, strconv.Itoa(value.AggregateVersion), failureCategory, reason,
		"打开 Run 详情查看保留期内的 Trace 与指标。", "正文内容需通过独立受控接口按需读取。"), nil
}

func (query *PageResourceQuery) conversation(ctx context.Context, principal identity.Principal, request workspaceagent.AssistantPageResourceQueryRequest) (workspaceagent.AssistantPageResourceDiagnostic, error) {
	if query.Conversations == nil {
		return unavailableAssistantPageResource(request), nil
	}
	value, err := query.Conversations.GetConversation(ctx, principal.SubjectID, request.WorkspaceID, request.ID)
	if err != nil {
		return mapAssistantPageResourceError(ctx, request, err)
	}
	status := "idle"
	if value.Conversation.RunningTurnCount > 0 {
		status = "running"
	} else if len(value.Turns) > 0 {
		status = string(value.Turns[len(value.Turns)-1].Status)
	}
	failureCategory, reason := "", ""
	if status == string(workspaceagent.TurnFailed) {
		failureCategory, reason = "turn_failed", "最近一轮对话失败；可重试该轮或检查当前模型与运行环境状态。"
	}
	return foundAssistantPageResource(request, value.Conversation.Title, status, strconv.FormatUint(value.Conversation.ActionModeRevision, 10), failureCategory, reason,
		"检查最近一轮状态及当前操作模式。", "需要继续时在原会话中发送新消息或重试失败轮次。"), nil
}

func mapAssistantPageResourceError(ctx context.Context, request workspaceagent.AssistantPageResourceQueryRequest, err error) (workspaceagent.AssistantPageResourceDiagnostic, error) {
	if ctx.Err() != nil {
		return workspaceagent.AssistantPageResourceDiagnostic{}, ctx.Err()
	}
	switch {
	case errors.Is(err, remotetask.ErrTaskNotFound), errors.Is(err, agentsservice.ErrNotFound),
		errors.Is(err, knowledge.ErrNotFound), errors.Is(err, flowregistry.ErrNotFound), errors.Is(err, stageregistry.ErrNotFound),
		errors.Is(err, assetlibrary.ErrNotFound), errors.Is(err, capabilityregistry.ErrNotFound), errors.Is(err, skillworkspace.ErrNotFound),
		errors.Is(err, environmentconfig.ErrNotFound), errors.Is(err, observabilityrun.ErrRunNotFound), errors.Is(err, workspaceagent.ErrNotFound):
		return notFoundAssistantPageResource(request), nil
	case errors.Is(err, agentsservice.ErrForbidden), errors.Is(err, knowledge.ErrForbidden),
		errors.Is(err, assetlibrary.ErrForbidden), errors.Is(err, capabilityregistry.ErrForbidden), errors.Is(err, skillworkspace.ErrForbidden),
		errors.Is(err, environmentconfig.ErrForbidden), errors.Is(err, workspaceagent.ErrForbidden):
		return forbiddenAssistantPageResource(request), nil
	case errors.Is(err, agentsservice.ErrUnavailable), errors.Is(err, knowledge.ErrBackendUnavailable),
		errors.Is(err, environmentconfig.ErrUnavailable), errors.Is(err, workspaceagent.ErrCapabilityUnavailable):
		return unavailableAssistantPageResource(request), nil
	default:
		return unavailableAssistantPageResource(request), nil
	}
}
