package valuebinding_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	binding "github.com/SkyMythos-ai/fusion-harness/contracts/valuebinding/v1"
)

func TestValueJSONPreservesExplicitEmptyLiteralAndEnvironmentReference(t *testing.T) {
	for _, raw := range []string{`{"kind":"literal","value":""}`, `{"kind":"literal","value":"{{env.FIXED}}"}`, `{"kind":"envRef","key":"WEATHER_API_KEY","secret":true}`} {
		var value binding.Value
		if err := json.Unmarshal([]byte(raw), &value); err != nil {
			t.Fatal(err)
		}
		if err := value.Validate(false); err != nil {
			t.Fatalf("valid transport binding rejected: %s: %v", raw, err)
		}
		encoded, err := json.Marshal(value)
		if err != nil || string(encoded) != raw {
			t.Fatalf("kind or present empty value lost: %s, %v", encoded, err)
		}
	}
}

func TestOmittedSecretIsOnlyValidForRetentionNotRuntime(t *testing.T) {
	var retained binding.Value
	if err := json.Unmarshal([]byte(`{"kind":"literal","secret":true}`), &retained); err != nil {
		t.Fatal(err)
	}
	if retained.Value != nil || retained.Validate(true) != nil || !errors.Is(retained.Validate(false), binding.ErrInvalid) {
		t.Fatal("retained secret was converted to an executable empty literal")
	}
	var unknown binding.Value
	if err := json.Unmarshal([]byte(`{"kind":"default","key":"API_KEY"}`), &unknown); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(unknown.Validate(true), binding.ErrInvalid) {
		t.Fatal("retention option accepted an unknown binding kind")
	}
}

func TestValueRejectsMixedBranchesAndOversizedLiterals(t *testing.T) {
	literal := "fixed"
	large := strings.Repeat("x", 65537)
	for _, value := range []binding.Value{
		{Kind: "literal", Value: &literal, Key: "API_KEY"},
		{Kind: "envRef", Value: &literal, Key: "API_KEY"},
		{Kind: "envRef", Key: "personal.API_KEY"},
		{Kind: "envRef", Key: ""},
		{Kind: "literal", Value: &large},
	} {
		if !errors.Is(value.Validate(true), binding.ErrInvalid) || !errors.Is(value.Validate(false), binding.ErrInvalid) {
			t.Fatalf("invalid union accepted: kind=%q key=%q", value.Kind, value.Key)
		}
	}
}
