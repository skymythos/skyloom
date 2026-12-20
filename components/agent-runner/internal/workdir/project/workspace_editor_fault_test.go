package project

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

func receiptFaultTrigger(t *testing.T, root, statement string) func() {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(root, ".fusion", "workspace-edit-state", "execution.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(t.Context(), "PRAGMA busy_timeout=5000"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(t.Context(), statement); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	drop := func() {
		once.Do(func() {
			if _, err := db.ExecContext(t.Context(), "DROP TRIGGER receipt_fault"); err != nil {
				t.Error(err)
			}
			if err := db.Close(); err != nil {
				t.Error(err)
			}
		})
	}
	t.Cleanup(drop)
	return drop
}

// 真SQLite trigger在实际持久phase边界失败；正常HTTP仍走生产applier和真实磁盘。
func TestReceiptCommitFaultDoesNotReplayFilesystemEffects(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, statement, stored, recovered, disk string }{
		{"before-applying", `CREATE TRIGGER receipt_fault BEFORE UPDATE ON workspace_file_receipts WHEN NEW.phase='applying' BEGIN SELECT RAISE(ABORT,'injected applying failure'); END`, "reserved", "unknown", ""},
		{"after-temp-sync", `CREATE TRIGGER receipt_fault BEFORE UPDATE ON workspace_file_receipts WHEN OLD.phase='applying' AND NEW.phase='applying' BEGIN SELECT RAISE(ABORT,'injected planned receipt failure'); END`, "unknown", "unknown", ""},
		{"after-rename-sync", `CREATE TRIGGER receipt_fault BEFORE UPDATE ON workspace_file_receipts WHEN NEW.phase='applied' BEGIN SELECT RAISE(ABORT,'injected applied receipt failure'); END`, "unknown", "unknown", "payload"},
		{"after-applied", `CREATE TRIGGER receipt_fault BEFORE UPDATE ON workspace_file_receipts WHEN NEW.phase='completed' BEGIN SELECT RAISE(ABORT,'injected completion failure'); END`, "applied", "completed", "payload"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) { testReceiptCommitFault(t, test.statement, test.stored, test.recovered, test.disk) })
	}
}

func testReceiptCommitFault(t *testing.T, trigger, storedPhase, recoveredPhase, disk string) {
	t.Helper()
	root, handler, _, grant := editTestWorkspace(t)
	drop := receiptFaultTrigger(t, root, trigger)
	response := submitTestEdit(t, handler, grant, "commit-fault", "create", "fault-file", "", "payload", "")
	assertEditPhase(t, response, "unknown", "receipt_unavailable")
	statusRoute := "file-edit-status?workspaceId=workspace-1&conversationId=chat-conversation-1&clientId=client-1&scope=inputs&requestId=commit-fault"
	observed := testEditHTTP(t, handler, http.MethodGet, statusRoute, nil)
	result := decodeTestReceipt(t, observed)
	if result.Phase != storedPhase {
		t.Fatalf("stored phase=%s want %s", result.Phase, storedPhase)
	}
	assertFaultDisk(t, root, disk)
	drop()
	reconcile := workspaceedit.ReconcileRequest{StatusRequest: workspaceedit.StatusRequest{WorkspaceID: "workspace-1", ConversationID: "chat-conversation-1", ClientID: "client-1", Scope: "inputs", RequestID: "commit-fault"}}
	reconciled := decodeTestReceipt(t, testEditHTTP(t, handler, http.MethodPost, "file-edit-reconcile", reconcile))
	if reconciled.Phase != recoveredPhase {
		t.Fatalf("recovered phase=%s want %s", reconciled.Phase, recoveredPhase)
	}
	replay := decodeTestReceipt(t, submitTestEdit(t, handler, grant, "commit-fault", "create", "fault-file", "", "payload", ""))
	if replay.Phase != recoveredPhase {
		t.Fatalf("replay changed receipt: %+v", replay)
	}
	assertFaultDisk(t, root, disk)
}

func decodeTestReceipt(t *testing.T, response *httptest.ResponseRecorder) workspaceedit.FileEditResult {
	t.Helper()
	var result workspaceedit.FileEditResult
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &result) != nil {
		t.Fatalf("receipt %d %s", response.Code, response.Body.String())
	}
	return result
}

func assertFaultDisk(t *testing.T, root, want string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "inputs", "fault-file"))
	if want == "" {
		if !os.IsNotExist(err) {
			t.Fatalf("file effect occurred before receipt admitted applying: %q %v", data, err)
		}
		return
	}
	if err != nil || string(data) != want {
		t.Fatalf("file content=%q error=%v", data, err)
	}
}

func TestMissingParentProducesPersistentUnknownWithoutCreatingTarget(t *testing.T) {
	t.Parallel()
	root, handler, _, grant := editTestWorkspace(t)
	response := submitTestEdit(t, handler, grant, "missing-parent", "create", "missing/file", "", "payload", "")
	assertEditPhase(t, response, "rejected", "invalid")
	if _, err := os.Stat(filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "inputs", "missing", "file")); !os.IsNotExist(err) {
		t.Fatal("missing parent mutation escaped")
	}
	status := testEditHTTP(t, handler, http.MethodGet, "file-edit-status?workspaceId=workspace-1&conversationId=chat-conversation-1&clientId=client-1&scope=inputs&requestId=missing-parent", nil)
	assertEditPhase(t, status, "rejected", "invalid")
}
