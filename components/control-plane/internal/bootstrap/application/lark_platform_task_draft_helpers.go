package application

import (
	"errors"
	"strings"

	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	executioncore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

type larkDraftCheck struct {
	label string
	done  bool
}

// larkDraftChecklist 列出创建前必须完成的项；需求描述与知识库至少一项，与 Console 表单一致。
func larkDraftChecklist(draft botchannel.TaskDraft) []larkDraftCheck {
	checks := []larkDraftCheck{
		{larkFieldTitle.label(), strings.TrimSpace(draft.Title) != ""},
		{"需求描述（或至少一个知识库）", strings.TrimSpace(draft.Requirement) != "" || len(draft.KnowledgeBaseIDs) > 0},
		{larkFieldGit.label(), draft.GitConnectorID != ""},
		{larkFieldRepository.label(), draft.Repository != ""},
		{larkFieldBranch.label(), draft.BaseBranch != ""},
		{larkFieldFlow.label(), draft.FlowID != "" && draft.FlowVersion != ""},
	}
	for _, spec := range draft.FlowInputSpecs {
		if spec.Required && spec.Name != larkDraftRepositoryInput {
			checks = append(checks, larkDraftCheck{"Flow 参数 " + spec.Name, strings.TrimSpace(draft.FlowInputs[spec.Name]) != ""})
		}
	}
	return append(checks, larkDraftCheck{larkFieldModel.label(), draft.ModelRef != nil})
}

func larkDraftMissing(draft botchannel.TaskDraft) []string {
	var missing []string
	for _, check := range larkDraftChecklist(draft) {
		if !check.done {
			missing = append(missing, check.label)
		}
	}
	return missing
}

// larkTaskCreationError 把已知的创建拒绝转为可展示指引；依赖故障原样返回，交由渠道重试。
func larkTaskCreationError(err error) error {
	if invalidInput, ok := errors.AsType[*flowregistry.InputValidationError](err); ok {
		return rejectDraft("Flow 参数 %s 未通过服务端校验，请修改后重新 /run。", invalidInput.Input)
	}
	if rejection := larkPolicyCreationError(err); rejection != nil {
		return rejection
	}
	if rejection := larkCredentialCreationError(err); rejection != nil {
		return rejection
	}
	return err
}

func larkPolicyCreationError(err error) error {
	switch {
	case errors.Is(err, taskcontract.ErrTaskCreationConflict):
		return rejectDraft("该草稿修订号已提交过不同内容，请修改草稿后重新 /run。")
	case errors.Is(err, taskpolicy.ErrForbidden), errors.Is(err, llmgateway.ErrForbidden), errors.Is(err, gitconnector.ErrForbidden), errors.Is(err, knowledge.ErrForbidden):
		return rejectDraft("你没有在该 Workspace 创建此 Task 的权限，请在 SkyMythos 控制台检查成员与资源授权。")
	case errors.Is(err, taskpolicy.ErrOrganizationInactive):
		return rejectDraft("该 Workspace 所属组织已停用，不能创建 Task。")
	case errors.Is(err, taskpolicy.ErrDisabled):
		return rejectDraft("所选模型已被 Workspace 策略禁用，请使用 /draft model 更换。")
	case errors.Is(err, taskpolicy.ErrTokenExhausted), errors.Is(err, taskpolicy.ErrCostExhausted):
		return rejectDraft("Workspace 本月模型额度已用尽，请联系管理员。")
	default:
		return nil
	}
}

func larkCredentialCreationError(err error) error {
	switch {
	case errors.Is(err, llmgateway.ErrSecretUnavailable), errors.Is(err, llmgateway.ErrNotFound), errors.Is(err, llmgateway.ErrInvalid):
		return rejectDraft("所选模型当前不可用。%s", larkDraftModelGuidance)
	case errors.Is(err, gitconnector.ErrSecretUnavailable), errors.Is(err, gitconnector.ErrNotFound), errors.Is(err, gitconnector.ErrRemoteUnauthorized):
		return rejectDraft("所选仓库没有可用的 Git 授权。%s", larkDraftGitGuidance)
	case errors.Is(err, gitconnector.ErrRevisionConflict):
		return rejectDraft("Git 服务或授权刚刚变更，请重新发送 /run 确认。")
	case errors.Is(err, executioncore.ErrInvalidIntent), errors.Is(err, taskcontract.ErrUnsupportedFlow), errors.Is(err, gitconnector.ErrInvalid), errors.Is(err, flowregistry.ErrNotFound):
		return rejectDraft("草稿未通过服务端校验，请检查仓库、分支、Flow 与参数后重新 /run。")
	default:
		return nil
	}
}

// larkDraftSourceError 把候选读取的凭据与权限失败转为 Console 指引；其他故障原样返回。
func larkDraftSourceError(err error, field larkDraftField) error {
	switch {
	case errors.Is(err, gitconnector.ErrSecretUnavailable), errors.Is(err, gitconnector.ErrRemoteUnauthorized):
		return rejectDraft("无法使用你的 Git 授权读取%s。%s", field.label(), larkDraftGitGuidance)
	case errors.Is(err, gitconnector.ErrNotFound):
		return rejectDraft("所选 Git 服务已停用或不存在，请重新选择：/draft git。")
	case errors.Is(err, llmgateway.ErrSecretUnavailable):
		return rejectDraft("%s", larkDraftModelGuidance)
	case errors.Is(err, gitconnector.ErrForbidden), errors.Is(err, llmgateway.ErrForbidden), errors.Is(err, knowledge.ErrForbidden), errors.Is(err, iam.ErrForbidden), errors.Is(err, conversation.ErrForbidden):
		return rejectDraft("你没有读取%s候选的权限，请在 SkyMythos 控制台检查授权。", field.label())
	}
	return err
}

func larkInputTypeHint(inputType string) string {
	switch strings.ToLower(strings.TrimSpace(inputType)) {
	case "boolean", "bool":
		return " true 或 false"
	case "integer", "int":
		return "十进制整数"
	case "number", "float":
		return "有限数字"
	case "object":
		return "合法的 JSON 对象"
	case "array":
		return "合法的 JSON 数组"
	case "json":
		return "合法的 JSON"
	}
	return "有效的 " + emptyAs(inputType, "string") + " 值"
}

func (option larkDraftOption) matchesKeyword(keyword string) bool {
	if strings.Contains(strings.ToLower(option.Value), keyword) || strings.Contains(strings.ToLower(option.Label), keyword) {
		return true
	}
	for _, alias := range option.Aliases {
		if strings.Contains(strings.ToLower(alias), keyword) {
			return true
		}
	}
	return false
}

// resolveDraftOption 先按 Value 精确匹配，再按别名不区分大小写地唯一匹配；
// 找不到或匹配到多个候选时返回 *larkDraftChoiceError，不猜测目标。
func resolveDraftOption(field larkDraftField, options []larkDraftOption, value string) (larkDraftOption, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return larkDraftOption{}, &larkDraftChoiceError{Field: field, Input: value}
	}
	for _, option := range options {
		if option.Value == value {
			return option, nil
		}
	}
	var matched []larkDraftOption
	for _, option := range options {
		for _, alias := range option.Aliases {
			if alias != "" && strings.EqualFold(alias, value) {
				matched = append(matched, option)
				break
			}
		}
	}
	if len(matched) != 1 {
		return larkDraftOption{}, &larkDraftChoiceError{Field: field, Input: value}
	}
	return matched[0], nil
}

