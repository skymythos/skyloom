package mcpgateway_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"testing"

	mcpgateway "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	binding "github.com/SkyMythos-ai/fusion-harness/contracts/valuebinding/v1"
)

func fixed(value string) binding.Value { return binding.Value{Kind: "literal", Value: &value} }

func TestRenderBindingsMergesLocationsWithoutChangingSavedDefinition(t *testing.T) {
	source := mcpgateway.Source{
		URL: "https://weather.example.test/mcp", Headers: map[string]string{"X-Legacy": "old-header"},
		Query: map[string]string{"legacy": "old-query"}, Env: map[string]string{"LANG": "zh-CN"},
		ParameterBindings: &mcpgateway.ParameterBindings{
			Headers: map[string]binding.Value{"Authorization": {Kind: "envRef", Key: "WEATHER_TOKEN"}},
			Query:   map[string]binding.Value{"mode": fixed("{{env.LITERAL_QUERY}}")},
			Env:     map[string]binding.Value{"API_KEY": {Kind: "envRef", Key: "WEATHER_API_KEY"}},
			Args:    []binding.Value{fixed("--tenant"), fixed("{{artifact.LITERAL_ARG}}")},
		},
	}
	before, err := json.Marshal(source)
	if err != nil {
		t.Fatal(err)
	}
	var resolved []string
	result, err := source.RenderParameterBindings(func(key string) (string, error) {
		resolved = append(resolved, key)
		return "resolved:" + key, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(result.Headers, map[string]string{"X-Legacy": "old-header", "Authorization": "resolved:WEATHER_TOKEN"}) ||
		!reflect.DeepEqual(result.Query, map[string]string{"legacy": "old-query", "mode": "{{env.LITERAL_QUERY}}"}) ||
		!reflect.DeepEqual(result.Env, map[string]string{"LANG": "zh-CN", "API_KEY": "resolved:WEATHER_API_KEY"}) ||
		!reflect.DeepEqual(result.Args, []string{"--tenant", "{{artifact.LITERAL_ARG}}"}) || result.ParameterBindings != nil {
		t.Fatalf("unexpected runtime source: %#v", result)
	}
	sort.Strings(resolved)
	if !reflect.DeepEqual(resolved, []string{"WEATHER_API_KEY", "WEATHER_TOKEN"}) {
		t.Fatalf("literal values invoked resolver: %v", resolved)
	}
	result.Headers["X-Legacy"], result.Query["legacy"], result.Env["LANG"] = "changed", "changed", "changed"
	after, err := json.Marshal(source)
	if err != nil || string(after) != string(before) {
		t.Fatalf("render mutated saved definition: %s, %v", after, err)
	}
}

func TestRenderBindingArgumentsPreservesOrderAndResolverData(t *testing.T) {
	source := mcpgateway.Source{ParameterBindings: &mcpgateway.ParameterBindings{Args: []binding.Value{
		fixed("--target"), {Kind: "envRef", Key: "MCP_TARGET"}, fixed("{{env.NOT_A_REFERENCE}}"),
	}}}
	result, err := source.RenderParameterBindings(func(key string) (string, error) {
		if key != "MCP_TARGET" {
			t.Fatalf("unexpected dependency %q", key)
		}
		return "{{artifact.NOT_RECURSIVE}}\"\n<&>", nil
	})
	if err != nil || !reflect.DeepEqual(result.Args, []string{"--target", "{{artifact.NOT_RECURSIVE}}\"\n<&>", "{{env.NOT_A_REFERENCE}}"}) {
		t.Fatalf("argv changed order or interpreted resolved content: %#v, %v", result.Args, err)
	}
}

func TestRenderBindingsRejectsLegacyTypedAmbiguity(t *testing.T) {
	for _, source := range []mcpgateway.Source{
		{Headers: map[string]string{"Auth": "old"}, ParameterBindings: &mcpgateway.ParameterBindings{Headers: map[string]binding.Value{"Auth": fixed("new")}}},
		{Query: map[string]string{"token": "old"}, ParameterBindings: &mcpgateway.ParameterBindings{Query: map[string]binding.Value{"token": fixed("new")}}},
		{Env: map[string]string{"TOKEN": "old"}, ParameterBindings: &mcpgateway.ParameterBindings{Env: map[string]binding.Value{"TOKEN": fixed("new")}}},
		{Args: []string{"old"}, ParameterBindings: &mcpgateway.ParameterBindings{Args: []binding.Value{fixed("new")}}},
	} {
		result, err := source.RenderParameterBindings(nil)
		if !errors.Is(err, binding.ErrInvalid) || !reflect.DeepEqual(result, mcpgateway.Source{}) {
			t.Fatalf("ambiguous source returned partial runtime config: %#v, %v", result, err)
		}
	}
}

func TestRenderBindingsPropagatesResolutionAndValidationErrors(t *testing.T) {
	failure := errors.New("resolver unavailable")
	cases := []struct {
		name     string
		bindings mcpgateway.ParameterBindings
		resolver func(string) (string, error)
		want     error
	}{
		{"unresolved-query", mcpgateway.ParameterBindings{Query: map[string]binding.Value{"token": {Kind: "envRef", Key: "MCP_TOKEN"}}}, nil, mcpgateway.ErrUnresolvedBinding},
		{"failed-env", mcpgateway.ParameterBindings{Env: map[string]binding.Value{"TOKEN": {Kind: "envRef", Key: "MCP_TOKEN"}}}, func(string) (string, error) { return "", failure }, failure},
		{"failed-argument", mcpgateway.ParameterBindings{Args: []binding.Value{{Kind: "envRef", Key: "MCP_TOKEN"}}}, func(string) (string, error) { return "", failure }, failure},
		{"unknown-kind", mcpgateway.ParameterBindings{Headers: map[string]binding.Value{"Auth": {Kind: "vault", Key: "MCP_TOKEN"}}}, nil, binding.ErrInvalid},
		{"omitted-literal", mcpgateway.ParameterBindings{Query: map[string]binding.Value{"token": {Kind: "literal", Secret: true}}}, nil, binding.ErrInvalid},
		{"invalid-argument", mcpgateway.ParameterBindings{Args: []binding.Value{{Kind: "envRef", Key: "bad-key"}}}, nil, binding.ErrInvalid},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			source := mcpgateway.Source{URL: "https://example.test", Headers: map[string]string{"legacy": "preserved"}, ParameterBindings: &test.bindings}
			result, err := source.RenderParameterBindings(test.resolver)
			if !errors.Is(err, test.want) || !reflect.DeepEqual(result, mcpgateway.Source{}) {
				t.Fatalf("error lost or partial runtime source exposed: %#v, %v", result, err)
			}
		})
	}
}

