package conversationworkspace

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

const (
	MaxFileUploadBytes        = 8 << 20
	MaxFileUploadBase64Length = ((MaxFileUploadBytes + 2) / 3) * 4
	MaxFileUploadRequestBytes = MaxFileUploadBase64Length + (16 << 10)
)

type FileEditRequest = workspaceedit.FileEditRequest
type FileEditResult = workspaceedit.FileEditResult

// RuntimeCodeError carries a known Runner command fault through the CP while
// retaining the legacy sentinel used by existing errors.Is callers.
type RuntimeCodeError struct {
	Status int
	Code   string
	cause  error
}

func (e *RuntimeCodeError) Error() string { return e.Code }
func (e *RuntimeCodeError) Unwrap() error { return e.cause }

func knownEditControlCode(code string) bool {
	switch strings.TrimSpace(code) {
	case "grant_required", "stale", "grant_stale", "grant_busy", "file_command_pending", "source_changed", "request_id_conflict",
		"invalid", "forbidden", "not_found", "unavailable", "receipt_stale", "writer_busy", "resume_unsupported",
		"writers_busy", "writer_unproven", "digest_conflict", "revision_conflict", "state_unavailable":
		return true
	default:
		return false
	}
}

func legacyRuntimeError(status int) error {
	switch status {
	case http.StatusBadRequest:
		return ErrInvalid
	case http.StatusConflict:
		return ErrConflict
	case http.StatusForbidden:
		return ErrForbidden
	case http.StatusNotFound:
		return ErrNotFound
	default:
		return ErrUnavailable
	}
}

func runtimeError(status int, code string) error {
	if knownEditControlCode(code) {
		return &RuntimeCodeError{Status: status, Code: code, cause: legacyRuntimeError(status)}
	}
	return legacyRuntimeError(status)
}

func (service *Service) EditFile(ctx context.Context, principal iam.Principal, value FileEditRequest) (FileEditResult, error) {
	if err := authorize(principal, value.WorkspaceID, value.ConversationID); err != nil {
		return FileEditResult{}, err
	}
	if !validScope(Scope(value.Scope)) || !validFilePath(value.Path) || !validEditIntent(value) {
		return FileEditResult{}, ErrInvalid
	}
	switch value.Action {
	case "write", "create":
		// 文本编辑继续限制在单个编辑分块内；较大的二进制内容只能通过独立 upload 动作导入。
		if len(value.ContentBase64) > 350000 {
			return FileEditResult{}, ErrInvalid
		}
	case "upload":
		if (Scope(value.Scope) != ScopeInputs && Scope(value.Scope) != ScopeArtifacts) || len(value.ContentBase64) > MaxFileUploadBase64Length {
			return FileEditResult{}, ErrInvalid
		}
		content, err := base64.StdEncoding.DecodeString(value.ContentBase64)
		if err != nil || len(content) > MaxFileUploadBytes {
			return FileEditResult{}, ErrInvalid
		}
	case "mkdir", "delete":
	case "rename":
		if !validFilePath(value.Destination) {
			return FileEditResult{}, ErrInvalid
		}
	default:
		return FileEditResult{}, ErrInvalid
	}
	body, _ := json.Marshal(value)
	var result FileEditResult
	_, err := service.request(ctx, principal, http.MethodPost, "/internal/v1/session-workspaces/file-edit", nil, bytes.NewReader(body), &result)
	if err != nil {
		return FileEditResult{}, err
	}
	if result.Phase == "" {
		return FileEditResult{}, ErrUnavailable
	}
	return result, nil
}

func validEditIntent(value FileEditRequest) bool {
	return validIdentifier(value.ClientID) && validIdentifier(value.RequestID) &&
		value.Generation > 0 && validIdentifier(value.SourceFence)
}
