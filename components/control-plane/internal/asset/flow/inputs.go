package flowregistry

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// InputValidationError identifies the exact published Flow input contract
// violation so transports can return an actionable error without exposing
// unrelated task-creation internals.
type InputValidationError struct {
	Input    string
	Expected string
	Reason   string
}

func (e *InputValidationError) Error() string {
	return fmt.Sprintf("Flow input %q expected %s: %s", e.Input, e.Expected, e.Reason)
}

// ValidateReleaseInputs validates caller values against one immutable,
// published Flow release. Draft schemas deliberately have no authority over
// execution inputs.
func ValidateReleaseInputs(definition Definition, version string, values map[string]string) error {
	version = strings.TrimSpace(version)
	for index := range definition.Releases {
		release := definition.Releases[index]
		if release.Version == version {
			return ValidateInputs(release.Spec.Inputs, values)
		}
	}
	return fmt.Errorf("%w: published Flow release %q", ErrNotFound, version)
}

// ValidateInputs validates the string wire representation used by Task and
// Serverless APIs. Unknown inputs are rejected; required defaults to true.
// Domain-specific types such as markdown and git-ref remain strings, while
// primitive JSON-shaped types get syntax validation before provisioning.
func ValidateInputs(definitions map[string]InputDefinition, values map[string]string) error {
	valueNames := make([]string, 0, len(values))
	for name := range values {
		valueNames = append(valueNames, name)
	}
	sort.Strings(valueNames)
	for _, name := range valueNames {
		if _, declared := definitions[name]; !declared {
			return &InputValidationError{Input: name, Expected: "no value", Reason: "input is not declared by the published Flow release"}
		}
	}

	definitionNames := make([]string, 0, len(definitions))
	for name := range definitions {
		definitionNames = append(definitionNames, name)
	}
	sort.Strings(definitionNames)
	for _, name := range definitionNames {
		definition := definitions[name]
		expected := strings.TrimSpace(definition.Type)
		value, supplied := values[name]
		value = strings.TrimSpace(value)
		required := definition.Required == nil || *definition.Required
		if !supplied || value == "" {
			if required {
				return &InputValidationError{Input: name, Expected: expected, Reason: "a non-empty value is required"}
			}
			continue
		}
		if reason := invalidInputReason(expected, value); reason != "" {
			return &InputValidationError{Input: name, Expected: expected, Reason: reason}
		}
	}
	return nil
}

func invalidInputReason(expected, value string) string {
	normalized := strings.ToLower(expected)
	switch normalized {
	case "boolean", "bool":
		if value != "true" && value != "false" {
			return "value must be true or false"
		}
	case "integer", "int":
		if _, err := strconv.ParseInt(value, 10, 64); err != nil {
			return "value must be a base-10 integer"
		}
	case "number", "float":
		parsed, err := strconv.ParseFloat(value, 64)
		if err != nil || math.IsInf(parsed, 0) || math.IsNaN(parsed) {
			return "value must be a finite number"
		}
	case "json", "object", "array":
		var decoded any
		if json.Unmarshal([]byte(value), &decoded) != nil {
			return "value must be valid JSON"
		}
		if normalized == "object" {
			if _, ok := decoded.(map[string]any); !ok {
				return "value must be a JSON object"
			}
		}
		if normalized == "array" {
			if _, ok := decoded.([]any); !ok {
				return "value must be a JSON array"
			}
		}
	}
	return ""
}
