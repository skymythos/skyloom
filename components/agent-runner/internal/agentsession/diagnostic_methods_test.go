package agentsession

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic/codemode"
)

func TestDiagnosticFixedMethodCatalogRejectsInvalidBindings(t *testing.T) {
	changes := map[string]func(*sandboxdiagnostic.ExecutableScript){
		"id":       func(s *sandboxdiagnostic.ExecutableScript) { s.ID = "" },
		"revision": func(s *sandboxdiagnostic.ExecutableScript) { s.Revision = "" },
		"digest":   func(s *sandboxdiagnostic.ExecutableScript) { s.SourceDigest = codemode.Digest("wrong") },
		"code":     func(s *sandboxdiagnostic.ExecutableScript) { s.Code = "" },
		"secret": func(s *sandboxdiagnostic.ExecutableScript) {
			s.Code = `export default()=>"private-token"`
			s.SourceDigest = codemode.Digest(s.Code)
		},
		"schema":       func(s *sandboxdiagnostic.ExecutableScript) { s.InputSchema = json.RawMessage(`{`) },
		"array-schema": func(s *sandboxdiagnostic.ExecutableScript) { s.InputSchema = json.RawMessage(`{"type":"array"}`) },
		"remote-schema": func(s *sandboxdiagnostic.ExecutableScript) {
			s.InputSchema = json.RawMessage(`{"type":"object","$ref":"https://example.invalid/schema"}`)
		},
		"tool": func(s *sandboxdiagnostic.ExecutableScript) { s.RequiredTools = []string{"writeFile"} },
	}
	tools := codemode.Tools{"readFile": func(context.Context, json.RawMessage) (json.RawMessage, error) { return nil, nil }}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			script := diagnosticTestFixedMethod()
			change(&script)
			if _, err := prepareDiagnosticMethods([]sandboxdiagnostic.ExecutableScript{script}, tools, []string{"private-token"}); err == nil {
				t.Fatal("invalid method accepted")
			}
		})
	}
	script := diagnosticTestFixedMethod()
	if _, err := prepareDiagnosticMethods([]sandboxdiagnostic.ExecutableScript{script, script}, tools, nil); err == nil {
		t.Fatal("duplicate method accepted")
	}
	if _, err := prepareDiagnosticMethods(make([]sandboxdiagnostic.ExecutableScript, sandboxdiagnostic.MaxExecutableScripts+1), tools, nil); err == nil {
		t.Fatal("unbounded method catalog accepted")
	}
}

func TestDiagnosticFixedMethodPromptContainsOnlySelectionMetadata(t *testing.T) {
	t.Parallel()
	script := diagnosticTestFixedMethod()
	prompt := diagnosticCodePrompt(nil, script)
	for _, expected := range []string{script.ID, script.Description, "methodId", `"required":["path"]`} {
		if !strings.Contains(prompt, expected) {
			t.Fatalf("missing method metadata %q", expected)
		}
	}
	for _, private := range []string{script.Code, script.SourceDigest, "fixed-method-source"} {
		if strings.Contains(prompt, private) {
			t.Fatal("method source leaked to prompt")
		}
	}
}

func diagnosticTestFixedMethod() sandboxdiagnostic.ExecutableScript {
	code := `export default async function(input, diagnostic) { /* fixed-method-source */ return await diagnostic.readFile({path:input.path}); }`
	return sandboxdiagnostic.ExecutableScript{ID: "read-evidence", Revision: "revision-1", Description: "读取证据文件", Code: code, SourceDigest: codemode.Digest(code),
		InputSchema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"],"additionalProperties":false}`), RequiredTools: []string{"readFile"}}
}

func TestDiagnosticFixedMethodValidatesSelectionAndFreezesSource(t *testing.T) {
	t.Parallel()
	script := diagnosticTestFixedMethod()
	methods, err := prepareDiagnosticMethods([]sandboxdiagnostic.ExecutableScript{script}, codemode.Tools{"readFile": func(context.Context, json.RawMessage) (json.RawMessage, error) { return nil, nil }}, nil)
	if err != nil {
		t.Fatal(err)
	}
	executor := &diagnosticCodeExecutor{methods: methods}
	program, method, err := executor.program(diagnosticCodeInput{MethodID: script.ID}, json.RawMessage(`{"path":"evidence.txt"}`))
	if err != nil || program.Code != script.Code || method.script.Revision != script.Revision {
		t.Fatalf("program=%+v method=%+v err=%v", program, method, err)
	}
	script.InputSchema[0] = '!'
	script.RequiredTools[0] = "writeFile"
	if !json.Valid(method.script.InputSchema) || method.script.RequiredTools[0] != "readFile" {
		t.Fatal("request mutation changed frozen method")
	}
	for _, input := range []diagnosticCodeInput{{MethodID: "missing"}, {MethodID: script.ID, Code: "replacement"}} {
		if _, _, err := executor.program(input, json.RawMessage(`{"path":"evidence.txt"}`)); err == nil {
			t.Fatal("invalid method selection accepted")
		}
	}
	for _, raw := range []string{`{}`, `{"path":1}`, `{"path":"evidence.txt","extra":true}`} {
		if _, _, err := executor.program(diagnosticCodeInput{MethodID: script.ID}, json.RawMessage(raw)); err == nil {
			t.Fatal("invalid method input accepted")
		}
	}
	program, method, err = executor.program(diagnosticCodeInput{Code: "dynamic"}, json.RawMessage(`{}`))
	if err != nil || program.Code != "dynamic" || method != nil {
		t.Fatal("dynamic code compatibility lost")
	}
	methods[script.ID].script.Code = "changed"
	if _, _, err := executor.program(diagnosticCodeInput{MethodID: script.ID}, json.RawMessage(`{"path":"evidence.txt"}`)); err == nil {
		t.Fatal("method digest no longer enforced")
	}
}
