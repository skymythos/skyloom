package project

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"syscall"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/state"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/processes"
	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

// NewControlledProjectSessionWorkspaceHandler 接入同一个运行时 authority；旧构造器只能读取文件。
func NewControlledProjectSessionWorkspaceHandler(root, ownerID string, resolver ProjectDirectoryResolver, editor *WorkspaceEditor, activity interface{ Begin() func() }) http.Handler {
	handler := NewProjectSessionWorkspaceHandler(root, ownerID, resolver, activity).(*sessionWorkspaceHandler)
	handler.editor = editor
	return handler
}

func objectIdentity(info os.FileInfo) string {
	value, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	return fmt.Sprintf("%d:%d:%d", value.Dev, value.Ino, info.Mode().Type())
}

func workspaceSourceFence(id, identity string, generation uint64) string {
	return contentRevision([]byte(fmt.Sprintf("%s:%s:%d", id, identity, generation)))
}

func (h *sessionWorkspaceHandler) editResource(ctx context.Context, workspace, conversation string) (state.WorkspaceResource, *os.Root, error) {
	roots, err := h.roots(ctx, workspace, conversation, "")
	if err != nil {
		return state.WorkspaceResource{}, nil, err
	}
	canonical, root, err := openWorkspaceRoot(roots.content)
	if err != nil {
		return state.WorkspaceResource{}, nil, err
	}
	info, err := root.Stat(".")
	if err != nil {
		return state.WorkspaceResource{}, nil, errors.Join(err, root.Close())
	}
	identity := objectIdentity(info)
	id := contentRevision([]byte(canonical))
	resource := state.WorkspaceResource{ID: id, Path: canonical, Identity: identity, Generation: h.editor.generation, ProjectBound: roots.project}
	resource.SourceFence = workspaceSourceFence(id, identity, resource.Generation)
	return resource, root, nil
}

func validBoundEditScope(resource state.WorkspaceResource, scope string) bool {
	if _, ok := sessionScopes[scope]; !ok {
		return false
	}
	return scope != "project" || resource.ProjectBound
}

func validControlTarget(workspace, conversation, client string) bool {
	return validSessionIdentifier(workspace) && validSessionIdentifier(conversation) && validSessionIdentifier(client)
}

func editHolder(owner, client string) string { return contentRevision([]byte(owner + "\x00" + client)) }

func decodeEditBody(w http.ResponseWriter, r *http.Request, value any, limit int64) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	decoder.DisallowUnknownFields()
	return decoder.Decode(value) == nil && decoder.Decode(new(any)) == io.EOF
}

func writeEditError(w http.ResponseWriter, err error) {
	code, status := "unavailable", http.StatusServiceUnavailable
	var fault *state.WorkspaceEditError
	switch {
	case errors.As(err, &fault):
		code, status = fault.Code, http.StatusConflict
		if code == "invalid" {
			status = http.StatusBadRequest
		}
		if code == "forbidden" {
			status = http.StatusForbidden
		}
	case errors.Is(err, agentconversation.ErrConflict):
		code, status = "conflict", http.StatusConflict
	case errors.Is(err, sql.ErrNoRows), errors.Is(err, os.ErrNotExist):
		code, status = "not_found", http.StatusNotFound
	case errors.Is(err, processes.ErrBusy):
		code, status = "writer_busy", http.StatusConflict
	case errors.Is(err, processes.ErrResumeUnsupported):
		code, status = "resume_unsupported", http.StatusConflict
	}
	writeSessionJSON(w, status, map[string]string{"code": code})
}

func (h *sessionWorkspaceHandler) controlEdit(w http.ResponseWriter, r *http.Request, action string) {
	var value workspaceedit.ControlRequest
	if r.Method == http.MethodGet {
		q := r.URL.Query()
		value.WorkspaceID, value.ConversationID, value.ClientID = q.Get("workspaceId"), q.Get("conversationId"), q.Get("clientId")
	} else if !decodeEditBody(w, r, &value, 8<<10) {
		writeEditError(w, &state.WorkspaceEditError{Code: "invalid"})
		return
	}
	if !validControlTarget(value.WorkspaceID, value.ConversationID, value.ClientID) {
		writeEditError(w, &state.WorkspaceEditError{Code: "invalid"})
		return
	}
	resource, root, err := h.editResource(r.Context(), value.WorkspaceID, value.ConversationID)
	if err != nil {
		writeEditError(w, err)
		return
	}
	defer func() { _ = root.Close() }()
	var control workspaceedit.Control
	if action == "query" {
		control, err = h.queryEditControl(r.Context(), resource)
	} else {
		control, err = h.editor.control(r.Context(), resource, editHolder(h.ownerID, value.ClientID), value, action)
	}
	if err != nil {
		writeEditError(w, err)
		return
	}
	writeSessionJSON(w, http.StatusOK, control)
}

func (h *sessionWorkspaceHandler) queryEditControl(ctx context.Context, resource state.WorkspaceResource) (workspaceedit.Control, error) {
	if err := h.editor.store.RegisterWorkspaceResource(ctx, resource); err != nil {
		return workspaceedit.Control{}, err
	}
	return workspaceedit.Control{ResourceID: resource.ID, Generation: resource.Generation, SourceFence: resource.SourceFence, State: "ready"}, nil
}

var workspaceEditRoutes = map[string]struct{ method, action string }{
	"edit-control":         {http.MethodGet, "query"},
	"edit-control/acquire": {http.MethodPost, "acquire"},
	"edit-control/renew":   {http.MethodPost, "renew"},
	"edit-control/release": {http.MethodPost, "release"},
	"file-edit-status":     {http.MethodGet, "status"},
	"file-edit-reconcile":  {http.MethodPost, "reconcile"},
}

func (h *sessionWorkspaceHandler) editRoute(w http.ResponseWriter, r *http.Request) bool {
	base := "/internal/v1/session-workspaces/"
	name := strings.TrimPrefix(r.URL.Path, base)
	route, ok := workspaceEditRoutes[name]
	if !ok {
		return false
	}
	method, action := route.method, route.action

	if r.Method != method {
		methodNotAllowed(w, method)
		return true
	}
	if h.editor == nil {
		writeEditError(w, processes.ErrUnavailable)
		return true
	}
	if action == "status" || action == "reconcile" {
		h.fileEditStatus(w, r, action)
		return true
	}
	h.controlEdit(w, r, action)
	return true
}
