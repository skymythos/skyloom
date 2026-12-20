package project

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/state"
	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

// 手工写入applying/unknown表示真实SQLite在该持久边界崩溃；磁盘状态由独立FS动作构造。
// 此fixture不声称验证生产故障注入或Linux停稳，只验证恢复核对不重放。
func unknownTestReceipt(t *testing.T, handler http.Handler, grant workspaceedit.Control, intent fileIntent, mutation func(*os.Root, fileEvidence) fileEvidence) state.WorkspaceFileReceipt {
	t.Helper()
	h := handler.(*sessionWorkspaceHandler)
	resource, root, err := h.editResource(t.Context(), "workspace-1", "chat-conversation-1")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	scoped, err := root.OpenRoot("inputs")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = scoped.Close() }()
	before, err := inspectEvidence(scoped, intent)
	if err != nil {
		t.Fatal(err)
	}
	intent.Revision = before.Source.Revision
	raw := marshalEvidence(intent)
	record := state.WorkspaceFileReceipt{ResourceID: resource.ID, RequestID: "crash-intent", Digest: contentRevision(raw), HolderID: editHolder("user-1", "client-1"), Generation: grant.Generation, Fence: grant.Fence, Intent: raw}
	receipt, created, err := h.editor.store.ReserveWorkspaceFile(t.Context(), record, grant.GrantID, grant.SourceFence, h.editor.now())
	if err != nil || !created {
		t.Fatalf("reserve crash: %v", err)
	}
	receipt.Before = marshalEvidence(before)
	receipt.Phase = workspaceedit.PhaseApplying
	if err = h.editor.store.AdvanceWorkspaceFile(t.Context(), receipt, workspaceedit.PhaseReserved, h.editor.now()); err != nil {
		t.Fatal(err)
	}
	receipt.Planned = marshalEvidence(mutation(scoped, before))
	receipt.Phase = workspaceedit.PhaseUnknown
	receipt.Result.Code = "interrupted"
	if err = h.editor.store.AdvanceWorkspaceFile(t.Context(), receipt, workspaceedit.PhaseApplying, h.editor.now()); err != nil {
		t.Fatal(err)
	}
	return receipt
}

func TestUnknownRenameAndDeleteRequireBothPathsAndParentIdentity(t *testing.T) {
	t.Parallel()
	for _, scenario := range []struct{ name, action, disturb, want string }{{"rename", "rename", "", "matched"}, {"rename-source-recreated", "rename", "source", "conflict"}, {"rename-same-content-other-object", "rename", "destination", "conflict"}, {"rename-parent-replaced", "rename", "parent", "conflict"}, {"delete", "delete", "", "matched"}, {"delete-source-recreated", "delete", "source", "conflict"}, {"delete-parent-replaced", "delete", "parent", "conflict"}} {
		t.Run(scenario.name, func(t *testing.T) { testUnknownMutation(t, scenario.action, scenario.disturb, scenario.want) })
	}
}

