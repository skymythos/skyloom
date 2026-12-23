package assetlibrary

import (
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	binding "github.com/SkyMythos-ai/fusion-harness/contracts/valuebinding/v1"
)

// validateMCPBindings 校验显式绑定，旧字符串仍走旧模板规则，不猜字符串种类。
func validateMCPBindings(name string, source api.Source) (api.Source, error) {
	bindings := source.ParameterBindings
	if bindings == nil {
		return source, nil
	}
	projected := source
	projected.ParameterBindings = nil
	var err error
	projected.Headers, err = projectMCPBindingMap(name, "headers", source.Headers, bindings.Headers)
	if err != nil {
		return api.Source{}, err
	}
	projected.Query, err = projectMCPBindingMap(name, "query", source.Query, bindings.Query)
	if err != nil {
		return api.Source{}, err
	}
	projected.Env, err = projectMCPBindingMap(name, "env", source.Env, bindings.Env)
	if err != nil {
		return api.Source{}, err
	}
	projected.Args, err = projectMCPArguments(name, source.Args, bindings.Args)
	return projected, err
}
func projectMCPBindingMap(name, location string, legacy map[string]string, typed map[string]binding.Value) (map[string]string, error) {
	if len(typed)+len(legacy) > 64 {
		return nil, ErrInvalid
	}
	values := map[string]string{}
	seen := map[string]bool{}
	for key, value := range legacy {
		values[key] = value
		seen[canonicalMCPParameter(location, key)] = true
	}
	for key, value := range typed {
		if seen[canonicalMCPParameter(location, key)] || !validMCPParameterName(location, key) {
			return nil, ErrInvalid
		}
		if err := validateTypedMCPValue(name, value, location != "env"); err != nil {
			return nil, err
		}
		seen[canonicalMCPParameter(location, key)] = true
		values[key] = "{{artifact.BINDING}}"
	}
	return values, nil
}
func canonicalMCPParameter(location, key string) string {
	if location == "headers" {
		return strings.ToLower(key)
	}
	return key
}
func validMCPParameterName(location, key string) bool {
	switch location {
	case "headers":
		return mcpHeaderNamePattern.MatchString(key)
	case "query":
		return validMCPQueryName(key)
	case "env":
		return mcpVariableNamePattern.MatchString(key)
	default:
		return false
	}
}
func validateTypedMCPValue(name string, value binding.Value, bounded bool) error {
	if value.Validate(false) != nil {
		return ErrInvalid
	}
	if value.Kind == "literal" {
		return validateMCPLiteral(*value.Value, bounded)
	}
	suffix, ok := strings.CutPrefix(value.Key, binding.MCPPrefix(name))
	if !ok || !binding.ValidKey(suffix) {
		return ErrInvalid
	}
	return nil
}
func validateMCPLiteral(value string, bounded bool) error {
	if !bounded {
		return nil
	}
	if value == "" || len(value) > 8192 || strings.ContainsAny(value, "\r\n") {
		return ErrInvalid
	}
	return nil
}
func projectMCPArguments(name string, legacy []string, typed []binding.Value) ([]string, error) {
	if len(typed) > 0 && len(legacy) > 0 {
		return nil, ErrInvalid
	}
	result := append([]string(nil), legacy...)
	for _, value := range typed {
		if value.Kind != "literal" {
			return nil, ErrInvalid
		}
		if err := validateTypedMCPValue(name, value, false); err != nil {
			return nil, err
		}
		result = append(result, *value.Value)
	}
	return result, nil
}
