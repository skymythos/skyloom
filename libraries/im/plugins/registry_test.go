package im

import (
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func TestRegistryExposesOnlyImplementedProviderCapabilities(t *testing.T) {
	registry, err := NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, provider := range []string{"feishu", "lark", "slack", "wecom", "dingtalk"} {
		t.Run(provider, func(t *testing.T) {
			capabilities, found := registry.Capabilities(provider)
			if !found || !imgateway.SupportsGroupCollection(provider) {
				t.Fatal("provider missing from production registry or shared collection")
			}
			if provider == "wecom" || provider == "dingtalk" {
				if capabilities.GroupMessages != imgateway.CoverageMentionsOnly || capabilities.Threads || capabilities.Actions != (provider == "wecom") || capabilities.Streaming || capabilities.Files {
					t.Fatal("new provider advertised unsupported capability")
				}
			} else if capabilities.GroupMessages != imgateway.CoverageSubscribedMessages || !capabilities.Threads || !capabilities.MessageUpdates {
				t.Fatal("native provider capability regressed")
			}
			if _, err := registry.Open(imgateway.AdapterConfig{Provider: provider}); err == nil {
				t.Fatal("incomplete credentials opened a provider")
			}
		})
	}
	if _, err := registry.Open(imgateway.AdapterConfig{Provider: "unknown"}); !errors.Is(err, imgateway.ErrNotFound) {
		t.Fatal("unknown provider did not fail closed", err)
	}
}
