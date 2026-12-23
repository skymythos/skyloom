package project

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/state"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/processes"
	material "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/material/v1"
)

func (h *sessionWorkspaceHandler) importMaterial(w http.ResponseWriter, r *http.Request) {
	var value material.ImportRequest
	if !decodeEditBody(w, r, &value, int64(maxSessionFileEditBody)) {
		writeEditError(w, &state.WorkspaceEditError{Code: "invalid"})
		return
	}
	content, err := decodeMaterial(value)
	if err != nil {
		writeEditError(w, err)
		return
	}
	if h.editor == nil {
		writeEditError(w, processes.ErrUnavailable)
		return
	}
	result, err := h.prepareMaterial(r.Context(), value, content)
	if err != nil {
		writeEditError(w, err)
		return
	}
	writeSessionJSON(w, http.StatusOK, result)
}

func decodeMaterial(value material.ImportRequest) ([]byte, error) {
	valid := validSessionIdentifier(value.WorkspaceID) && validSessionIdentifier(value.ConversationID) && materialSegment(value.InputID) && materialSegment(value.AttachmentID)
	if !valid || !slices.Contains([]string{".pdf", ".docx", ".xlsx", ".doc", ".xls", ".png", ".jpg", ".webp", ".bin"}, value.Extension) {
		return nil, &state.WorkspaceEditError{Code: "invalid"}
	}
	content, err := base64.StdEncoding.DecodeString(value.ContentBase64)
	if err != nil || len(content) > maxSessionFileUpload || contentRevision(content) != value.ContentDigest {
		return nil, &state.WorkspaceEditError{Code: "invalid"}
	}
	return content, nil
}

func materialSegment(value string) bool {
	return validSessionIdentifier(value) && !strings.ContainsAny(value, "/\\") && value != "." && value != ".."
}

// 素材导入与文件编辑共用 API mutex，不因 Agent 活跃或其他 unknown 而阻塞。
func (h *sessionWorkspaceHandler) prepareMaterial(ctx context.Context, value material.ImportRequest, content []byte) (result material.ImportResult, err error) {
	h.editor.mu.Lock()
	defer h.editor.mu.Unlock()
	if h.editor.closed {
		return result, processes.ErrBusy
	}
	roots, err := h.roots(ctx, value.WorkspaceID, value.ConversationID, "")
	if err != nil {
		return result, err
	}
	root, err := os.OpenRoot(roots.content)
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	inputs, err := openMaterialDirectory(root, "inputs", false)
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, inputs.Close()) }()
	return writeMaterial(inputs, value, content)
}
