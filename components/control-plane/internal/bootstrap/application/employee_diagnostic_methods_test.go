package application

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic/codemode"
)

func TestDiagnosticLearningMethodInjectionRequiresAvailableQueryTools(t *testing.T) {
	t.Parallel()
	f := newDiagnosticLearningFlow(t)
	f.tools = []string{"readFile", "taskLogs"}
	_, entry := f.candidate(t)
	request := sandboxdiagnostic.Request{Target: f.target, Origin: &sandboxdiagnostic.Origin{ConversationID: "conversation", TurnID: "original", ProjectID: "project"}}
	provider := diagnosticLearningMethods{sources: f.sources, learning: f.learning}
	for _, scenario := range []string{"absent bridge", "different tool", "empty capability", "available capability"} {
		t.Run(scenario, func(t *testing.T) {
			request.Queries = nil
			switch scenario {
			case "different tool":
				request.Queries = &sandboxdiagnostic.QueryBridge{Tools: map[string]string{"taskStatus": "task.status"}}
			case "empty capability":
				request.Queries = &sandboxdiagnostic.QueryBridge{Tools: map[string]string{"taskLogs": ""}}
			case "available capability":
				request.Queries = &sandboxdiagnostic.QueryBridge{Tools: map[string]string{"taskLogs": "task.logs"}}
			}
			methods, err := provider.Methods(t.Context(), f.p, request)
			if err != nil {
				t.Fatal(err)
			}
			if scenario == "available capability" {
				if len(methods) != 1 || methods[0].ID != entry.ID {
					t.Fatalf("available method omitted: %+v", methods)
				}
			} else if len(methods) != 0 {
				t.Fatalf("unavailable query dependency injected: %+v", methods)
			}
		})
	}
}

func TestDiagnosticLearningMethodsBoundCountAndSerializedBudget(t *testing.T) {
	t.Parallel()
	f := newDiagnosticLearningFlow(t)
	_, entry := f.candidate(t)
	provider := diagnosticLearningMethods{sources: f.sources, learning: f.learning}
	request := sandboxdiagnostic.Request{Target: f.target, Origin: &sandboxdiagnostic.Origin{ProjectID: "project"}}
	var entries []employee.Experience
	for index := range 10 {
		copy := entry
		copy.ID = fmt.Sprintf("method-%02d", index)
		entries = append(entries, copy)
	}
	methods, err := provider.methodPage(t.Context(), f.p, request, entries)
	if err != nil || len(methods) != sandboxdiagnostic.MaxExecutableScripts {
		t.Fatalf("method count=%d err=%v", len(methods), err)
	}
	for index := range methods {
		method := &methods[index]
		method.Code += strings.Repeat(" ", sandboxdiagnostic.MaxExecutableScriptBytes-len(method.Code))
		method.SourceDigest = codemode.Digest(method.Code)
		method.Description = strings.Repeat("d", 2048)
		method.InputSchema = json.RawMessage(`{"type":"object","description":"` + strings.Repeat("s", (16<<10)-len(`{"type":"object","description":""}`)) + `"}`)
	}
	tooLarge, err := json.Marshal(methods)
	if err != nil || len(tooLarge) <= sandboxdiagnostic.MaxExecutableMethodsBytes {
		t.Fatalf("fixture did not exceed total budget: bytes=%d err=%v", len(tooLarge), err)
	}
	bounded := boundDiagnosticMethods(methods)
	raw, err := json.Marshal(bounded)
	if err != nil || len(bounded) == 0 || len(bounded) >= len(methods) || len(raw) > sandboxdiagnostic.MaxExecutableMethodsBytes {
		t.Fatalf("unbounded methods: count=%d bytes=%d err=%v", len(bounded), len(raw), err)
	}
	for index := range bounded {
		if bounded[index].ID != methods[index].ID || bounded[index].SourceDigest != methods[index].SourceDigest || bounded[index].Code != methods[index].Code {
			t.Fatal("budget trimming rewrote frozen method identity")
		}
	}
	if got := boundDiagnosticMethods(nil); len(got) != 0 {
		t.Fatalf("empty method selection changed: %+v", got)
	}
}

func TestDiagnosticLearningCrossProjectMethodsRejectSourceLocationAndInactiveEntries(t *testing.T) {
	t.Parallel()
	f := newDiagnosticLearningFlow(t)
	_, entry := f.candidate(t)
	request := sandboxdiagnostic.Request{Target: f.target, Origin: &sandboxdiagnostic.Origin{ProjectID: "another-project"}}
	if !diagnosticMethodPortable(request, entry, []byte(f.code)) {
		t.Fatal("neutral method could not be independently validated across projects")
	}
	if diagnosticMethodPortable(request, entry, []byte(f.code+" // project")) {
		t.Fatal("source project location crossed project boundary")
	}
	entry.State = "excluded"
	if diagnosticMethodApplicable(request, entry) {
		t.Fatal("excluded method remained injectable")
	}
	entry.State, entry.Executable = "active", nil
	if diagnosticMethodApplicable(request, entry) {
		t.Fatal("experience without executable became injectable")
	}
}
