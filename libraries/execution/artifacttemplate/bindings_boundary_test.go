package artifacttemplate

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestNestedBindingsKeepLiteralsAndResolvedValuesAsData(t *testing.T) {
	source := json.RawMessage(`{"items":[{"kind":"literal","value":"{{env.NEVER}} {{artifact.NEVER}} {{#notClosed}}"},{"kind":"envRef","key":"TOKEN"},{"legacy":"{{artifact.OLD}}"},9007199254740993,true,null]}`)
	before := string(source)
	refs, err := BindingReferencesJSON(source)
	if err != nil || !reflect.DeepEqual(refs, []string{"artifact.OLD", "env.TOKEN"}) {
		t.Fatalf("literal text became a dependency: %v, %v", refs, err)
	}
	resolved := "{{env.NOT_RECURSIVE}}\"\n<&>"
	result, err := JSONWithBindings(source, json.RawMessage(`{"artifact":{"OLD":"legacy"},"env":{"TOKEN":"wrong-scope"}}`), map[string]string{"TOKEN": resolved})
	if err != nil {
		t.Fatal(err)
	}
	var got struct{ Items []json.RawMessage }
	if err := json.Unmarshal(result, &got); err != nil {
		t.Fatal(err)
	}
	var fixed, actual string
	if err := json.Unmarshal(got.Items[0], &fixed); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(got.Items[1], &actual); err != nil {
		t.Fatal(err)
	}
	if fixed != "{{env.NEVER}} {{artifact.NEVER}} {{#notClosed}}" || actual != resolved ||
		string(got.Items[2]) != `{"legacy":"legacy"}` || string(got.Items[3]) != "9007199254740993" || string(source) != before {
		t.Fatalf("binding output lost scope, literal, numeric precision, or snapshot: %s", result)
	}
}

func TestBindingsRejectMalformedContextsBeforeRendering(t *testing.T) {
	for _, context := range []json.RawMessage{nil, json.RawMessage(`{"env":`), json.RawMessage(`{} {}`)} {
		result, err := JSONWithBindings(json.RawMessage(`{"token":{"kind":"envRef","key":"TOKEN"}}`), context, map[string]string{"TOKEN": "must-not-escape"})
		if !errors.Is(err, ErrContext) || result != nil {
			t.Fatalf("bad context rendered a partial configuration: %s, %v", result, err)
		}
	}
}

func TestBindingsPropagateNestedTemplateAndDeclarationFailures(t *testing.T) {
	for _, raw := range []string{
		`{"broken":`, `["{{#notClosed}}"]`, `[{"{{env.STRUCTURAL_KEY}}":"no"}]`,
		`[{"kind":"envRef","key":"bad-key"}]`, `[{"kind":"envRef","key":"TOKEN","secret":"yes"}]`,
		`[{"kind":"literal","value":"fixed","unexpected":true}]`,
	} {
		if refs, err := BindingReferencesJSON(json.RawMessage(raw)); !errors.Is(err, ErrTemplate) || refs != nil {
			t.Fatalf("malformed nested source became dependencies: %s, %v, %v", raw, refs, err)
		}
		if result, err := JSONWithBindings(json.RawMessage(raw), json.RawMessage(`{}`), nil); !errors.Is(err, ErrTemplate) || result != nil {
			t.Fatalf("malformed nested source became runtime config: %s, %v", result, err)
		}
	}
}

func TestGenericKindMetadataDoesNotBecomeAnEnvironmentBinding(t *testing.T) {
	source := json.RawMessage(`{"metadata":{"kind":"chart","value":"{{artifact.TITLE}}"},"fixed":{"kind":"literal","value":"{{env.MISSING}}"}}`)
	result, err := JSONWithBindings(source, json.RawMessage(`{"artifact":{"TITLE":"report"}}`), nil)
	if err != nil || !strings.Contains(string(result), `"metadata":{"kind":"chart","value":"report"}`) || !strings.Contains(string(result), `"fixed":"{{env.MISSING}}"`) {
		t.Fatalf("ordinary metadata was misclassified as a value binding: %s, %v", result, err)
	}
}
