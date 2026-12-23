package operation

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

// inputProtocolCatalog 将输入合同作为测试前提；所有行为断言走公开 Prepare。
func inputProtocolCatalog(t *testing.T) *Catalog {
	t.Helper()
	raw := []byte(`{
      "components":{"schemas":{}},
      "operations":[
        {"operationId":"query","method":"GET","path":"/api/v1/test/query","executable":true,"readOnly":true,
         "parameters":[
           {"name":"workspaceId","required":true,"schema":{"type":"string","minLength":1}},
           {"name":"tags","explode":true,"schema":{"type":"array","items":{"type":"string"}}},
           {"name":"ids","explode":false,"schema":{"type":"array","items":{"type":"integer"}}},
           {"name":"labels","schema":{"type":"array","items":{"type":"string"}}},
           {"name":"active","schema":{"type":"boolean"}},
           {"name":"limit","schema":{"type":"integer","minimum":1}},
           {"name":"ratio","schema":{"type":"number"}},
           {"name":"rawNumber"},{"name":"free"},{"name":"untypedArray"}]},
        {"operationId":"write","method":"POST","path":"/api/v1/test/write","executable":true,"requestRequired":true,
         "requestSchema":{"type":"object","required":["name"],"properties":{"name":{"type":"string","minLength":1}},"additionalProperties":false}},
        {"operationId":"optionalBody","method":"POST","path":"/api/v1/test/optional-body","executable":true,"readOnly":true,
         "requestSchema":{"type":"object","properties":{"name":{"type":"string"}},"additionalProperties":false}},
        {"operationId":"browser","method":"GET","path":"/api/v1/test/browser","executable":false,"readOnly":true,"protocolLimitation":"browser_or_callback_protocol"}
      ]}`)
	catalog, err := newCatalog(raw)
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func TestCatalogPreparePreservesDeclaredQueryEncoding(t *testing.T) {
	catalog := inputProtocolCatalog(t)
	input := map[string]any{
		"workspaceId": "workspace a&b", "tags": []any{"a+b", "中文"},
		"ids": []any{float64(1), float64(2)}, "labels": []any{"first", "second"},
		"active": false, "limit": 3, "ratio": 1.25, "rawNumber": json.Number("7.5"), "free": "a/b?x=y",
	}
	definition, values, body, err := catalog.Prepare("query", input, nil)
	if err != nil {
		t.Fatal(err)
	}
	expected := url.Values{
		"workspaceId": {"workspace a&b"}, "tags": {"a+b", "中文"}, "ids": {"1,2"},
		"labels": {"first", "second"}, "active": {"false"}, "limit": {"3"},
		"ratio": {"1.25"}, "rawNumber": {"7.5"}, "free": {"a/b?x=y"},
	}
	decoded, err := url.ParseQuery(values.Encode())
	if err != nil || !reflect.DeepEqual(decoded, expected) {
		t.Fatalf("encoded query=%q decoded=%#v err=%v", values.Encode(), decoded, err)
	}
	if definition.OperationID != "query" || !definition.ReadOnly || len(body) != 0 {
		t.Fatalf("definition=%#v body=%s", definition, body)
	}
	// 空数组是合法空选择，不能序列化成占位符、JSON 或一次空字符串元素。
	_, values, _, err = catalog.Prepare("query", map[string]any{"workspaceId": "a", "labels": []any{}}, nil)
	if err != nil || values.Has("labels") {
		t.Fatalf("empty selection=%#v err=%v", values, err)
	}
}

func TestCatalogPrepareRejectsInvalidQueryProtocol(t *testing.T) {
	catalog := inputProtocolCatalog(t)
	cases := []struct {
		name   string
		values map[string]any
	}{
		{"missing required", nil},
		{"empty required", map[string]any{"workspaceId": ""}},
		{"unknown header", map[string]any{"workspaceId": "a", "Authorization": "Bearer other"}},
		{"unknown URL", map[string]any{"workspaceId": "a", "url": "https://other.test"}},
		{"number instead of string", map[string]any{"workspaceId": 1.5}},
		{"fraction instead of integer", map[string]any{"workspaceId": "a", "limit": 1.5}},
		{"string instead of boolean", map[string]any{"workspaceId": "a", "active": "false"}},
		{"object cannot be scalar", map[string]any{"workspaceId": "a", "free": map[string]any{"nested": "value"}}},
		{"unsupported float representation", map[string]any{"workspaceId": "a", "free": float32(1.25)}},
		{"array cannot contain object", map[string]any{"workspaceId": "a", "untypedArray": []any{map[string]any{"nested": true}}}},
		{"array item violates schema", map[string]any{"workspaceId": "a", "ids": []any{"one"}}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			definition, _, _, err := catalog.Prepare("query", test.values, nil)
			if !errors.Is(err, ErrInvalidOperation) || definition.OperationID != "query" {
				t.Fatalf("definition=%#v err=%v", definition, err)
			}
		})
	}
}