func repositoryOptions(repositories []larkDraftRepository) []larkDraftOption {
	options := make([]larkDraftOption, 0, len(repositories))
	for _, repository := range repositories {
		label := repository.FullName
		if repository.Private {
			label += " · Private"
		}
		options = append(options, larkDraftOption{Value: repository.CloneURL, Label: label, Aliases: []string{repository.FullName}})
	}
	return options
}

func flowOptions(flows []larkDraftFlow) []larkDraftOption {
	options := make([]larkDraftOption, 0, len(flows))
	for _, flow := range flows {
		label := emptyAs(flow.Title, flow.ID)
		if flow.ID != larkDraftIntelligentFlow {
			label += " · v" + flow.LatestVersion
		}
		options = append(options, larkDraftOption{Value: flow.ID, Label: label, Aliases: []string{flow.Title}})
	}
	return options
}

func findDraftFlow(flows []larkDraftFlow, id string) (larkDraftFlow, bool) {
	for _, flow := range flows {
		if flow.ID == id {
			return flow, true
		}
	}
	return larkDraftFlow{}, false
}

func (flow larkDraftFlow) release(version string) (larkDraftFlowRelease, bool) {
	for _, release := range flow.Releases {
		if release.Version == version {
			return release, true
		}
	}
	return larkDraftFlowRelease{}, false
}

func findDraftInput(inputs []botchannel.TaskDraftInput, name string) (botchannel.TaskDraftInput, bool) {
	for _, input := range inputs {
		if input.Name == name {
			return input, true
		}
	}
	return botchannel.TaskDraftInput{}, false
}

func larkDraftInputSpec(draft botchannel.TaskDraft, name string) (botchannel.TaskDraftInput, bool) {
	return findDraftInput(draft.FlowInputSpecs, name)
}

func appendCleared(cleared []string, previous string, field larkDraftField) []string {
	if previous == "" {
		return cleared
	}
	return append(cleared, field.label())
}
