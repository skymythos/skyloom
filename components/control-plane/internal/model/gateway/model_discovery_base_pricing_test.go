package llmgateway

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

// 真实目录同时含单位枚举、空阶梯标记、同价缓存别名和分时折扣。
// 持久化后按基础价估算三个桶，不把分时折扣或缓存别名重复计入。
func TestApiGoBaseCatalogPricingPersistsAndEstimates(t *testing.T) {
	body, err := os.ReadFile("testdata/apigo-deepseek-catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	models, err := decodeModelCatalog(bytes.NewReader(body), "https://api.apigo.ai/v1/models")
	want := &llmcost.Prices{Input: 0.3, Output: 1.2, CacheRead: 0.03}
	if err != nil || len(models) != 1 || !reflect.DeepEqual(models[0].Pricing, want) {
		t.Fatalf("catalog = %+v, %v; want base prices %+v", models, err, want)
	}
	config := Config{Path: filepath.Join(t.TempDir(), "gateway.json"), EncryptionKey: testKey()}
	registry, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	admin := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}})
	gateway := testGateway()
	model := gateway.Models["coding"]
	model.ModelID, model.Pricing = models[0].ModelID, *models[0].Pricing
	gateway.Models["coding"] = model
	saved, err := registry.Save(admin, SaveRequest{Gateway: gateway})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = registry.SetPlatform(admin, SetPlatformCredentialRequest{GatewayID: saved.ID, APIKey: "fixture-secret"}); err != nil {
		t.Fatal(err)
	}
	registry, err = New(config)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := registry.ResolvePlatformModel(t.Context(), ModelRef{GatewayID: saved.ID, Model: "coding"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	cost := llmcost.Estimate(llmcost.Usage{Input: 1_000_000, Output: 1_000_000, CacheRead: 1_000_000}, resolved.Pricing)
	if !cost.Available || cost.Source != "catalog_inferred" || cost.TotalUSD != 1.53 || cost.ReleaseID != "openai-prod@1/coding" {
		t.Fatalf("base price cost = %+v", cost)
	}
}
