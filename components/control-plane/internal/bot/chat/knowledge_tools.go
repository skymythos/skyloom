package workspaceagent

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
)

// KnowledgeWorkspace 是 Bot 使用的知识文档应用端口；凭据、存储与版本提交仍由知识服务负责。
type KnowledgeWorkspace interface {
	ListWorkspace(context.Context, knowledge.Principal, string) ([]knowledge.KnowledgeBase, error)
	GetDetail(context.Context, knowledge.Principal, string) (knowledge.Detail, error)
	ListWorkspaceDocuments(context.Context, knowledge.Principal, string) ([]knowledge.DocumentSummary, error)
	GetWorkspaceDocument(context.Context, knowledge.Principal, string, string) (knowledge.DocumentDetail, error)
	SaveDocument(context.Context, knowledge.Principal, knowledge.SaveDocumentInput) (knowledge.DocumentDetail, error)
}

// KnowledgeTools 将用户可操作的知识文档投影为当前 Turn 的工具，不接受模型提供的身份或地址。
type KnowledgeTools struct {
	Service KnowledgeWorkspace
	Policy  AgentToolPolicy
}

// KnowledgeToolResolver 冻结知识工具的主体、Workspace 与轮次，区分私人和群共享上下文。
type KnowledgeToolResolver interface {
	ResolveKnowledgeTools(context.Context, iam.Principal, Turn) ([]agentruntime.RuntimeTool, string, error)
}

const knowledgeWorkspacePrompt = `在聊天中形成有依据、可复用的业务事实、用户纠正、验证结论或操作方法时，主动沉淀到知识库，不必等待用户逐次要求保存。只保存对话已经支持的稳定信息；不保存完整聊天、临时进度、未验证推测、凭据或个人敏感信息。用户禁止记录时不要写入。团队共享规范、手册与长文档归入知识库；仅限当前个人项目的简短约定优先用 project_memory_remember，跨项目个人偏好归入个人记忆，同一结论按归属择一保存，不在同一轮重复写入多处。
知识库名称不是项目目录。先用 knowledge_bases_list__v1 查找当前 Workspace 的真实知识库，只向当前用户有编辑权限的知识库写入。优先使用用户指定或上下文已明确的目标；没有明确目标时，只有唯一合适且可编辑的知识库才能主动写入。候选不唯一时不猜测、不随意选择；用户明确要求保存且目标不清楚时再消歧。没有可写知识库时不声称已沉淀。
写入前用 knowledge_documents_list__v1 和 knowledge_document_get__v1 检查已有文档、路径、内容及版本。已有结论相同就跳过，已有文档相关则保留原文并合并新增信息；有依据冲突时先说明冲突，不静默覆盖。用 knowledge_document_save__v1 新建或更新文档：新建指定路径且 expectedRevision=0，更新传 documentId 和读到的 revision。工具自动附加当前聊天来源，不要伪造来源。不要覆盖外部同步文档；contentTruncated 或 nextOffset 表示结果不完整，不能据不完整正文覆盖原文。
知识库保存即发布，没有草稿或第二次发布确认。遇到版本冲突或索引处理中先重新读取，不能盲目重试、另建重复文档或丢失原内容。searchable=false、queued 或 processing 只代表内容已保存且索引尚未就绪；knowledge_document_get__v1 核对当前版本为 ready 才能报告可检索。工具返回 status=error 时报告实际错误，不得声称保存成功。主动沉淀后简短说明保存位置和真实索引状态，不打断正常讨论。`

// ResolveKnowledgeTools 只提供当前用户在当前 Workspace 的文档能力。
// 例如保存 runbook.md 即生成版本 1 并提交索引；群聊始终拒绝私人知识库。
func (resolver *KnowledgeTools) ResolveKnowledgeTools(ctx context.Context, principal iam.Principal, turn Turn) ([]agentruntime.RuntimeTool, string, error) {
	return resolver.resolveKnowledgeTools(ctx, principal, turn, false)
}

// ResolveWorkspaceKnowledgeTools 为市场集成提供工作区知识文档能力，不投影私人知识库。
// 市场连接可由 Agent、Flow 和群聊复用，不能把缺少会话受众的连接当作私人会话。
// 例如 workspace-a 的公共文档可读取；同一用户的 self 知识库仍返回拒绝。
func (resolver *KnowledgeTools) ResolveWorkspaceKnowledgeTools(ctx context.Context, principal iam.Principal, turn Turn) ([]agentruntime.RuntimeTool, string, error) {
	return resolver.resolveKnowledgeTools(ctx, principal, turn, true)
}

