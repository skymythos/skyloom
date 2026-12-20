package flowregistry

import (
	"errors"
	"strings"
	"testing"
)

func TestValidateReleaseInputsUsesPublishedSchemaAndReturnsActionableError(t *testing.T) {
	optional := false
	definition := Definition{
		Draft: &Draft{Spec: Spec{Inputs: map[string]InputDefinition{"draft_only": {Type: "string"}}}},
		Releases: []Release{{Version: "1.2.3", Spec: Spec{Inputs: map[string]InputDefinition{
			"request": {Type: "markdown"},
			"confirm": {Type: "boolean", Required: &optional},
		}}}},
	}
	if err := ValidateReleaseInputs(definition, "1.2.3", map[string]string{"request": "ship it", "confirm": "true"}); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name, input, expected, reason string
		values                        map[string]string
	}{
		{name: "missing required", input: "request", expected: "markdown", reason: "required", values: map[string]string{}},
		{name: "invalid primitive", input: "confirm", expected: "boolean", reason: "true or false", values: map[string]string{"request": "ship it", "confirm": "yes"}},
		{name: "unknown input", input: "draft_only", expected: "no value", reason: "not declared", values: map[string]string{"request": "ship it", "draft_only": "draft"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := ValidateReleaseInputs(definition, "1.2.3", test.values)
			var validationErr *InputValidationError
			if !errors.As(err, &validationErr) || validationErr.Input != test.input || validationErr.Expected != test.expected || !strings.Contains(validationErr.Reason, test.reason) {
				t.Fatalf("ValidateReleaseInputs() error = %#v, want input=%q expected=%q reason~%q", err, test.input, test.expected, test.reason)
			}
		})
	}
	if err := ValidateReleaseInputs(definition, "9.9.9", nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown release error = %v, want %v", err, ErrNotFound)
	}
}
