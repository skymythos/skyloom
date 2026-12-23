package project

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

func TestMissingReceiptRequiresDurableSealBeforeLatePOSTIsRejected(t *testing.T) {
	t.Parallel()
	root, handler, _, grant := editTestWorkspace(t)
	status := workspaceedit.StatusRequest{WorkspaceID: "workspace-1", ConversationID: "chat-conversation-1", ClientID: "client-1", Scope: "inputs", RequestID: "delayed-post"}
	missing := testEditHTTP(t, handler, http.MethodGet, "file-edit-status?workspaceId=workspace-1&conversationId=chat-conversation-1&clientId=client-1&scope=inputs&requestId=delayed-post", nil)
	if missing.Code != http.StatusNotFound {
		t.Fatal(missing.Code, missing.Body.String())
	}
	unsafe := testEditHTTP(t, handler, http.MethodPost, "file-edit-reconcile", workspaceedit.ReconcileRequest{StatusRequest: status})
	if unsafe.Code != http.StatusConflict {
		t.Fatal("missing source was allowed to seal", unsafe.Body.String())
	}
	seal := workspaceedit.ReconcileRequest{StatusRequest: status, ResourceID: grant.ResourceID, SourceFence: grant.SourceFence, Generation: grant.Generation}
	assertEditPhase(t, testEditHTTP(t, handler, http.MethodPost, "file-edit-reconcile", seal), "rejected", "not_started")
	late := submitTestEdit(t, handler, grant, "delayed-post", "create", "must-not-exist", "", "late", "")
	if late.Code != http.StatusConflict {
		t.Fatal("late original command executed", late.Body.String())
	}
	file := filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1", "inputs", "must-not-exist")
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("late command touched disk", err)
	}
	assertEditPhase(t, testEditHTTP(t, handler, http.MethodPost, "file-edit-reconcile", seal), "rejected", "not_started")
	released, _ := testEditControl(t, handler, "chat-conversation-1", "client-1", "release", grant)
	if released.Code != http.StatusConflict {
		t.Fatal("settled command kept lease blocked", released.Body.String())
	}
}

func TestUnknownReconcileRejectsReplacedRootEvenWhenScopedParentWasPreserved(t *testing.T) {
	t.Parallel()
	root, handler, editor, grant := editTestWorkspace(t)
	base := filepath.Join(root, "sessions", "workspace-1", "chat-conversation-1")
	if err := os.WriteFile(filepath.Join(base, "inputs", "item"), []byte("value"), 0600); err != nil {
		t.Fatal(err)
	}
	receipt := unknownTestReceipt(t, handler, grant, fileIntent{Scope: "inputs", Action: "delete", Path: "item"}, func(scoped *os.Root, before fileEvidence) fileEvidence {
		if err := scoped.Remove("item"); err != nil {
			t.Fatal(err)
		}
		before.Source = fileObject{}
		return before
	})
	if err := os.Rename(base, base+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(base, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(base+"-old", "inputs"), filepath.Join(base, "inputs")); err != nil {
		t.Fatal(err)
	}
	value := workspaceedit.ReconcileRequest{StatusRequest: workspaceedit.StatusRequest{WorkspaceID: "workspace-1", ConversationID: "chat-conversation-1", ClientID: "client-1", Scope: "inputs", RequestID: receipt.RequestID}}
	response := testEditHTTP(t, handler, http.MethodPost, "file-edit-reconcile", value)
	if response.Code != http.StatusConflict {
		t.Fatal("new root accepted old evidence", response.Body.String())
	}
	stored, err := editor.store.QueryWorkspaceFile(t.Context(), receipt.ResourceID, receipt.RequestID, receipt.HolderID)
	if err != nil || stored.Resolved || stored.Phase != "unknown" {
		t.Fatal("source change erased original uncertainty", stored, err)
	}
}
