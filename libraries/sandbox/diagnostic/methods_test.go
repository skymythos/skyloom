package sandboxdiagnostic

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
)

func executableScriptFixture() ExecutableScript {
	code := "export default async function(input, diagnostic) { return diagnostic.query('taskStatus', input); }"
	digest := sha256.Sum256([]byte(code))
	return ExecutableScript{ID: "method-a", Revision: "revision-1", Description: "读取 Task 当前状态", Code: code,
		SourceDigest: hex.EncodeToString(digest[:]), InputSchema: json.RawMessage(`{"type":"object"}`), RequiredTools: []string{"taskStatus"}}
}

func setExecutableScriptCode(method *ExecutableScript, code string) {
	method.Code = code
	digest := sha256.Sum256([]byte(code))
	method.SourceDigest = hex.EncodeToString(digest[:])
}

func TestExecutableScriptsValidateFrozenSourceAndBudgets(t *testing.T) {
	for _, scenario := range []string{"too many methods", "duplicate method", "empty id", "empty revision", "id whitespace", "empty code", "oversized code", "invalid UTF8", "wrong digest", "uppercase digest", "oversized description", "missing schema", "array schema", "null schema", "invalid schema", "oversized schema", "too many tools", "duplicate tool", "reserved tool", "invalid tool", "serialized budget"} {
		t.Run(scenario, func(t *testing.T) {
			method := executableScriptFixture()
			methods := []ExecutableScript{method}
			switch scenario {
			case "too many methods":
				methods = make([]ExecutableScript, MaxExecutableScripts+1)
			case "duplicate method":
				methods = append(methods, method)
			case "empty id":
				methods[0].ID = ""
			case "empty revision":
				methods[0].Revision = ""
			case "id whitespace":
				methods[0].ID = " method-a "
			case "empty code":
				setExecutableScriptCode(&methods[0], " \n")
			case "oversized code":
				setExecutableScriptCode(&methods[0], strings.Repeat("x", MaxExecutableScriptBytes+1))
			case "invalid UTF8":
				setExecutableScriptCode(&methods[0], string([]byte{0xff}))
			case "wrong digest":
				methods[0].SourceDigest = strings.Repeat("0", 64)
			case "uppercase digest":
				methods[0].SourceDigest = strings.ToUpper(method.SourceDigest)
			case "oversized description":
				methods[0].Description = strings.Repeat("x", (2<<10)+1)
			case "missing schema":
				methods[0].InputSchema = nil
			case "array schema":
				methods[0].InputSchema = json.RawMessage(`[]`)
			case "null schema":
				methods[0].InputSchema = json.RawMessage(`null`)
			case "invalid schema":
				methods[0].InputSchema = json.RawMessage(`{`)
			case "oversized schema":
				methods[0].InputSchema = json.RawMessage(`{"text":"` + strings.Repeat("x", 16<<10) + `"}`)
			case "too many tools":
				methods[0].RequiredTools = make([]string, 33)
			case "duplicate tool":
				methods[0].RequiredTools = []string{"taskStatus", "taskStatus"}
			case "reserved tool":
				methods[0].RequiredTools = []string{"constructor"}
			case "invalid tool":
				methods[0].RequiredTools = []string{"task.status"}
			case "serialized budget":
				setExecutableScriptCode(&methods[0], strings.Repeat("<", MaxExecutableScriptBytes))
				for i := 1; i < MaxExecutableScripts; i++ {
					item := methods[0]
					item.ID = string(rune('a' + i))
					methods = append(methods, item)
				}
			}
			request := testRequest()
			request.Methods = methods
			if err := validateRequest(request); err == nil {
				t.Fatal("invalid methods accepted")
			}
		})
	}
	request := testRequest()
	request.Methods = []ExecutableScript{executableScriptFixture()}
	setExecutableScriptCode(&request.Methods[0], strings.Repeat("x", MaxExecutableScriptBytes))
	if err := validateRequest(request); err != nil {
		t.Fatalf("source boundary rejected: %v", err)
	}
}

func TestExecutableMethodsRoundTripCloneAndIdempotency(t *testing.T) {
	request := testRequest()
	request.Methods = []ExecutableScript{executableScriptFixture()}
	executions, authorizations := 0, 0
	client, endpoint := startServer(t, ExecutorFunc(func(_ context.Context, received Request) (Report, error) {
		executions++
		if len(received.Methods) != 1 || received.Methods[0].Code != request.Methods[0].Code || received.Methods[0].RequiredTools[0] != "taskStatus" || received.Methods[0].InputSchema[0] != '{' {
			t.Fatalf("method changed before execution: %+v", received.Methods)
		}
		received.Methods[0].InputSchema[0] = '['
		received.Methods[0].RequiredTools[0] = "mutatedByExecutor"
		return Report{Text: "method frozen"}, nil
	}), func(_ context.Context, received Request) error {
		authorizations++
		if received.Methods[0].RequiredTools[0] != "taskStatus" || received.Methods[0].InputSchema[0] != '{' {
			t.Fatal("authorization observed mutated stored methods")
		}
		received.Methods[0].InputSchema[0] = '['
		received.Methods[0].RequiredTools[0] = "mutatedByAuthorizer"
		return nil
	})
	if _, err := client.Diagnose(t.Context(), endpoint, request); err != nil {
		t.Fatal(err)
	}
	if _, err := client.GetTask(t.Context(), endpoint, request); err != nil {
		t.Fatal(err)
	}
	if executions != 1 || authorizations != 2 {
		t.Fatalf("executions=%d authorizations=%d", executions, authorizations)
	}
	changed := cloneRequest(request)
	setExecutableScriptCode(&changed.Methods[0], "export default async () => 42;")
	_, err := client.Diagnose(t.Context(), endpoint, changed)
	assertRPCCode(t, err, -32602)
	if executions != 1 {
		t.Fatal("same delegation executed a different method")
	}
}

func TestInvalidExecutableScriptRejectedBeforeClientOrServerExecution(t *testing.T) {
	calls := 0
	client, endpoint := startServer(t, ExecutorFunc(func(context.Context, Request) (Report, error) {
		calls++
		return Report{}, nil
	}), allow)
	request := testRequest()
	request.Methods = []ExecutableScript{executableScriptFixture()}
	request.Methods[0].SourceDigest = strings.Repeat("0", 64)
	if _, err := client.Diagnose(t.Context(), endpoint, request); err == nil {
		t.Fatal("client sent invalid method")
	}
	_, err := client.call(t.Context(), endpoint, request, "SendMessage", makeMessage(request))
	assertRPCCode(t, err, -32602)
	if calls != 0 {
		t.Fatal("invalid method reached executor")
	}
}

func TestArtifactScopeDropsExecutableMethods(t *testing.T) {
	f := newArtifactFixture()
	f.add("terminal", "record")
	f.request.Methods = []ExecutableScript{executableScriptFixture()}
	client, endpoint := artifactTestClient(t, f, nil)
	if scope := artifactScope(f.request); len(scope.Methods) != 0 {
		t.Fatal("collection scope retained executable scripts")
	}
	if err := client.Collect(t.Context(), endpoint, f.request); err != nil {
		t.Fatal(err)
	}
	scope := artifactScope(f.request)
	scope.Methods = f.request.Methods
	var page ArtifactPage
	err := client.artifactCall(t.Context(), endpoint, scope, artifactListMethod, artifactParams{Request: scope}, &page)
	assertRPCCode(t, err, -32602)
}
