package runnerv1

import "testing"

func TestDiagnosticLogRequestAcceptsOnlyTaskOwnedSources(t *testing.T) {
	request := DiagnosticLogsRequest{WorkspaceID: "w", TaskID: "t", WorkNodeID: "n", Source: "attempt_error", Limit: 4096}
	if !request.Valid() {
		t.Fatal("current attempt request rejected")
	}
	for _, source := range []string{"claude_debug", "codex_log"} {
		request.Source = source
		if !request.Valid() {
			t.Fatalf("source rejected: %s", source)
		}
	}
	request.Source = "/etc/passwd"
	if request.Valid() {
		t.Fatal("arbitrary path accepted as source")
	}
	request.Source, request.Attempt = "attempt_error", -1
	if request.Valid() {
		t.Fatal("negative attempt accepted")
	}
}
