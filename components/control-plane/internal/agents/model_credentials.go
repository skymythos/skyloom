package agentsservice

import (
	"context"
	"errors"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// 派发和恢复时模型凭据的拒绝原因。dispatch 用它们让 Run 失败，recovery 用它们拒绝恢复。
const (
	// CodeModelUnusable 表示 Run 冻结的凭据版本不可用：版本不存在、来源已删除或解密失败。
	CodeModelUnusable = "model_credential_unavailable"
	// CodeModelBindingChanged 表示网关中已经没有冻结的模型，或者模型的 ModelID 或协议已经变化。
	CodeModelBindingChanged = "model_binding_changed"
)

var (
	// ErrModelCredential 是 ModelCredentials 在凭据不可用时返回的错误。
	ErrModelCredential = errors.New("model credential is unavailable")
	// ErrModelBindingChanged 是 ModelCredentials 在网关中找不到冻结的模型时返回的错误。
	ErrModelBindingChanged = errors.New("model binding changed")
)

// ModelCredentials 从平台 LLM 网关解析流程的模型凭据。计费来源始终是流程所在工作区。
// 工作区未配置密钥时拒绝执行，不使用个人或平台密钥。
//
// Bind 按当前版本冻结一个模型，不返回密钥。Resolve 按绑定冻结的来源和版本解析凭据；
// 返回值中的身份字段（ModelID、Protocol 等）取自当前网关，调用方用它检查绑定是否变化。
// 两者在凭据不可用时返回 ErrModelCredential，在模型不存在时返回 ErrModelBindingChanged，
// 其他错误表示依赖暂时不可用。
type ModelCredentials interface {
	Bind(ctx context.Context, workspaceID, ref, runtimeID string) (automation.ModelBinding, error)
	Resolve(ctx context.Context, workspaceID string, binding automation.ModelBinding) (automation.ModelCredential, error)
}

// modelRefusal 报告错误是否表示模型不能按冻结的身份使用，而不是依赖暂时不可用。
func modelRefusal(err error) bool {
	return errors.Is(err, ErrModelCredential) || errors.Is(err, ErrModelBindingChanged)
}

// bindModels 为定义用到的全部模型冻结当前的绑定。没有配置 ModelCredentials 时返回 nil，
// 派发时 modelCredentials 拒绝用到模型的 Run。
func (s *Service) bindModels(ctx context.Context, def automation.Definition) ([]automation.ModelBinding, error) {
	if s.Credentials == nil {
		return nil, nil
	}
	bindings := []automation.ModelBinding{}
	seen := map[[2]string]bool{}
	for _, node := range def.Graph.WorkNodes {
		for _, ref := range automation.NodeModels(node) {
			if ref == "" {
				continue
			}
			key := [2]string{ref, node.RuntimeID}
			if seen[key] {
				continue
			}
			binding, err := s.Credentials.Bind(ctx, def.WorkspaceID, ref, node.RuntimeID)
			if err != nil {
				return nil, err
			}
			bindings = append(bindings, binding)
			seen[key] = true
		}
	}
	if len(bindings) == 0 {
		return nil, nil
	}
	return bindings, nil
}

// admitModels 在创建 Run 时冻结模型绑定。模型不能使用时返回 ErrForbidden，与发布时的模型检查一致。
func (s *Service) admitModels(ctx context.Context, def automation.Definition) ([]automation.ModelBinding, error) {
	bindings, err := s.bindModels(ctx, def)
	if modelRefusal(err) {
		if errors.Is(err, ErrModelCredential) {
			return nil, ErrModelCredential
		}
		return nil, ErrForbidden
	}
	if err == nil && s.Credentials != nil {
		err = checkBudgetPricing(def, bindings)
	}
	return bindings, err
}

// modelCredentials 为派发或恢复解析 Run 冻结的全部模型凭据。Worker 没有自己的模型配置，
// 所以定义用到的每个模型都必须有凭据，否则以 CodeModelUnusable 拒绝。
//
// Run 必须有完整的冻结绑定，只解析绑定的来源和版本，缺失时拒绝执行。
func (s *Service) modelCredentials(ctx context.Context, run *automation.Run, def automation.Definition) ([]automation.ModelCredential, error) {
	refs := automation.DefinitionModels(def)
	if len(refs) == 0 {
		return nil, nil
	}
	if s.Credentials == nil {
		return nil, refuse(CodeModelUnusable, "", refs[0])
	}
	if err := automation.CheckModelBindings(def, run.Models); err != nil {
		return nil, refuse(CodeModelBindingChanged, "", "")
	}
	credentials := make([]automation.ModelCredential, 0, len(run.Models))
	for _, binding := range run.Models {
		credential, err := s.resolveModel(ctx, run.WorkspaceID, binding)
		if err != nil {
			return nil, err
		}
		credentials = append(credentials, credential)
	}
	return credentials, nil
}

// resolveModel 按冻结的绑定解析一个凭据。当前网关中模型的 ModelID 或协议与绑定不同时拒绝。
// 下发的凭据保留冻结的身份和价格，只取当前的端点和冻结版本的密钥。
func (s *Service) resolveModel(ctx context.Context, workspace string, binding automation.ModelBinding) (automation.ModelCredential, error) {
	current, err := s.Credentials.Resolve(ctx, workspace, binding)
	switch {
	case errors.Is(err, ErrModelBindingChanged):
		return automation.ModelCredential{}, refuse(CodeModelBindingChanged, "", binding.Ref)
	case errors.Is(err, ErrModelCredential):
		return automation.ModelCredential{}, refuse(CodeModelUnusable, "", binding.Ref)
	case err != nil:
		return automation.ModelCredential{}, err
	}
	if current.ModelID != binding.ModelID || current.Protocol != binding.Protocol {
		return automation.ModelCredential{}, refuse(CodeModelBindingChanged, "", binding.Ref)
	}
	return automation.ModelCredential{ModelBinding: binding, BaseURL: current.BaseURL, Secret: current.Secret}, nil
}
