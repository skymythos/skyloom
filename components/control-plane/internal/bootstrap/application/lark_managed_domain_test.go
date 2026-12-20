package application

import (
	"testing"

	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
)

func TestLarkAPIDomainHonorsOpenBaseURLOverride(t *testing.T) {
	cases := []struct {
		name     string
		override string
		region   enterpriseconnector.ProviderRegion
		provider string
		want     string
	}{
		{"feishu default", "", enterpriseconnector.ProviderRegionFeishu, "feishu", "https://open.feishu.cn"},
		{"lark region default", "", enterpriseconnector.ProviderRegionLark, "lark", "https://open.larksuite.com"},
		{"lark provider without region default", "", "", "lark", "https://open.larksuite.com"},
		{"override for feishu", "http://fake-lark:8080/", enterpriseconnector.ProviderRegionFeishu, "feishu", "http://fake-lark:8080"},
		{"override for lark", "http://fake-lark:8080", enterpriseconnector.ProviderRegionLark, "lark", "http://fake-lark:8080"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(enterpriseconnector.OpenBaseURLEnv, tc.override)
			if got := larkAPIDomain(tc.region, tc.provider); got != tc.want {
				t.Fatalf("larkAPIDomain=%q, want %q", got, tc.want)
			}
		})
	}
}
