// Package artifactschema validates the deliberately small JSON Schema profile
// used by immutable Agent artifact contracts. It is not a general JSON Schema
// implementation; unsupported keywords fail closed when they are introduced.
package artifactschema

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
)

const schemaRoot = "contracts/artifactschema/"

//go:embed schemas/backend-tdd/*.json
var files embed.FS

// Content returns the exact, embedded bytes of a registered schema.
func Content(ref string) ([]byte, error) {
	path, err := schemaPath(ref)
	if err != nil {
		return nil, err
	}
	content, err := files.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read schema %q: %w", ref, err)
	}
	return content, nil
}

// Digest calculates a schema digest over the exact registered bytes.
func Digest(ref string) (string, error) {
	content, err := Content(ref)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(content)), nil
}

// Validate verifies that content is exactly one JSON value, that the frozen
// digest identifies the embedded schema, and that the value obeys the schema.
func Validate(ref, expectedDigest string, content []byte) error {
	schemaContent, err := Content(ref)
	if err != nil {
		return err
	}
	actualDigest := fmt.Sprintf("%x", sha256.Sum256(schemaContent))
	if expectedDigest != actualDigest {
		return fmt.Errorf("schema digest for %q does not match registered schema", ref)
	}
	schema, err := decodeOne(schemaContent)
	if err != nil {
		return fmt.Errorf("decode schema %q: %w", ref, err)
	}
	document, err := decodeOne(content)
	if err != nil {
		return fmt.Errorf("decode document: %w", err)
	}
	if err := validate(schema, document, "$"); err != nil {
		return fmt.Errorf("validate against %q: %w", ref, err)
	}
	return nil
}

func schemaPath(ref string) (string, error) {
	if !strings.HasPrefix(ref, schemaRoot) {
		return "", fmt.Errorf("schemaRef %q is outside the embedded registry", ref)
	}
	path := strings.TrimPrefix(ref, schemaRoot)
	if path == "" || strings.Contains(path, "..") || strings.HasPrefix(path, "/") {
		return "", fmt.Errorf("invalid schemaRef %q", ref)
	}
	return path, nil
}

func decodeOne(content []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, errors.New("must contain exactly one JSON value")
		}
		return nil, err
	}
	return value, nil
}

func validate(rawSchema, value any, path string) error {
	schema, ok := rawSchema.(map[string]any)
	if !ok {
		return errors.New("schema must be an object")
	}
	for keyword := range schema {
		switch keyword {
		case "$schema", "$id", "type", "additionalProperties", "required", "properties", "const", "enum", "minLength", "minimum", "pattern", "minItems", "items", "format":
		default:
			return fmt.Errorf("unsupported schema keyword %q", keyword)
		}
	}
	if expected, exists := schema["const"]; exists && !equalJSON(expected, value) {
		return fmt.Errorf("%s must equal %s", path, renderJSON(expected))
	}
	if enum, exists := schema["enum"]; exists {
		values, ok := enum.([]any)
		if !ok {
			return errors.New("enum must be an array")
		}
		matched := false
		for _, candidate := range values {
			matched = matched || equalJSON(candidate, value)
		}
		if !matched {
			return fmt.Errorf("%s is not an allowed value", path)
		}
	}
	if kind, exists := schema["type"]; exists {
		kindString, ok := kind.(string)
		if !ok {
			return errors.New("type must be a string")
		}
		if err := validateType(kindString, value, path); err != nil {
			return err
		}
	}

	switch typed := value.(type) {
	case map[string]any:
		if err := validateObject(schema, typed, path); err != nil {
			return err
		}
	case []any:
		if err := validateArray(schema, typed, path); err != nil {
			return err
		}
	case string:
		if err := validateString(schema, typed, path); err != nil {
			return err
		}
	case json.Number:
		if minimum, exists := schema["minimum"]; exists {
			want, ok := minimum.(json.Number)
			if !ok {
				return errors.New("minimum must be a number")
			}
			gotNumber, gotErr := typed.Float64()
			wantNumber, wantErr := want.Float64()
			if gotErr != nil || wantErr != nil || gotNumber < wantNumber {
				return fmt.Errorf("%s must be at least %s", path, want)
			}
		}
	}
	return nil
}

