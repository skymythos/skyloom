package project

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"os"
	"time"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/safefs"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/state"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/processes"
	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

func parseFileIntent(value workspaceedit.FileEditRequest) (fileIntent, []byte, error) {
	if !validControlTarget(value.WorkspaceID, value.ConversationID, value.ClientID) {
		return fileIntent{}, nil, &state.WorkspaceEditError{Code: "invalid"}
	}
	return parseBoundFileIntent(value)
}

func parseBoundFileIntent(value workspaceedit.FileEditRequest) (fileIntent, []byte, error) {
	intent := fileIntent{Scope: value.Scope, Action: value.Action, Path: value.Path, Destination: value.Destination, Revision: value.Revision}
	if !validFileAuthorization(value) {
		return intent, nil, &state.WorkspaceEditError{Code: "invalid"}
	}
	if _, ok := sessionScopes[value.Scope]; !ok {
		return intent, nil, &state.WorkspaceEditError{Code: "invalid"}
	}
	content, err := base64.StdEncoding.DecodeString(value.ContentBase64)
	if err != nil || len(content) > maxSessionFileUpload {
		return intent, nil, &state.WorkspaceEditError{Code: "invalid"}
	}
	if !validEditContent(value, content) {
		return intent, nil, &state.WorkspaceEditError{Code: "invalid"}
	}
	intent.ContentHash = contentRevision(content)
	return intent, content, nil
}

func validFileAuthorization(value workspaceedit.FileEditRequest) bool {
	if !validSessionIdentifier(value.ClientID) {
		return false
	}
	return validSessionIdentifier(value.RequestID) && value.Generation > 0 && value.SourceFence != ""
}

func validEditContent(value workspaceedit.FileEditRequest, content []byte) bool {
	if value.Action != "rename" && value.Destination != "" {
		return false
	}
	switch value.Action {
	case "write", "create":
		return len(content) <= maxSessionFileChunk && utf8.Valid(content) && bytes.IndexByte(content, 0) < 0
	case "upload":
		return value.Scope == "inputs" || value.Scope == "artifacts"
	case "mkdir", "delete", "rename":
		return value.ContentBase64 == ""
	}
	return false
}

func boundEditScope(root *os.Root, scope string) (*os.Root, error) {
	if scope == "project" {
		return root.OpenRoot(".")
	}
	return safefs.ScopeRoot(root, scope)
}

func (h *sessionWorkspaceHandler) edit(w http.ResponseWriter, r *http.Request) {
	if h.editor == nil {
		writeEditError(w, processes.ErrUnavailable)
		return
	}
	var value workspaceedit.FileEditRequest
	if !decodeEditBody(w, r, &value, int64(maxSessionFileEditBody)) {
		writeEditError(w, &state.WorkspaceEditError{Code: "invalid"})
		return
	}
	intent, content, err := parseFileIntent(value)
	if err != nil {
		writeEditError(w, err)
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
	scoped, err := boundEditScope(root, value.Scope)
	if err != nil {
		writeEditError(w, err)
		return
	}
	defer func() { _ = scoped.Close() }()
	if !validIntentPaths(scoped, intent) {
		writeEditError(w, &state.WorkspaceEditError{Code: "invalid"})
		return
	}
	result, err := h.editor.command(r.Context(), resource, scoped, editHolder(h.ownerID, value.ClientID), value, intent, content)
	if err != nil {
		writeEditError(w, err)
		return
	}
	writeSessionJSON(w, http.StatusOK, result.Result)
}

func validIntentPaths(root *os.Root, intent fileIntent) bool {
	return editablePath(root, intent.Path) && (intent.Action != "rename" || editablePath(root, intent.Destination))
}

func (e *WorkspaceEditor) command(parent context.Context, resource state.WorkspaceResource, root *os.Root, holder string, value workspaceedit.FileEditRequest, intent fileIntent, content []byte) (state.WorkspaceFileReceipt, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return state.WorkspaceFileReceipt{}, errors.New("workspace editor closed")
	}
	if err := e.store.RegisterWorkspaceResource(parent, resource); err != nil {
		return state.WorkspaceFileReceipt{}, err
	}
	receipt := state.WorkspaceFileReceipt{ResourceID: resource.ID, RequestID: value.RequestID, HolderID: holder, Generation: value.Generation, Fence: value.Fence, Intent: marshalEvidence(intent)}
	receipt.Digest = contentRevision(receipt.Intent)
	reserved, created, err := e.store.ReserveWorkspaceFile(parent, receipt, value.GrantID, value.SourceFence, e.now())
	if err != nil || !created {
		return reserved, err
	}
	// 从此处起必须落一个可恢复结果。请求断开不释放 owner，不把原意图交给新 applier。
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 30*time.Second)
	defer cancel()
	safe, openErr := safefs.OpenRoot(root)
	if openErr != nil {
		return reserved, openErr
	}
	defer func() { _ = safe.Close() }()
	pinErr := safe.Pin(intent.Path, intent.Destination)
	before, inspectErr := inspectEvidence(safe, intent)
	inspectErr = errors.Join(pinErr, inspectErr)
	code := "invalid"
	if inspectErr == nil {
		code = validateFileBefore(safe, intent, before)
	}
	reserved.Before, reserved.Result.Path = marshalEvidence(before), intent.Path
	if code != "" {
		reserved.Phase, reserved.Result.Code = workspaceedit.PhaseRejected, code
		err = e.store.AdvanceWorkspaceFile(ctx, reserved, workspaceedit.PhaseReserved, e.now())
		reserved.Result.Phase, reserved.Result.UpdatedAt = reserved.Phase, e.now()
		return reserved, err
	}
	return e.applyFile(ctx, safe, intent, content, reserved, before), nil
}
