package project

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/safefs"
	"io/fs"
	"net/http"
	"os"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/state"
	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

func (h *sessionWorkspaceHandler) fileEditStatus(w http.ResponseWriter, r *http.Request, action string) {
	value, ok := decodeEditStatus(w, r, action)
	if !ok {
		return
	}

	resource, root, err := h.editResource(r.Context(), value.WorkspaceID, value.ConversationID)
	if err != nil {
		writeEditError(w, err)
		return
	}
	defer func() { _ = root.Close() }()
	if !validBoundEditScope(resource, value.Scope) {
		writeEditError(w, &state.WorkspaceEditError{Code: "invalid"})
		return
	}
	if err = h.editor.store.CheckWorkspaceResource(r.Context(), resource); err != nil {
		writeEditError(w, err)
		return
	}
	receipt, err := h.lookupFileEdit(r.Context(), resource, value, action)
	if err != nil {
		writeEditError(w, err)
		return
	}
	intent, decodeErr := decodeReceiptIntent(receipt.Intent, value.Scope)
	if decodeErr != nil {
		writeEditError(w, &state.WorkspaceEditError{Code: "invalid"})
		return
	}
	if action == "reconcile" {
		scoped, openErr := boundEditScope(root, intent.Scope)
		if openErr != nil {
			writeEditError(w, openErr)
			return
		}
		defer func() { _ = scoped.Close() }()
		receipt, err = h.editor.reconcile(r.Context(), resource, scoped, receipt, intent, value.Resolution)
	}
	if err != nil {
		writeEditError(w, err)
		return
	}
	writeSessionJSON(w, http.StatusOK, receipt.Result)
}

func (h *sessionWorkspaceHandler) lookupFileEdit(ctx context.Context, resource state.WorkspaceResource, value workspaceedit.ReconcileRequest, action string) (state.WorkspaceFileReceipt, error) {
	holder := editHolder(h.ownerID, value.ClientID)
	receipt, err := h.editor.store.QueryWorkspaceFile(ctx, resource.ID, value.RequestID, holder)
	if action != "reconcile" || !errors.Is(err, sql.ErrNoRows) {
		return receipt, err
	}
	if value.ResourceID != resource.ID || value.Generation != resource.Generation || value.SourceFence != resource.SourceFence {
		return receipt, &state.WorkspaceEditError{Code: "source_changed"}
	}
	h.editor.mu.Lock()
	defer h.editor.mu.Unlock()
	if err = h.editor.store.CheckWorkspaceResource(ctx, resource); err != nil {
		return receipt, err
	}
	return h.editor.store.SealWorkspaceFile(ctx, resource, value.RequestID, holder, value.Scope, h.editor.now())
}

func decodeEditStatus(w http.ResponseWriter, r *http.Request, action string) (workspaceedit.ReconcileRequest, bool) {
	var value workspaceedit.ReconcileRequest
	if action == "status" {
		q := r.URL.Query()
		value.StatusRequest = workspaceedit.StatusRequest{WorkspaceID: q.Get("workspaceId"), ConversationID: q.Get("conversationId"), ClientID: q.Get("clientId"), Scope: q.Get("scope"), RequestID: q.Get("requestId")}
	} else if !decodeEditBody(w, r, &value, 8<<10) {
		writeEditError(w, &state.WorkspaceEditError{Code: "invalid"})
		return value, false
	}
	if !validControlTarget(value.WorkspaceID, value.ConversationID, value.ClientID) || !validSessionIdentifier(value.RequestID) || value.Resolution != "" && value.Resolution != "adopt_current" {
		writeEditError(w, &state.WorkspaceEditError{Code: "invalid"})
		return value, false
	}
	return value, true
}

// reconcile 在旧 applier 退出后才核对；仅相同对象与双路径/父目录证据能自动解除 unknown。
func (e *WorkspaceEditor) reconcile(ctx context.Context, resource state.WorkspaceResource, root *os.Root, old state.WorkspaceFileReceipt, intent fileIntent, resolution string) (state.WorkspaceFileReceipt, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	receipt, err := e.recoverFileReceipt(ctx, resource, old)
	if err != nil || !receiptNeedsReconcile(receipt) {
		return receipt, err
	}
	safe, err := safefs.OpenRoot(root)
	if err != nil {
		return receipt, err
	}
	defer func() { _ = safe.Close() }()
	if err = safe.Pin(intent.Path, intent.Destination); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return receipt, err
	}
	current, err := inspectEvidence(safe, intent)
	if err != nil {
		return receipt, err
	}
	status, err := classifyFileRecovery(receipt, current, resolution)
	if err != nil {
		return receipt, err
	}

	receipt.Result.Reconciliation, receipt.Resolved = status, status != "conflict"
	receipt.After = marshalEvidence(current)
	if status == "matched" {
		setFileResult(&receipt, intent, current)
	}
	if err = e.store.AdvanceWorkspaceFile(ctx, receipt, workspaceedit.PhaseUnknown, e.now()); err != nil {
		return receipt, err
	}
	receipt.Result.UpdatedAt = e.now()
	return receipt, nil
}

func (e *WorkspaceEditor) recoverFileReceipt(ctx context.Context, resource state.WorkspaceResource, old state.WorkspaceFileReceipt) (state.WorkspaceFileReceipt, error) {
	if err := e.store.CheckWorkspaceResource(ctx, resource); err != nil {
		return old, err
	}
	if old.Generation != resource.Generation {
		return old, &state.WorkspaceEditError{Code: "source_changed"}
	}
	if err := e.store.RecoverWorkspaceFiles(ctx, e.now()); err != nil {
		return old, err
	}
	return e.store.QueryWorkspaceFile(ctx, resource.ID, old.RequestID, old.HolderID)
}

func classifyFileRecovery(receipt state.WorkspaceFileReceipt, current fileEvidence, resolution string) (string, error) {
	if resolution == "adopt_current" {
		return "adopted", nil
	}
	before, planned := recoveryEvidence(receipt.Before), recoveryEvidence(receipt.Planned)
	if planned != nil && current == *planned {
		return "matched", nil
	}
	// 首次证据落库前也可能崩溃；缺少证据只能保留冲突，不能冒充未执行。
	if before == nil {
		return "conflict", nil
	}
	// not_applied 仅表示当前匹配 before；不能证明原动作从未发生。
	if current == *before {
		return "not_applied", nil
	}
	return "conflict", nil
}

// recoveryEvidence 将缺失、null、损坏证据保留为未知，而不是不存在文件的零值证据。
func recoveryEvidence(raw []byte) *fileEvidence {
	var value *fileEvidence
	if json.Unmarshal(raw, &value) != nil {
		return nil
	}
	return value
}

func decodeReceiptIntent(raw []byte, scope string) (fileIntent, error) {
	var intent fileIntent
	if err := json.Unmarshal(raw, &intent); err != nil {
		return intent, err
	}
	if intent.Scope != scope {
		return intent, &state.WorkspaceEditError{Code: "invalid"}
	}
	return intent, nil
}

func receiptNeedsReconcile(receipt state.WorkspaceFileReceipt) bool {
	return receipt.Phase == workspaceedit.PhaseUnknown && !receipt.Resolved
}
