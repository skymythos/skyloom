package artifacttemplate

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMustacheSemantics(t *testing.T) {
	context := json.RawMessage(`{"name":"<A&B>","items":[{"name":"one"},{"name":"two"}],"empty":[],"nested":{"value":"ok"}}`)
	result, err := Text(`{{name}}|{{{name}}}|{{#items}}{{name}} {{/items}}{{^empty}}none{{/empty}} {{nested.value}}{{! ignored}} {{> tail}}`, context, false, map[string]string{"tail": "done"})
	if err != nil || result != "&lt;A&amp;B&gt;|<A&B>|one two none ok done" {
		t.Fatalf("render: %q %v", result, err)
	}
	result, err = Text("{{=<% %>=}}<%nested.value%>", context, false, nil)
	if err != nil || result != "ok" {
		t.Fatalf("delimiters: %q %v", result, err)
	}
}
func TestConfigurationJSONPreservesValues(t *testing.T) {
	secret := "<&>\"\n{{platform.OTHER}}"
	context, _ := json.Marshal(map[string]any{"platform": map[string]string{"KEY": secret}})
	result, err := JSON(json.RawMessage(`{"key":"{{ platform.KEY }}","section":"{{#platform.KEY}}{{.}}{{/platform.KEY}}"}`), context)
	var decoded map[string]string
	if err != nil || json.Unmarshal(result, &decoded) != nil || decoded["key"] != secret || decoded["section"] != secret {
		t.Fatalf("configuration did not preserve exact values")
	}
	refs, err := ReferencesJSON(json.RawMessage(`{"key":"{{{platform.KEY}}}{{! comment}}"}`))
	if err != nil || len(refs) != 1 || refs[0] != "platform.KEY" {
		t.Fatalf("refs: %v %v", refs, err)
	}
}
func TestTemplatesCannotReadFilesOrRunCode(t *testing.T) {
	for _, source := range []string{"{{> /etc/passwd}}", "{{#x}}", "{{> recursive}}"} {
		_, err := Text(source, json.RawMessage(`{}`), false, map[string]string{"recursive": "{{> recursive}}"})
		if err == nil || strings.Contains(err.Error(), "passwd") {
			t.Fatalf("expected sanitized error: %v", err)
		}
	}
	if _, err := JSON(json.RawMessage(`{"{{platform.KEY}}":"value"}`), json.RawMessage(`{}`)); err == nil {
		t.Fatal("templated object key accepted")
	}
}

func TestJSONPreservesLargeNumbers(t *testing.T) {
	rendered, err := JSON(json.RawMessage(`{"id":9007199254740993,"ref":"{{id}}"}`), json.RawMessage(`{"id":9007199254740993}`))
	if err != nil || string(rendered) != `{"id":9007199254740993,"ref":"9007199254740993"}` {
		t.Fatalf("number changed: %s %v", rendered, err)
	}
}

func TestOversizedInterpolationFailsInsteadOfTruncating(t *testing.T) {
	context, _ := json.Marshal(map[string]string{"large": strings.Repeat("x", (8<<20)+1)})
	if _, err := Text("{{large}}", context, true, nil); err == nil {
		t.Fatal("oversized variable silently truncated")
	}
}
