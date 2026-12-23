package artifacttemplate

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestExplicitBindingsDoNotInterpretLiteralTemplates(t *testing.T) {
	source := json.RawMessage(`{"fixed":{"kind":"literal","value":"{{env.DO_NOT_RESOLVE}}"},"reference":{"kind":"envRef","key":"KEY"},"legacy":"{{artifact.OLD}}"}`)
	refs, err := BindingReferencesJSON(source)
	if err != nil || !reflect.DeepEqual(refs, []string{"artifact.OLD", "env.KEY"}) {
		t.Fatalf("refs %v %v", refs, err)
	}
	result, err := JSONWithBindings(source, json.RawMessage(`{"artifact":{"OLD":"old"}}`), map[string]string{"KEY": "typed"})
	if err != nil || !strings.Contains(string(result), `"fixed":"{{env.DO_NOT_RESOLVE}}"`) || !strings.Contains(string(result), `"reference":"typed"`) {
		t.Fatalf("result %s %v", result, err)
	}
	for _, invalid := range []string{`{"x":{"kind":"literal"}}`, `{"x":{"kind":"envRef","key":"KEY","value":"mixed"}}`, `{"x":{"kind":"envRef","key":"KEY","unknown":true}}`} {
		if _, err = BindingReferencesJSON(json.RawMessage(invalid)); err == nil {
			t.Fatalf("accepted %s", invalid)
		}
	}
}
