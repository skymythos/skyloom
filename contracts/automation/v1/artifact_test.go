package automation

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func validRef() ArtifactRef {
	return ArtifactRef{URI: "s3://fusion-artifacts/run/a/report.md", Name: "report.md", MediaType: "text/markdown", SizeBytes: 12, SHA256: strings.Repeat("a", 64)}
}

func TestEffectiveOutputs(t *testing.T) {
	implicit := EffectiveOutputs(Node{})
	if len(implicit) != 2 || implicit[0] != (Field{Name: ResultField, Type: "string", Required: true}) || implicit[1] != (Field{Name: FilesField, Type: "file[]"}) {
		t.Fatalf("implicit outputs = %#v", implicit)
	}
	declared := []Field{{Name: "value", Type: "number"}}
	if got := EffectiveOutputs(Node{Outputs: declared}); len(got) != 1 || got[0] != declared[0] {
		t.Fatalf("declared outputs changed: %#v", got)
	}
}

func TestValidArtifactRef(t *testing.T) {
	if err := ValidArtifactRef(validRef()); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*ArtifactRef){
		"uri":       func(r *ArtifactRef) { r.URI = "https://example.com/report.md" },
		"name":      func(r *ArtifactRef) { r.Name = "../report.md" },
		"backslash": func(r *ArtifactRef) { r.Name = `a\b` },
		"empty":     func(r *ArtifactRef) { r.Name = "" },
		"dots":      func(r *ArtifactRef) { r.Name = ".." },
		"sha":       func(r *ArtifactRef) { r.SHA256 = strings.Repeat("A", 64) },
		"size":      func(r *ArtifactRef) { r.SizeBytes = -1 },
	} {
		ref := validRef()
		mutate(&ref)
		if ValidArtifactRef(ref) == nil {
			t.Errorf("%s: invalid ref accepted", name)
		}
	}
}

func TestValidateValuesFiles(t *testing.T) {
	fields := []Field{{Name: FilesField, Type: "file[]", Required: true}}
	var generic any
	raw, _ := json.Marshal([]ArtifactRef{validRef()})
	_ = json.Unmarshal(raw, &generic)
	for name, value := range map[string]any{"typed": []ArtifactRef{validRef()}, "generic": generic, "empty": []ArtifactRef{}} {
		if err := ValidateValues(fields, map[string]any{FilesField: value}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	bad := validRef()
	bad.SHA256 = "short"
	for name, value := range map[string]any{
		"invalid ref":   []ArtifactRef{bad},
		"unknown field": []any{map[string]any{"uri": "s3://b/k", "name": "k", "sha256": strings.Repeat("a", 64), "extra": true}},
		"not a list":    "s3://b/k",
		"null":          nil,
		"unmarshalable": []any{func() {}},
	} {
		if ValidateValues(fields, map[string]any{FilesField: value}) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestValidateValuesStrings(t *testing.T) {
	fields := []Field{{Name: "tags", Type: "string[]"}}
	for _, value := range []any{[]string{"a"}, []any{"a", "b"}} {
		if err := ValidateValues(fields, map[string]any{"tags": value}); err != nil {
			t.Fatal(err)
		}
	}
	for _, value := range []any{[]any{"a", 1}, "a"} {
		if ValidateValues(fields, map[string]any{"tags": value}) == nil {
			t.Fatalf("%#v accepted", value)
		}
	}
	if ValidateValues([]Field{{Name: "x", Type: "unknown"}}, map[string]any{"x": 1}) == nil {
		t.Fatal("unknown type accepted")
	}
}

func TestTruncateResult(t *testing.T) {
	short, cut := TruncateResult("done")
	if short != "done" || cut {
		t.Fatalf("short text changed: %q %v", short, cut)
	}
	for name, text := range map[string]string{
		"escaped":   strings.Repeat("<", 70<<10),
		"multibyte": strings.Repeat("结论&", 40<<10),
		"control":   strings.Repeat("\x01é", 50<<10),
	} {
		got, truncated := TruncateResult(text)
		if !truncated || !utf8.ValidString(got) || !strings.HasPrefix(text, got) {
			t.Fatalf("%s: bad truncation", name)
		}
		raw, _ := json.Marshal(map[string]any{ResultField: got})
		if len(raw) > ResultLimit || len(raw) < ResultLimit-16 {
			t.Fatalf("%s: serialized size %d", name, len(raw))
		}
		if err := ValidateValues(EffectiveOutputs(Node{}), map[string]any{ResultField: got, FilesField: []ArtifactRef{validRef()}}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

// 只有 file[] 输入或声明的 file[] 输出算作声明了文件。隐式的 files 输出是可选的。
func TestFileNode(t *testing.T) {
	implicit := Node{ID: "implicit"}
	text := Node{ID: "text", Outputs: []Field{{Name: "summary", Type: "string"}}}
	output := Node{ID: "output", Outputs: []Field{{Name: "report", Type: FileType}}}
	input := Node{ID: "input", Inputs: []Field{{Name: "a_files", Type: FileType, Source: "worknode:a:files"}}}
	for node, want := range map[string]bool{"implicit": false, "text": false, "output": true, "input": true} {
		got := NodeDeclaresFiles(map[string]Node{"implicit": implicit, "text": text, "output": output, "input": input}[node])
		if got != want {
			t.Fatalf("%s: NodeDeclaresFiles = %v", node, got)
		}
	}
	if id, ok := FileNode(Definition{Graph: Graph{WorkNodes: []Node{implicit, text, input, output}}}); !ok || id != "input" {
		t.Fatalf("FileNode = %q %v", id, ok)
	}
	if _, ok := FileNode(Definition{Graph: Graph{WorkNodes: []Node{implicit, text}}}); ok {
		t.Fatal("a flow without declared files needs an artifact store")
	}
}
