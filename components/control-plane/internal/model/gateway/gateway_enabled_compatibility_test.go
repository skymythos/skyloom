package llmgateway

import "testing"

func TestLegacySavePreservesDisabledGatewayUntilExplicitlyEnabled(t *testing.T) {
	for _, backend := range []string{"file", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			registry := fileRegistry(t)
			if backend == "postgres" {
				registry = postgresRegistry(t)
			}
			ctx := frozenAdmin(t)
			gateway, err := registry.Save(ctx, SaveRequest{Gateway: testGateway()})
			if err != nil || !gatewayEnabled(gateway) {
				t.Fatalf("new gateway missing enabled default: %+v, %v", gateway, err)
			}
			disabled := false
			gateway.Enabled = &disabled
			gateway, err = registry.Save(ctx, SaveRequest{Gateway: gateway, ExpectedRevision: gateway.Revision})
			if err != nil {
				t.Fatal(err)
			}
			gateway.Enabled = nil
			gateway.Name = "Legacy client rename"
			gateway, err = registry.Save(ctx, SaveRequest{Gateway: gateway, ExpectedRevision: gateway.Revision})
			if err != nil || gatewayEnabled(gateway) {
				t.Fatalf("omitted enabled revived gateway: %+v, %v", gateway, err)
			}
			available, err := registry.ListAvailable(ctx)
			if err != nil || len(available) != 0 {
				t.Fatalf("legacy save exposed disabled models: %+v, %v", available, err)
			}
			enabled := true
			gateway.Enabled = &enabled
			gateway, err = registry.Save(ctx, SaveRequest{Gateway: gateway, ExpectedRevision: gateway.Revision})
			if err != nil || !gatewayEnabled(gateway) {
				t.Fatalf("explicit enable failed: %+v, %v", gateway, err)
			}
		})
	}
}
