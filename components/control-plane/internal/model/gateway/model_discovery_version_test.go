package llmgateway

import (
	"reflect"
	"strings"
	"testing"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func TestVersionedGatewayCatalogDoesNotDependOnPublicHostname(t *testing.T) {
	const model = `{"id":"local-model","context_window":32768,"max_output_tokens":4096,"capabilities":{"chat_completions":true,"responses":false},"billing_unit":"per_1m_tokens","pricing_headline":{"input_usd_per_1m":0.5,"output_usd_per_1m":2}}`
	for _, version := range []string{"ai-gateway.v1", "ai-gateway.v2", "", "other.v1"} {
		t.Run(version, func(t *testing.T) {
			payload := `{"catalog_version":"` + version + `","data":[` + model + `]}`
			models, err := decodeModelCatalog(strings.NewReader(payload), "http://maas-gateway.internal/v1/models")
			if err != nil || len(models) != 1 {
				t.Fatalf("catalog length=%d, error=%v", len(models), err)
			}
			got := models[0]
			if version != "ai-gateway.v1" {
				if !reflect.DeepEqual(got, DiscoveredModel{ModelID: "local-model"}) {
					t.Fatalf("unnegotiated extension accepted: %+v", got)
				}
				return
			}
			if got.ContextWindowTokens != 32768 || got.MaxOutputTokens != 4096 || !reflect.DeepEqual(got.SupportedProtocols, []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIChatCompletions}) {
				t.Fatalf("versioned metadata lost: %+v", got)
			}
			if got.Pricing == nil || got.Pricing.Input != 0.5 || got.Pricing.Output != 2 {
				t.Fatalf("versioned prices lost: %+v", got.Pricing)
			}
		})
	}
}