func TestEnvironmentDependenciesDeduplicateBindingsAndRejectFullKeyCollision(t *testing.T) {
	content := json.RawMessage(`{"mcpServers":{"weather":{"headers":{"old":"{{artifact.OLD}}"},"parameterBindings":{"headers":{"token":{"kind":"envRef","key":"WEATHER_API_KEY"}},"query":{"token":{"kind":"envRef","key":"WEATHER_API_KEY"},"literal":{"kind":"literal","value":"{{env.IGNORED}}"}},"env":{"REGION":{"kind":"envRef","key":"WEATHER_REGION"}},"args":[{"kind":"envRef","key":"WEATHER_TARGET"}]}},"legacy":{"url":"https://example.test"}}}`)
	keys, err := mcpgateway.MCPEnvironmentKeys(content)
	if err != nil || !reflect.DeepEqual(keys, []string{"WEATHER_API_KEY", "WEATHER_REGION", "WEATHER_TARGET"}) {
		t.Fatalf("dependency mismatch: %v, %v", keys, err)
	}
	owners := map[string]string{}
	if err := mcpgateway.CheckEnvironmentKeyOwnership(owners, "asset-weather", keys); err != nil {
		t.Fatal(err)
	}
	collision := binding.MCPPrefix("weather-api") + "KEY"
	var conflict *mcpgateway.EnvironmentKeyConflict
	if err := mcpgateway.CheckEnvironmentKeyOwnership(owners, "asset-weather-api", []string{collision}); !errors.As(err, &conflict) || conflict.Key != "WEATHER_API_KEY" {
		t.Fatalf("full-key collision not reported: %v", err)
	}
	if _, err := mcpgateway.MCPEnvironmentKeys(json.RawMessage(`{"mcpServers":[]}`)); err == nil {
		t.Fatal("invalid server list silently became an empty dependency set")
	}
}