func validateType(kind string, value any, path string) error {
	matched := false
	switch kind {
	case "object":
		_, matched = value.(map[string]any)
	case "array":
		_, matched = value.([]any)
	case "string":
		_, matched = value.(string)
	case "boolean":
		_, matched = value.(bool)
	case "integer":
		if number, ok := value.(json.Number); ok {
			_, err := number.Int64()
			matched = err == nil
		}
	default:
		return fmt.Errorf("unsupported schema type %q", kind)
	}
	if !matched {
		return fmt.Errorf("%s must be a %s", path, kind)
	}
	return nil
}

func validateObject(schema map[string]any, object map[string]any, path string) error {
	if required, exists := schema["required"]; exists {
		fields, ok := required.([]any)
		if !ok {
			return errors.New("required must be an array")
		}
		for _, rawField := range fields {
			field, ok := rawField.(string)
			if !ok {
				return errors.New("required field must be a string")
			}
			if _, exists := object[field]; !exists {
				return fmt.Errorf("%s.%s is required", path, field)
			}
		}
	}
	properties := map[string]any{}
	if rawProperties, exists := schema["properties"]; exists {
		var ok bool
		properties, ok = rawProperties.(map[string]any)
		if !ok {
			return errors.New("properties must be an object")
		}
	}
	additional, hasAdditional := schema["additionalProperties"]
	for field, fieldValue := range object {
		if fieldSchema, known := properties[field]; known {
			if err := validate(fieldSchema, fieldValue, path+"."+field); err != nil {
				return err
			}
			continue
		}
		if !hasAdditional {
			continue
		}
		switch allowed := additional.(type) {
		case bool:
			if !allowed {
				return fmt.Errorf("%s has unknown property %q", path, field)
			}
		case map[string]any:
			if err := validate(allowed, fieldValue, path+"."+field); err != nil {
				return err
			}
		default:
			return errors.New("additionalProperties must be a boolean or object")
		}
	}
	return nil
}

func validateArray(schema map[string]any, values []any, path string) error {
	if rawMinItems, exists := schema["minItems"]; exists {
		minItems, ok := rawMinItems.(json.Number)
		if !ok {
			return errors.New("minItems must be an integer")
		}
		minimum, err := minItems.Int64()
		if err != nil || int64(len(values)) < minimum {
			return fmt.Errorf("%s must contain at least %d items", path, minimum)
		}
	}
	if itemSchema, exists := schema["items"]; exists {
		for index, item := range values {
			if err := validate(itemSchema, item, fmt.Sprintf("%s[%d]", path, index)); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateString(schema map[string]any, value, path string) error {
	if rawMinLength, exists := schema["minLength"]; exists {
		minLength, ok := rawMinLength.(json.Number)
		if !ok {
			return errors.New("minLength must be an integer")
		}
		minimum, err := minLength.Int64()
		if err != nil || int64(len(value)) < minimum {
			return fmt.Errorf("%s must be at least %d characters", path, minimum)
		}
	}
	if rawPattern, exists := schema["pattern"]; exists {
		pattern, ok := rawPattern.(string)
		if !ok {
			return errors.New("pattern must be a string")
		}
		re, err := regexp.Compile(pattern)
		if err != nil {
			return fmt.Errorf("compile pattern: %w", err)
		}
		if !re.MatchString(value) {
			return fmt.Errorf("%s does not match required pattern", path)
		}
	}
	if rawFormat, exists := schema["format"]; exists {
		format, ok := rawFormat.(string)
		if !ok {
			return errors.New("format must be a string")
		}
		switch format {
		case "date-time":
			if _, err := time.Parse(time.RFC3339, value); err != nil {
				return fmt.Errorf("%s must be an RFC3339 date-time", path)
			}
		default:
			return fmt.Errorf("unsupported string format %q", format)
		}
	}
	return nil
}

func equalJSON(left, right any) bool {
	return renderJSON(left) == renderJSON(right)
}

func renderJSON(value any) string {
	content, _ := json.Marshal(value)
	return string(content)
}