func testUnknownMutation(t *testing.T, action, disturb, want string) {
	t.Helper()
	root, handler, editor, grant := editTestWorkspace(t)
	base := filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "inputs")
	for _, dir := range []string{"from", "to"} {
		if err := os.Mkdir(filepath.Join(base, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(base, "from", "item"), []byte("same bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	intent := fileIntent{Scope: "inputs", Action: action, Path: "from/item"}
	if action == "rename" {
		intent.Destination = "to/item"
	}
	receipt := unknownTestReceipt(t, handler, grant, intent, func(scoped *os.Root, before fileEvidence) fileEvidence {
		planned := before
		planned.Source = fileObject{}
		if action == "rename" {
			planned.Destination = before.Source
			if err := scoped.Rename("from/item", "to/item"); err != nil {
				t.Fatal(err)
			}
		} else {
			if err := scoped.Remove("from/item"); err != nil {
				t.Fatal(err)
			}
		}
		disturbUnknownMutation(t, scoped, action, disturb)
		return planned
	})
	reconcile := workspaceedit.ReconcileRequest{StatusRequest: workspaceedit.StatusRequest{WorkspaceID: "workspace-1", ConversationID: "chat-conversation-1", ClientID: "client-1", Scope: "inputs", RequestID: receipt.RequestID}}
	response := testEditHTTP(t, handler, http.MethodPost, "file-edit-reconcile", reconcile)
	result := assertEditPhase(t, response, "unknown", "interrupted")
	if result.Reconciliation != want {
		t.Fatalf("reconcile=%s want %s", result.Reconciliation, want)
	}
	if want == "conflict" {
		reconcile.Resolution = "adopt_current"
		result = assertEditPhase(t, testEditHTTP(t, handler, http.MethodPost, "file-edit-reconcile", reconcile), "unknown", "interrupted")
		if result.Reconciliation != "adopted" {
			t.Fatal(result)
		}
	}
	stored, err := editor.store.QueryWorkspaceFile(t.Context(), receipt.ResourceID, receipt.RequestID, receipt.HolderID)
	if err != nil || stored.Phase != "unknown" || !stored.WasUnknown || !stored.Resolved {
		t.Fatalf("original uncertainty erased: %+v %v", stored, err)
	}
}

func disturbUnknownMutation(t *testing.T, root *os.Root, action, disturb string) {
	t.Helper()
	write := func(name string) {
		file, err := root.OpenFile(name, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = file.Write([]byte("same bytes")); err != nil {
			t.Fatal(err)
		}
		if err = file.Close(); err != nil {
			t.Fatal(err)
		}
	}
	switch disturb {
	case "source":
		write("from/item")
	case "destination":
		if err := root.Rename("to/item", "to/original"); err != nil {
			t.Fatal(err)
		}
		write("to/item")
	case "parent":
		dir := "from"
		if action == "rename" {
			dir = "to"
		}
		if err := root.Rename(dir, "old-parent"); err != nil {
			t.Fatal(err)
		}
		if err := root.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if action == "rename" {
			write("to/item")
		}
	}
}

func TestUnknownPendingSurvivesReleaseAndDoesNotReplay(t *testing.T) {
	t.Parallel()
	root, handler, _, grant := editTestWorkspace(t)
	file := filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "inputs", "original")
	if err := os.WriteFile(file, []byte("before"), 0600); err != nil {
		t.Fatal(err)
	}
	receipt := unknownTestReceipt(t, handler, grant, fileIntent{Scope: "inputs", Action: "write", Path: "original"}, func(_ *os.Root, before fileEvidence) fileEvidence {
		planned := before
		planned.Source.Identity = "future-different-object"
		planned.Source.Revision = contentRevision([]byte("after"))
		return planned
	})
	released, _ := testEditControl(t, handler, "chat-conversation-1", "client-1", "release", grant)
	if released.Code != http.StatusConflict {
		t.Fatal(released.Body.String())
	}
	blocked, _ := testEditControl(t, handler, "chat-conversation-1", "second-client", "acquire", workspaceedit.Control{})
	if blocked.Code != http.StatusConflict {
		t.Fatalf("pending command bypassed: %d %s", blocked.Code, blocked.Body.String())
	}
	assertEditPhase(t, submitTestEdit(t, handler, grant, "independent-intent", "create", "other", "", "unblocked", ""), "completed", "")
	reconcile := workspaceedit.ReconcileRequest{StatusRequest: workspaceedit.StatusRequest{WorkspaceID: "workspace-1", ConversationID: "chat-conversation-1", ClientID: "client-1", Scope: "inputs", RequestID: receipt.RequestID}}
	result := assertEditPhase(t, testEditHTTP(t, handler, http.MethodPost, "file-edit-reconcile", reconcile), "unknown", "interrupted")
	if result.Reconciliation != "not_applied" {
		t.Fatal(result)
	}
	data, err := os.ReadFile(file)
	if err != nil || string(data) != "before" {
		t.Fatalf("unknown intent replayed: %q %v", data, err)
	}
}

func TestApplyingUnknownMatchedReceiptReturnsAuthoritativeCurrentRevision(t *testing.T) {
	t.Parallel()
	root, handler, editor, grant := editTestWorkspace(t)
	base := filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "inputs")
	file := filepath.Join(base, "matched.txt")
	if err := os.WriteFile(file, []byte("before"), 0600); err != nil {
		t.Fatal(err)
	}
	content := []byte("applied before crash")
	intent := fileIntent{Scope: "inputs", Action: "write", Path: "matched.txt"}
	receipt := unknownTestReceipt(t, handler, grant, intent, func(scoped *os.Root, before fileEvidence) fileEvidence {
		writer, err := scoped.OpenFile("matched.txt", os.O_WRONLY|os.O_TRUNC, 0600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = writer.Write(content); err != nil {
			t.Fatal(err)
		}
		if err = writer.Sync(); err != nil {
			t.Fatal(err)
		}
		if err = writer.Close(); err != nil {
			t.Fatal(err)
		}
		planned := before
		planned.Source.Revision = contentRevision(content)
		planned.Source.Size = int64(len(content))
		return planned
	})
	reconcile := workspaceedit.ReconcileRequest{StatusRequest: workspaceedit.StatusRequest{
		WorkspaceID: "workspace-1", ConversationID: "chat-conversation-1", ClientID: "client-1", Scope: "inputs", RequestID: receipt.RequestID,
	}}
	var result workspaceedit.FileEditResult
	response := testEditHTTP(t, handler, http.MethodPost, "file-edit-reconcile", reconcile)
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &result) != nil {
		t.Fatalf("reconcile=%d %s", response.Code, response.Body.String())
	}
	if result.Phase != "unknown" || result.Code != "interrupted" || result.Reconciliation != "matched" || result.Path != intent.Path || result.Revision != contentRevision(content) {
		t.Fatalf("matched result lost applied file identity: %#v", result)
	}
	stored, err := editor.store.QueryWorkspaceFile(t.Context(), receipt.ResourceID, receipt.RequestID, receipt.HolderID)
	if err != nil || stored.Phase != "unknown" || !stored.WasUnknown || !stored.Resolved || stored.Result.Revision != contentRevision(content) {
		t.Fatalf("matched settlement erased uncertainty or revision: %#v err=%v", stored, err)
	}
	actual, err := os.ReadFile(file)
	if err != nil || string(actual) != string(content) {
		t.Fatalf("disk=%q err=%v", actual, err)
	}
}
