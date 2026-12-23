package agentsservice

import (
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// budgetDefinition 返回设置了预算的定义。
func budgetDefinition() automation.Definition {
	def := definition()
	def.Policy = &automation.Policy{BudgetUSD: 3}
	return def
}

// 设置了预算时，节点的主模型和备用模型都必须有价格；没有预算时不检查。
func TestCheckBudgetPricing(t *testing.T) {
	priced := automation.ModelBinding{Ref: "gateway::model", Pricing: automation.PricingSnapshot{Prices: automation.PricingRates{Input: 1}}}
	unpriced := automation.ModelBinding{Ref: "gateway::model"}
	if err := checkBudgetPricing(definition(), nil); err != nil {
		t.Fatal("no budget", err)
	}
	if err := checkBudgetPricing(budgetDefinition(), []automation.ModelBinding{priced}); err != nil {
		t.Fatal("priced", err)
	}
	refusal, ok := errors.AsType[*AdmissionError](checkBudgetPricing(budgetDefinition(), []automation.ModelBinding{unpriced}))
	if !ok || refusal.Code != CodeBudgetPricing || refusal.NodeID != "agent" || refusal.Detail != "gateway::model" || !errors.Is(refusal, ErrInvalid) {
		t.Fatalf("unpriced: %+v", refusal)
	}
	pool := budgetDefinition()
	pool.Graph.WorkNodes[0].ModelMode, pool.Graph.WorkNodes[0].FallbackModel = "pool", "gateway::fallback"
	refusal, ok = errors.AsType[*AdmissionError](checkBudgetPricing(pool, []automation.ModelBinding{priced}))
	if !ok || refusal.Detail != "gateway::fallback" {
		t.Fatalf("fallback: %+v", refusal)
	}
}

// 发布前的检查按当前网关绑定模型：没有价格时拒绝；模型不能使用时留给创建 Run 时拒绝；依赖故障原样返回。
func TestCheckRefusesBudgetWithoutPricing(t *testing.T) {
	service, _, _, credentials := credentialFixture(t)
	p := principal(iam.WorkspaceMember)
	if _, err := service.Check(t.Context(), p, budgetDefinition()); err != nil {
		t.Fatal("priced", err)
	}
	credentials.unpriced = true
	if _, err := service.Check(t.Context(), p, definition()); err != nil {
		t.Fatal("no budget", err)
	}
	if _, err := service.Check(t.Context(), p, budgetDefinition()); !isAdmission(err, CodeBudgetPricing) {
		t.Fatal("unpriced", err)
	}
	credentials.bindErr = ErrModelCredential
	if _, err := service.Check(t.Context(), p, budgetDefinition()); err != nil {
		t.Fatal("unusable model", err)
	}
	outage := errors.New("database down")
	credentials.bindErr = outage
	if _, err := service.Check(t.Context(), p, budgetDefinition()); !errors.Is(err, outage) {
		t.Fatal("outage", err)
	}
}

// 已发布的 revision 设置了预算而模型没有价格时，不创建 Run。
func TestInvokeRefusesBudgetWithoutPricing(t *testing.T) {
	service, store, _, credentials := credentialFixture(t)
	def := budgetDefinition()
	def.Revision = 1
	revision, err := automation.Freeze(def, nil)
	if err != nil {
		t.Fatal(err)
	}
	store.definition, store.revision = def, revision
	credentials.unpriced = true
	if _, err = service.invokeDirect(t.Context(), principal(iam.WorkspaceMember), "w", "cowork-definition", 1, map[string]any{"value": "a"}, "key", nil); !isAdmission(err, CodeBudgetPricing) {
		t.Fatal(err)
	}
	if store.run.ID != "" {
		t.Fatalf("run created: %+v", store.run)
	}
}

func isAdmission(err error, code string) bool {
	refusal, ok := errors.AsType[*AdmissionError](err)
	return ok && refusal.Code == code
}
