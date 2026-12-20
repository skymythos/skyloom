package sandboxdiagnostics

import (
	"encoding/json"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic/codemode"
)

func TestCollectedDiagnosticMethodBindsFrozenCodeVersionAndContract(t *testing.T) {
	t.Parallel()
	script := sandboxdiagnostic.ExecutableScript{ID: "method", Revision: "4", Code: "export default async () => true", InputSchema: json.RawMessage(`{"type":"object"}`), RequiredTools: []string{"readFile"}}
	script.SourceDigest = codemode.Digest(script.Code)
	request := sandboxdiagnostic.Request{Methods: []sandboxdiagnostic.ExecutableScript{script}}
	base := MethodIdentity{MethodID: script.ID, MethodRevision: script.Revision, MethodSourceDigest: script.SourceDigest, InputSchema: script.InputSchema, RequiredTools: script.RequiredTools}
	tests := []struct {
		name   string
		change func(*MethodIdentity, *codemode.Record)
		denied bool
	}{
		{name: "original"},
		{name: "unknown", change: func(i *MethodIdentity, _ *codemode.Record) { i.MethodID = "other" }, denied: true},
		{name: "revision", change: func(i *MethodIdentity, _ *codemode.Record) { i.MethodRevision = "5" }, denied: true},
		{name: "digest", change: func(i *MethodIdentity, _ *codemode.Record) { i.MethodSourceDigest = "other" }, denied: true},
		{name: "code", change: func(_ *MethodIdentity, r *codemode.Record) { r.Request.Code += ";" }, denied: true},
		{name: "schema", change: func(i *MethodIdentity, _ *codemode.Record) {
			i.InputSchema = json.RawMessage(`{"type":"array"}`)
		}, denied: true},
		{name: "tools", change: func(i *MethodIdentity, _ *codemode.Record) { i.RequiredTools = []string{"taskLogs"} }, denied: true},
		{name: "dynamic", change: func(i *MethodIdentity, _ *codemode.Record) {
			i.MethodID = ""
			i.MethodRevision = ""
			i.MethodSourceDigest = ""
		}},
		{name: "partial-dynamic", change: func(i *MethodIdentity, _ *codemode.Record) { i.MethodID = "" }, denied: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			identity := base
			record := codemode.Record{Request: codemode.Request{Code: script.Code}}
			if test.change != nil {
				test.change(&identity, &record)
			}
			rawIdentity, _ := json.Marshal(identity)
			record.Identity = string(rawIdentity)
			raw, _ := json.Marshal(record)
			err := ValidateCollectedMethod(request, sandboxdiagnostic.ExecutionArtifact{Body: raw})
			if (err != nil) != test.denied {
				t.Fatalf("denied=%v, err=%v", test.denied, err)
			}
		})
	}
	if ValidateCollectedMethod(request, sandboxdiagnostic.ExecutionArtifact{Body: json.RawMessage(`{}`)}) == nil {
		t.Fatal("missing identity accepted")
	}
}
