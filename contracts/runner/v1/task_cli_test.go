package runnerv1

import "testing"

func TestTaskCLIContinuationScopeRequiresSessionAndMessageTogether(t *testing.T) {
	r := TaskCLIRequest{WorkspaceID: "w", TaskID: "t", WorkNodeID: "n", Attempt: 1, RuntimeGeneration: 1, ExecutionGeneration: 1}
	if !r.Valid() {
		t.Fatal("initial execution rejected")
	}
	r.SessionID = "native"
	if r.Valid() {
		t.Fatal("missing message accepted")
	}
	r.MessageID = "message"
	if !r.Valid() {
		t.Fatal("continuation rejected")
	}
	r.SessionID = ""
	if r.Valid() {
		t.Fatal("missing session accepted")
	}
}