func TestCatalogPrepareValidatesBodyPresenceAndSchema(t *testing.T) {
	catalog := inputProtocolCatalog(t)
	for _, test := range []struct {
		name, operation, body string
		valid                 bool
		canonical             string
	}{
		{"required JSON", "write", ` { "name" : "目标" } `, true, `{"name":"目标"}`},
		{"required missing", "write", "", false, ""},
		{"required null", "write", " null ", false, ""},
		{"invalid JSON", "write", `{"name":`, false, ""},
		{"wrong JSON type", "write", `["name"]`, false, ""},
		{"required property missing", "write", `{}`, false, ""},
		{"unexpected property", "write", `{"name":"a","userId":"other"}`, false, ""},
		{"optional absent", "optionalBody", "", true, ""},
		{"optional null", "optionalBody", " null ", true, ""},
		{"optional JSON", "optionalBody", `{"name":"a"}`, true, `{"name":"a"}`},
		{"body on bodyless query", "query", `{"name":"a"}`, false, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			var query map[string]any
			if test.operation == "query" {
				query = map[string]any{"workspaceId": "a"}
			}
			_, _, canonical, err := catalog.Prepare(test.operation, query, json.RawMessage(test.body))
			if !test.valid {
				if !errors.Is(err, ErrInvalidOperation) {
					t.Fatalf("unexpected acceptance/error: %v", err)
				}
				return
			}
			if err != nil || string(canonical) != test.canonical {
				t.Fatalf("canonical=%q err=%v", canonical, err)
			}
		})
	}
}

func TestCatalogPrepareBoundsInputsAndRejectsUnavailableTransports(t *testing.T) {
	catalog := inputProtocolCatalog(t)
	oversizedQuery := map[string]any{}
	for index := range 101 {
		oversizedQuery[fmt.Sprintf("field-%d", index)] = "value"
	}
	for _, test := range []struct {
		name, id string
		query    map[string]any
		body     json.RawMessage
	}{
		{"unknown operation", "https://169.254.169.254/latest/meta-data", nil, nil},
		{"browser protocol", "browser", nil, nil},
		{"query count limit", "query", oversizedQuery, nil},
		{"body size limit", "write", nil, json.RawMessage(`{"name":"` + strings.Repeat("x", 256<<10) + `"}`)},
	} {
		t.Run(test.name, func(t *testing.T) {
			definition, _, _, err := catalog.Prepare(test.id, test.query, test.body)
			if !errors.Is(err, ErrInvalidOperation) {
				t.Fatalf("unsupported input accepted: %v", err)
			}
			if test.id == "browser" && (definition.Executable || definition.ProtocolLimitation != "browser_or_callback_protocol") {
				t.Fatalf("protocol limitation lost: %#v", definition)
			}
		})
	}
}

func TestCatalogPrepareNormalizesOnlyEmptyUndeclaredBody(t *testing.T) {
	catalog := inputProtocolCatalog(t)
	for _, input := range []string{"{}", "  {}  "} {
		_, _, body, err := catalog.Prepare("query", map[string]any{"workspaceId": "ws"}, json.RawMessage(input))
		if err != nil || len(body) != 0 {
			t.Fatalf("empty body: %q %v", body, err)
		}
	}
	for _, input := range []string{`{"name":"unexpected"}`, `{"token":"secret"}`, `[]`} {
		if _, _, _, err := catalog.Prepare("query", map[string]any{"workspaceId": "ws"}, json.RawMessage(input)); !errors.Is(err, ErrInvalidOperation) {
			t.Fatalf("undeclared payload accepted: %s %v", input, err)
		}
	}
	if _, _, _, err := catalog.Prepare("write", nil, json.RawMessage(`{}`)); !errors.Is(err, ErrInvalidOperation) {
		t.Fatalf("required fields bypassed: %v", err)
	}
}
