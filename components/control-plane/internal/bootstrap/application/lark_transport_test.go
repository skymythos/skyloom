package application

import (
	"context"
	"errors"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/chatbridge"
	implugins "github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	larkplugin "github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins/lark"
)

func managedTransportConfig() imgateway.AdapterConfig {
	return imgateway.AdapterConfig{Provider: "feishu", TenantID: "tenant", AppID: "app", AppSecret: "secret",
		HandleInbound:     func(context.Context, imgateway.InboundEvent) error { return nil },
		AuthorizeDelivery: func(context.Context, imgateway.Outbox) error { return nil },
	}
}

func TestManagedLarkTransportUsesLocalPluginWhenEndpointUnset(t *testing.T) {
	t.Setenv("FUSION_IM_TRANSPORT_ENDPOINT", "")
	adapter, err := chatbridge.OpenManagedLarkTransport(t.Context(), managedTransportConfig(), implugins.NewRegistry)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = adapter.Stop(t.Context()) }()
	if _, ok := adapter.(*larkplugin.SDKAdapter); !ok {
		t.Fatalf("local plugin replaced: %T", adapter)
	}
}

func TestManagedLarkTransportConfiguredEndpointDoesNotFallBack(t *testing.T) {
	t.Setenv("FUSION_IM_TRANSPORT_ENDPOINT", "http://configured-gateway:8085")
	t.Setenv("FUSION_IM_TRANSPORT_TOKEN", "")
	if _, err := chatbridge.OpenManagedLarkTransport(t.Context(), managedTransportConfig(), implugins.NewRegistry); !errors.Is(err, imgateway.ErrInvalid) {
		t.Fatal(err)
	}
}
