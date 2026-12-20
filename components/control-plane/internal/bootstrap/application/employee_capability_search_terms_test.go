package application

import (
	"context"
	"testing"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
)

func TestSearchEmployeeCapabilitiesRegistryUsesMarketplaceSearchTerms(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		query string
		cap   capabilityregistry.Capability
		want  bool
	}{
		{name: "Chinese synonym", query: "天气", cap: publishedEmployeeSearchCapability("weather", "天气查询"), want: true},
		{name: "Chinese non synonym", query: "气象", cap: publishedEmployeeSearchCapability("weather", "天气查询")},
		{name: "case insensitive", query: "WEATHER", cap: publishedEmployeeSearchCapability("weather", "Forecast"), want: true},
		{name: "punctuation separators", query: "forecast，天气/API|rain", cap: publishedEmployeeSearchCapability("weather", "天气查询"), want: true},
		{name: "any query term", query: "missing weather", cap: publishedEmployeeSearchCapability("weather", "Forecast"), want: true},
		{name: "hyphen is retained", query: "weather-alert", cap: publishedEmployeeSearchCapability("weather", "Alert")},
		{name: "underscore is retained", query: "api_tool", cap: publishedEmployeeSearchCapability("api", "Tool")},
		{name: "no terms match", query: "missing absent", cap: publishedEmployeeSearchCapability("weather", "Forecast")},
		{name: "separators only", query: " ,，、/|+;； ", cap: publishedEmployeeSearchCapability("weather", "Forecast")},
		{name: "deprecated candidate stays hidden", query: "retired", cap: deprecatedEmployeeSearchCapability("retired-weather", "Retired weather")},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			catalog := newEmployeeCapabilityCatalog(employeeSearchRegistry(test.cap), nil)
			values, err := catalog.SearchEmployeeCapabilities(context.Background(), employeeCapabilityTestPrincipal(), workspaceagent.EmployeeCapabilitySearchRequest{
				WorkspaceID: employeeCapabilityTestWorkspace,
				Kind:        "skill",
				Query:       test.query,
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := len(values) == 1; got != test.want {
				t.Fatalf("query %q returned %#v; want match=%v", test.query, values, test.want)
			}
			if test.want && values[0].Name != test.cap.Name {
				t.Fatalf("candidate = %#v, want %q", values[0], test.cap.Name)
			}
		})
	}
}

func publishedEmployeeSearchCapability(name, displayName string) capabilityregistry.Capability {
	return capabilityregistry.Capability{
		Kind: capabilityregistry.KindSkill, Name: name, DisplayName: displayName,
		Scope: capabilityregistry.ScopeWorkspace, WorkspaceID: employeeCapabilityTestWorkspace,
		Tags:     map[string]string{"latest": "1.0.0"},
		Releases: []capabilityregistry.Release{{Version: "1.0.0", SHA256: employeeCapabilityTestHex('a')}},
	}
}

func deprecatedEmployeeSearchCapability(name, displayName string) capabilityregistry.Capability {
	capability := publishedEmployeeSearchCapability(name, displayName)
	capability.Releases[0].DeprecatedAt = employeeCapabilityTestDeprecatedAt()
	return capability
}

func employeeSearchRegistry(capability capabilityregistry.Capability) *employeeCapabilityRegistryFake {
	release := capability.Releases[0]
	return &employeeCapabilityRegistryFake{
		capabilities: []capabilityregistry.Capability{capability},
		locks: map[string]capabilityregistry.CapabilityLock{
			employeeCapabilityRegistryKey(capability.Kind, capability.Name, release.Version): {
				Kind: capability.Kind, Name: capability.Name, Version: release.Version,
				Scope: capability.Scope, WorkspaceID: capability.WorkspaceID, SHA256: release.SHA256,
			},
		},
	}
}
