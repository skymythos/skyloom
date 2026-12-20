package project

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/state"
	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

func TestReservedCrashWithoutEvidenceCanAdoptCurrent(t *testing.T) {
	t.Parallel()
	_, handler, editor, control := editTestWorkspace(t)
	h := handler.(*sessionWorkspaceHandler)
	resource, root, err := h.editResource(t.Context(), "workspace-1", "chat-conversation-1")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	intent := fileIntent{Scope: "inputs", Action: "create", Path: "removed-parent/new"}
	raw := marshalEvidence(intent)
	record := state.WorkspaceFileReceipt{ResourceID: resource.ID, RequestID: "reserved-crash", Digest: contentRevision(raw), HolderID: editHolder("user-1", "client-1"), Generation: control.Generation, Intent: raw}
	receipt, created, err := editor.store.ReserveWorkspaceFile(t.Context(), record, "", control.SourceFence, editor.now())
	if err != nil || !created {
		t.Fatalf("reserve: %v", err)
	}
	request := workspaceedit.ReconcileRequest{StatusRequest: workspaceedit.StatusRequest{WorkspaceID: "workspace-1", ConversationID: "chat-conversation-1", ClientID: "client-1", Scope: "inputs", RequestID: receipt.RequestID}}
	result := assertEditPhase(t, testEditHTTP(t, handler, http.MethodPost, "file-edit-reconcile", request), "unknown", "")
	if result.Reconciliation != "conflict" {
		t.Fatalf("missing evidence claimed an outcome: %+v", result)
	}
	request.Resolution = "adopt_current"
	result = assertEditPhase(t, testEditHTTP(t, handler, http.MethodPost, "file-edit-reconcile", request), "unknown", "")
	stored, err := editor.store.QueryWorkspaceFile(t.Context(), receipt.ResourceID, receipt.RequestID, receipt.HolderID)
	if err != nil || result.Reconciliation != "adopted" || !stored.Resolved || !stored.WasUnknown {
		t.Fatalf("adopt failed: %+v %+v %v", result, stored, err)
	}
}

func TestUnknownDeleteWithRemovedParentCanAdoptWithoutReplay(t *testing.T) {
	t.Parallel()
	root, handler, editor, control := editTestWorkspace(t)
	base := filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "inputs")
	parent := filepath.Join(base, "removed-parent")
	if err := os.Mkdir(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "file"), []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	intent := fileIntent{Scope: "inputs", Action: "delete", Path: "removed-parent/file"}
	receipt := unknownTestReceipt(t, handler, control, intent, func(scoped *os.Root, before fileEvidence) fileEvidence {
		if err := scoped.RemoveAll("removed-parent"); err != nil {
			t.Fatal(err)
		}
		before.Source = fileObject{}
		return before
	})
	request := workspaceedit.ReconcileRequest{StatusRequest: workspaceedit.StatusRequest{WorkspaceID: "workspace-1", ConversationID: "chat-conversation-1", ClientID: "client-1", Scope: "inputs", RequestID: receipt.RequestID}}
	result := assertEditPhase(t, testEditHTTP(t, handler, http.MethodPost, "file-edit-reconcile", request), "unknown", "interrupted")
	if result.Reconciliation != "conflict" {
		t.Fatalf("lost parent identity ignored: %+v", result)
	}
	request.Resolution = "adopt_current"
	result = assertEditPhase(t, testEditHTTP(t, handler, http.MethodPost, "file-edit-reconcile", request), "unknown", "interrupted")
	stored, err := editor.store.QueryWorkspaceFile(t.Context(), receipt.ResourceID, receipt.RequestID, receipt.HolderID)
	if err != nil || result.Reconciliation != "adopted" || !stored.Resolved {
		t.Fatalf("removed parent cannot be adopted: %+v %+v %v", result, stored, err)
	}
	if _, err = os.Stat(parent); !os.IsNotExist(err) {
		t.Fatalf("recovery recreated removed parent: %v", err)
	}
}