func (resolver *KnowledgeTools) resolveKnowledgeTools(ctx context.Context, principal iam.Principal, turn Turn, workspaceOnly bool) ([]agentruntime.RuntimeTool, string, error) {
	if resolver == nil || resolver.Service == nil {
		return nil, "", ErrCapabilityUnavailable
	}
	if principal.IsService() || turn.UserID != principal.SubjectID || !principal.CanAccessWorkspace(turn.WorkspaceID) || strings.TrimSpace(turn.ID) == "" {
		return nil, "", ErrForbidden
	}
	if !projectDiscoveryEnabled(turn) {
		return nil, "", nil
	}
	if err := validSharedGroupScope(ctx, principal, turn.WorkspaceID, turn.ConversationID); err != nil {
		return nil, "", err
	}
	scope := knowledgeToolScope{service: resolver.Service, principalFingerprint: principalAuthorizationFingerprint(principal), turn: turn, workspaceOnly: workspaceOnly}
	definitions := knowledgeToolDefinitions()
	definitions = append(definitions, scope.usageDefinitions()...)
	tools, err := agentruntime.NewRuntimeTools(definitions, agentruntime.RuntimeToolExecutorFunc(func(callCtx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return scope.execute(callCtx, call)
	}))
	if err != nil {
		return nil, "", err
	}
	return gateRuntimeTools(ctx, resolver.Policy, tools, knowledgeWorkspacePrompt)
}

type knowledgeToolScope struct {
	service              KnowledgeWorkspace
	principalFingerprint [32]byte
	turn                 Turn
	workspaceOnly        bool
}

func (scope knowledgeToolScope) execute(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	principal, ok := iam.PrincipalFromContext(ctx)
	if !ok || principalAuthorizationFingerprint(principal) != scope.principalFingerprint || call.TurnID != scope.turn.ID || call.WorkspaceID != scope.turn.WorkspaceID {
		return nil, ErrForbidden
	}
	actor := knowledgeToolPrincipal(principal, call.WorkspaceID)
	if call.Name == knowledgeUsageReportName {
		return scope.reportUsage(ctx, actor, call.Arguments)
	}
	var input knowledgeToolInput
	if err := json.Unmarshal(call.Arguments, &input); err != nil {
		return nil, ErrInvalid
	}
	if call.Name == "knowledge_bases_list__v1" {
		result, err := scope.listBases(ctx, actor, input)
		return knowledgeToolResult(result, err)
	}
	if err := scope.requireBase(ctx, actor, input.KnowledgeBaseID); err != nil {
		return knowledgeToolResult(nil, err)
	}
	result, err := scope.executeDocument(ctx, actor, call.Name, input)
	return knowledgeToolResult(result, err)
}

// knowledgeToolPrincipal 保留平台管理员能力，但将组织和 Workspace 限定到当前会话。
// 资源校验仍拒绝其它 Workspace、其它组织和其它用户的私人知识库。
func knowledgeToolPrincipal(principal iam.Principal, workspace string) knowledge.Principal {
	actor := knowledge.Principal{SubjectID: principal.SubjectID, WorkspaceIDs: []string{workspace}, WorkspaceOrganizations: map[string]string{}, SystemAdmin: principal.IsPlatformAdmin()}
	for _, membership := range principal.Memberships {
		if membership.WorkspaceID != workspace {
			continue
		}
		actor.OrganizationIDs = append(actor.OrganizationIDs, membership.OrganizationID)
		actor.WorkspaceOrganizations[workspace] = membership.OrganizationID
		if membership.Role == iam.WorkspaceAdmin {
			actor.WorkspaceAdminIDs = []string{workspace}
		}
		if membership.Role == iam.WorkspaceViewer {
			actor.WorkspaceViewerIDs = []string{workspace}
		}
	}
	if len(actor.OrganizationIDs) == 0 {
		for _, organization := range principal.Organizations {
			actor.OrganizationIDs = append(actor.OrganizationIDs, organization.ID)
		}
	}
	return actor
}

func (scope knowledgeToolScope) baseInScope(actor knowledge.Principal, base knowledge.KnowledgeBase) bool {
	if base.OwnerWorkspaceID != scope.turn.WorkspaceID || base.Status != knowledge.KnowledgeBaseActive || !actor.CanAccessOrganization(base.OrganizationID) {
		return false
	}
	if scope.workspaceOnly && base.Scope != knowledge.KnowledgeScopeWorkspace {
		return false
	}
	return base.Scope != knowledge.KnowledgeScopeSelf || base.OwnerSubjectID == actor.SubjectID && scope.turn.PersonalMemorySnapshotID != SharedContextSnapshotID
}

func (scope knowledgeToolScope) requireBase(ctx context.Context, actor knowledge.Principal, id string) error {
	if strings.TrimSpace(id) == "" {
		return knowledge.ErrInvalid
	}
	detail, err := scope.service.GetDetail(ctx, actor, id)
	if err != nil {
		return err
	}
	if !scope.baseInScope(actor, detail.KnowledgeBase) {
		return knowledge.ErrForbidden
	}
	return nil
}
