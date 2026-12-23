package assetlibrary

import (
	"encoding/json"

	workflowartifact "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/authoring/artifact"
	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
)

// 市场只发布通过领域校验的模板；导入执行库仍需在那里解析依赖和冻结配置。
// releaseValidators 在发布时检查内容和资产名称、版本的关系。没有列出的类型不检查。
var releaseValidators = map[Kind]func(name, version string, content json.RawMessage) error{
	KindFlow:     validateFlowRelease,
	KindWorkNode: validateWorkNodeRelease,
	KindSkill:    validatePackageRelease,
	KindCLI:      validatePackageRelease,
}

func validateTemplateRelease(kind Kind, name, version string, content json.RawMessage) error {
	if validate := releaseValidators[kind]; validate != nil {
		return validate(name, version, content)
	}
	return nil
}

func validateFlowRelease(name, version string, content json.RawMessage) error {
	value, err := workflowartifact.ParseFlow(content)
	if err != nil || value.Name != name || value.SuggestedVersion != version || !flowregistry.ValidateSpec(value.Spec) {
		return ErrInvalid
	}
	return nil
}

func validateWorkNodeRelease(name, version string, content json.RawMessage) error {
	value, err := workflowartifact.ParseWorkNode(content)
	if err != nil || value.Name != name || value.SuggestedVersion != version {
		return ErrInvalid
	}
	return nil
}
