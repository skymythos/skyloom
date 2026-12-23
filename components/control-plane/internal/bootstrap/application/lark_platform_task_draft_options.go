package application

import (
	"context"
	"errors"
	"strings"

	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func (drafts *larkTaskDrafts) choose(ctx context.Context, principal iam.Principal, draft *botchannel.TaskDraft, field larkDraftField, value string) (larkDraftOption, error) {
	options, _, err := drafts.options(ctx, principal, draft, field)
	if err != nil {
		return larkDraftOption{}, err
	}
	option, err := resolveDraftOption(field, options, value)
	if err != nil {
		return larkDraftOption{}, err
	}
	if option.Blocked != "" {
		return larkDraftOption{}, rejectDraft("%s", option.Blocked)
	}
	return option, nil
}

// options 读取字段的实时候选；前置字段缺失返回 *larkDraftRejection。
func (drafts *larkTaskDrafts) options(ctx context.Context, principal iam.Principal, draft *botchannel.TaskDraft, field larkDraftField) ([]larkDraftOption, string, error) {
	switch field {
	case larkFieldKnowledge:
		options, err := drafts.catalog.KnowledgeBases(ctx, principal)
		if err != nil {
			return options, "当前没有你可访问且已发布内容的知识库。", larkDraftSourceError(err, field)
		}
		return options, "当前没有你可访问且已发布内容的知识库。", nil
	case larkFieldGit:
		return drafts.gitOptions(ctx, principal)
	case larkFieldRepository:
		return drafts.repositoryFieldOptions(ctx, principal, draft)
	case larkFieldBranch:
		return drafts.branchOptions(ctx, principal, draft)
	case larkFieldFlow:
		flows, err := drafts.flows(ctx, principal, draft.WorkspaceID)
		return flowOptions(flows), "", err
	case larkFieldVersion:
		return drafts.versionOptions(ctx, principal, draft)
	case larkFieldModel:
		return drafts.modelOptions(ctx, principal, draft)
	case larkFieldInput:
		return nil, "", rejectDraft("Flow 参数没有候选，请使用 /draft input <参数名> <值> 填写。")
	default:
		return nil, "", rejectDraft("%s没有候选，请直接填写。", field.label())
	}
}

func (drafts *larkTaskDrafts) gitOptions(ctx context.Context, principal iam.Principal) ([]larkDraftOption, string, error) {
	connectors, err := drafts.catalog.GitConnectors(ctx, principal)
	if err != nil {
		return nil, "", larkDraftSourceError(err, larkFieldGit)
	}
	options := make([]larkDraftOption, 0, len(connectors))
	authorized := false
	for _, connector := range connectors {
		option := larkDraftOption{Value: connector.ID, Label: emptyAs(connector.Name, connector.ID), Aliases: []string{connector.Name}}
		if !connector.Authorized {
			option.Blocked = "尚未授权 Git 服务 " + option.Label + "。" + larkDraftGitGuidance
		}
		authorized = authorized || connector.Authorized
		options = append(options, option)
	}
	notice := ""
	if len(connectors) == 0 {
		notice = "平台尚未启用 Git 服务，请联系管理员。"
	} else if !authorized {
		notice = larkDraftGitGuidance
	}
	return options, notice, nil
}

func (drafts *larkTaskDrafts) repositoryFieldOptions(ctx context.Context, principal iam.Principal, draft *botchannel.TaskDraft) ([]larkDraftOption, string, error) {
	if draft.GitConnectorID == "" {
		return nil, "", rejectDraft("请先选择 Git 服务：/draft git。")
	}
	repositories, err := drafts.catalog.Repositories(ctx, principal, draft.GitConnectorID)
	if err != nil {
		return nil, "", larkDraftSourceError(err, larkFieldRepository)
	}
	return repositoryOptions(repositories), "所选 Git 服务下没有你可访问的仓库。", nil
}

func (drafts *larkTaskDrafts) branchOptions(ctx context.Context, principal iam.Principal, draft *botchannel.TaskDraft) ([]larkDraftOption, string, error) {
	if draft.Repository == "" {
		return nil, "", rejectDraft("请先选择代码仓库：/draft repo。")
	}
	branches, err := drafts.catalog.Branches(ctx, principal, draft.GitConnectorID, draft.RepositoryName)
	if err != nil {
		return nil, "", larkDraftSourceError(err, larkFieldBranch)
	}
	options := make([]larkDraftOption, 0, len(branches))
	for _, branch := range branches {
		options = append(options, larkDraftOption{Value: branch, Label: branch})
	}
	return options, "所选仓库没有可用分支。", nil
}

func (drafts *larkTaskDrafts) versionOptions(ctx context.Context, principal iam.Principal, draft *botchannel.TaskDraft) ([]larkDraftOption, string, error) {
	if draft.FlowID == larkDraftIntelligentFlow {
		return nil, "", rejectDraft("智能编排没有可选版本。")
	}
	flows, err := drafts.flows(ctx, principal, draft.WorkspaceID)
	if err != nil {
		return nil, "", err
	}
	flow, ok := findDraftFlow(flows, draft.FlowID)
	if !ok {
		return nil, "", rejectDraft("所选 Flow 已不可用，请重新选择：/draft flow。")
	}
	options := make([]larkDraftOption, 0, len(flow.Releases))
	for _, release := range flow.Releases {
		label := release.Version
		if release.Version == flow.LatestVersion {
			label += "（latest）"
		}
		options = append(options, larkDraftOption{Value: release.Version, Label: label})
	}
	return options, "", nil
}

func (drafts *larkTaskDrafts) modelOptions(ctx context.Context, principal iam.Principal, draft *botchannel.TaskDraft) ([]larkDraftOption, string, error) {
	release, err := drafts.currentRelease(ctx, principal, draft)
	if err != nil {
		return nil, "", err
	}
	models, err := drafts.catalog.Models(ctx, principal, draft.WorkspaceID)
	if err != nil {
		return nil, "", larkDraftSourceError(err, larkFieldModel)
	}
	options := make([]larkDraftOption, 0, len(models))
	configured := false
	for _, model := range models {
		if !release.accepts(model.Protocol) {
			continue
		}
		option := larkDraftOption{Value: model.GatewayID + "/" + model.Model, Label: model.Model + " · " + emptyAs(model.GatewayName, model.GatewayID), Aliases: []string{model.Model}}
		if !model.CredentialConfigured {
			option.Blocked = "尚未配置模型服务 " + emptyAs(model.GatewayName, model.GatewayID) + " 的个人 API Key。" + larkDraftModelGuidance
		}
		configured = configured || model.CredentialConfigured
		options = append(options, option)
	}
	return options, modelOptionsNotice(len(models), len(options), configured), nil
}

func modelOptionsNotice(totalModels, acceptedCount int, configured bool) string {
	switch {
	case totalModels == 0:
		return "当前没有可用模型，请联系管理员发布模型并检查 Workspace 使用权限。"
	case acceptedCount == 0:
		return "当前模型都不支持所选 Flow 的运行时，请更换 Flow 或联系管理员。"
	case !configured:
		return larkDraftModelGuidance
	default:
		return ""
	}
}

// flows 返回智能编排与当前 Workspace 已发布的 Flow；智能编排不限制模型协议且没有参数。
func (drafts *larkTaskDrafts) flows(ctx context.Context, principal iam.Principal, workspaceID string) ([]larkDraftFlow, error) {
	published, err := drafts.catalog.Flows(ctx, principal, workspaceID)
	if err != nil {
		return nil, larkDraftSourceError(err, larkFieldFlow)
	}
	intelligent := larkDraftFlow{ID: larkDraftIntelligentFlow, Title: "智能编排", LatestVersion: larkDraftIntelligentVersion, Releases: []larkDraftFlowRelease{{Version: larkDraftIntelligentVersion}}}
	return append([]larkDraftFlow{intelligent}, published...), nil
}

func (drafts *larkTaskDrafts) release(ctx context.Context, principal iam.Principal, workspaceID, flowID, version string) (larkDraftFlowRelease, error) {
	flows, err := drafts.flows(ctx, principal, workspaceID)
	if err != nil {
		return larkDraftFlowRelease{}, err
	}
	flow, ok := findDraftFlow(flows, flowID)
	if !ok {
		return larkDraftFlowRelease{}, rejectDraft("所选 Flow 已不可用，请重新选择：/draft flow。")
	}
	release, ok := flow.release(version)
	if !ok {
		return larkDraftFlowRelease{}, rejectDraft("所选 Flow 版本已不可用，请重新选择：/draft version。")
	}
	return release, nil
}

func (drafts *larkTaskDrafts) currentRelease(ctx context.Context, principal iam.Principal, draft *botchannel.TaskDraft) (larkDraftFlowRelease, error) {
	if draft.FlowID == "" {
		return larkDraftFlowRelease{}, rejectDraft("请先选择 Flow：/draft flow。")
	}
	return drafts.release(ctx, principal, draft.WorkspaceID, draft.FlowID, draft.FlowVersion)
}

// reselectModel 在 Flow 或版本变化后重算模型候选：清空不再兼容的模型，模型为空时按规则预选。
func (drafts *larkTaskDrafts) reselectModel(ctx context.Context, principal iam.Principal, draft *botchannel.TaskDraft, release larkDraftFlowRelease, update *larkDraftUpdate) error {
	if err := drafts.dropIncompatibleModel(ctx, principal, draft, release, update); err != nil {
		return err
	}
	drafts.preselectModel(ctx, principal, draft, update)
	return nil
}

// preselectGit 在尚未选择 Git 服务时选中第一个已启用且本人已授权的服务。
// 候选顺序与 Console 列表一致：平台目录按连接器 ID 升序，再过滤出已启用与已授权。
// 预选是尽力而为：候选读取失败只追加说明，不阻断打开草稿。
func (drafts *larkTaskDrafts) preselectGit(ctx context.Context, principal iam.Principal, draft *botchannel.TaskDraft, update *larkDraftUpdate) {
	if draft.GitConnectorID != "" {
		return
	}
	options, _, err := drafts.options(ctx, principal, draft, larkFieldGit)
	if err != nil {
		update.Notes = append(update.Notes, "暂时无法读取 Git 服务候选，请使用 /draft git 手动选择。")
		return
	}
	for _, option := range options {
		if option.Blocked != "" {
			continue
		}
		draft.GitConnectorID = option.Value
		update.Notes = append(update.Notes, "已默认选中 Git 服务 "+option.Label+"（第一个已授权的服务）。")
		return
	}
}

// preselectModel 只在尚未选择模型时，选中第一个已配置个人凭据且与所选 Flow 版本兼容的模型。
// 候选顺序与 Console 模型列表一致：网关按平台目录顺序，同一网关内按模型名升序，
// 先经 Workspace 模型策略过滤。没有可用模型或读取失败时保持未选择。
func (drafts *larkTaskDrafts) preselectModel(ctx context.Context, principal iam.Principal, draft *botchannel.TaskDraft, update *larkDraftUpdate) {
	if draft.ModelRef != nil || draft.FlowID == "" {
		return
	}
	options, _, err := drafts.options(ctx, principal, draft, larkFieldModel)
	if err != nil {
		update.Notes = append(update.Notes, "暂时无法读取模型候选，请使用 /draft model 手动选择。")
		return
	}
	for _, option := range options {
		if option.Blocked != "" {
			continue
		}
		gatewayID, model, _ := strings.Cut(option.Value, "/")
		draft.ModelRef = &imgateway.ModelRef{GatewayID: gatewayID, Model: model}
		update.Notes = append(update.Notes, "已默认选中模型 "+option.Label+"（第一个可用且兼容的模型）。")
		return
	}
}

func (drafts *larkTaskDrafts) dropIncompatibleModel(ctx context.Context, principal iam.Principal, draft *botchannel.TaskDraft, release larkDraftFlowRelease, update *larkDraftUpdate) error {
	if draft.ModelRef == nil || !release.Constrained {
		return nil
	}
	models, err := drafts.catalog.Models(ctx, principal, draft.WorkspaceID)
	if err != nil {
		return larkDraftSourceError(err, larkFieldModel)
	}
	for _, model := range models {
		if model.GatewayID == draft.ModelRef.GatewayID && model.Model == draft.ModelRef.Model && release.accepts(model.Protocol) {
			return nil
		}
	}
	draft.ModelRef = nil
	update.Cleared = append(update.Cleared, larkFieldModel.label())
	return nil
}

// validate 在展示确认摘要前按实时候选重新校验每个选择值与 Flow 参数。
func (drafts *larkTaskDrafts) validate(ctx context.Context, principal iam.Principal, draft *botchannel.TaskDraft) error {
	for _, id := range draft.KnowledgeBaseIDs {
		if err := drafts.requireOption(ctx, principal, draft, larkFieldKnowledge, id); err != nil {
			return err
		}
	}
	selected := []struct {
		field larkDraftField
		value string
	}{
		{larkFieldGit, draft.GitConnectorID},
		{larkFieldRepository, draft.Repository},
		{larkFieldBranch, draft.BaseBranch},
		{larkFieldFlow, draft.FlowID},
		{larkFieldModel, draft.ModelRef.GatewayID + "/" + draft.ModelRef.Model},
	}
	for _, item := range selected {
		if err := drafts.requireOption(ctx, principal, draft, item.field, item.value); err != nil {
			return err
		}
	}
	release, err := drafts.currentRelease(ctx, principal, draft)
	if err != nil {
		return err
	}
	definitions := make(map[string]flowregistry.InputDefinition, len(release.Inputs))
	for _, input := range release.Inputs {
		required := input.Required
		definitions[input.Name] = flowregistry.InputDefinition{Type: input.Type, Required: &required}
	}
	if err := flowregistry.ValidateInputs(definitions, larkDraftFlowInputs(*draft)); err != nil {
		if invalid, ok := errors.AsType[*flowregistry.InputValidationError](err); ok {
			return rejectDraft("Flow 参数 %s 无效或缺失，请使用 /draft input %s <值> 修改。", invalid.Input, invalid.Input)
		}
		return err
	}
	return nil
}

func (drafts *larkTaskDrafts) requireOption(ctx context.Context, principal iam.Principal, draft *botchannel.TaskDraft, field larkDraftField, value string) error {
	options, _, err := drafts.options(ctx, principal, draft, field)
	if err != nil {
		return err
	}
	for _, option := range options {
		if option.Value != value {
			continue
		}
		if option.Blocked != "" {
			return rejectDraft("%s", option.Blocked)
		}
		return nil
	}
	return rejectDraft("所选%s已不可用，请重新选择：/draft %s。", field.label(), field)
}

// larkDraftCreateRequest 按 Console 创建表单的格式构造请求：需求写成 inline PRD 文档，
// repository 参数等于所选仓库 cloneURL，执行目标留空即沙盒池。
func larkDraftCreateRequest(principal iam.Principal, draft botchannel.TaskDraft) taskcontract.CreateRequest {
	documents := []taskcontract.TaskDocument{}
	if requirement := strings.TrimSpace(draft.Requirement); requirement != "" {
		documents = append(documents, taskcontract.TaskDocument{Kind: "prd", Title: "Task requirement", Source: "Direct input", Version: "inline-v1", Content: requirement})
	}
	request := taskcontract.CreateRequest{
		IdempotencyKey: larkDraftIdempotencyKey(draft.ID, draft.Revision),
		WorkspaceID:    draft.WorkspaceID, Title: strings.TrimSpace(draft.Title),
		FlowID: draft.FlowID, FlowVersion: draft.FlowVersion,
		GitConnectorID: draft.GitConnectorID, Repository: draft.Repository, BaseBranch: draft.BaseBranch,
		FlowInputs: larkDraftFlowInputs(draft), Documents: documents, WorkItems: []taskcontract.WorkItem{},
		KnowledgeBaseIDs: append([]string(nil), draft.KnowledgeBaseIDs...),
		CreatedByUserID:  principal.SubjectID,
	}
	if draft.ModelRef != nil {
		request.ModelRef = taskcontract.ModelRef{GatewayID: draft.ModelRef.GatewayID, Model: draft.ModelRef.Model}
	}
	return request
}

// larkDraftFlowInputs 只输出所选 Release 声明且非空的参数；repository 由仓库派生。
func larkDraftFlowInputs(draft botchannel.TaskDraft) map[string]string {
	values := map[string]string{}
	for _, spec := range draft.FlowInputSpecs {
		value := strings.TrimSpace(draft.FlowInputs[spec.Name])
		if spec.Name == larkDraftRepositoryInput {
			value = draft.Repository
		}
		if value != "" {
			values[spec.Name] = value
		}
	}
	if len(values) == 0 {
		return nil
	}
	return values
}
