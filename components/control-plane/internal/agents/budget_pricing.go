package agentsservice

import (
	"context"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// CodeBudgetPricing 表示流程设置了预算，但节点用到的模型没有价格，Worker 无法按预算计费。
const CodeBudgetPricing = "budget_model_pricing"

// checkBudgetPricing 在流程设置了预算时，要求节点用到的每个模型都有价格。Worker 用同一条规则
// 拒绝冻结请求，所以发布和创建 Run 时提前拒绝，并报告节点和模型。
func checkBudgetPricing(def automation.Definition, bindings []automation.ModelBinding) error {
	if def.Policy == nil || def.Policy.BudgetUSD <= 0 {
		return nil
	}
	run := automation.Run{Models: bindings}
	for _, node := range def.Graph.WorkNodes {
		for _, ref := range automation.NodeModels(node) {
			binding, ok := run.ModelBinding(ref, node.RuntimeID)
			if ref != "" && (!ok || !binding.Pricing.Available()) {
				return refuse(CodeBudgetPricing, node.ID, ref)
			}
		}
	}
	return nil
}

// checkBudget 为发布和试运行按当前网关绑定模型，再检查预算的价格要求。没有配置 ModelCredentials
// 或模型不能使用时不在这里拒绝：创建 Run 时 admitModels 会拒绝。
func (s *Service) checkBudget(ctx context.Context, def automation.Definition) error {
	if s.Credentials == nil || def.Policy == nil || def.Policy.BudgetUSD <= 0 {
		return nil
	}
	bindings, err := s.bindModels(ctx, def)
	if modelRefusal(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return checkBudgetPricing(def, bindings)
}
