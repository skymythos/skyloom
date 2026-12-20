package project

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/state"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/processes"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/safefs"
	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
	taskworkspace "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/task/v1"
)

// TaskWorkspaceFiles 复用 Bot 的文件 applier 和持久回执；目录必须来自 Runner 精确绑定。
type TaskWorkspaceFiles struct {
	root   string
	editor *WorkspaceEditor

	closeIDE func(context.Context) error
}

// SetIDECloser 只由组合根在开放RPC前设置；关闭只针对本Task Runtime拥有的IDE。
func (f *TaskWorkspaceFiles) SetIDECloser(closeIDE func(context.Context) error) {
	f.closeIDE = closeIDE
}

func NewTaskWorkspaceFiles(root string, editor *WorkspaceEditor) *TaskWorkspaceFiles {
	return &TaskWorkspaceFiles{root: root, editor: editor}
}

// Execute 的调用方必须在整个动作期间保持 Task attempt 的 transition 锁。
func (f *TaskWorkspaceFiles) Execute(ctx context.Context, request taskworkspace.Request, directory, actor string) (taskworkspace.Response, error) {
	var response taskworkspace.Response
	if !request.Valid() || actor == "" || !filepath.IsAbs(directory) || f.editor == nil {
		return response, taskFileInvalid()
	}
	if request.Operation == "close_ide" {
		if decodeTaskPayload(request.Payload, &struct{}{}) != nil {
			return response, taskFileInvalid()
		}
		if f.closeIDE == nil {
			return response, processes.ErrUnavailable
		}
		err := f.closeIDE(ctx)
		return taskworkspace.Response{Target: request.Target, Area: request.Area, Payload: json.RawMessage(`{}`)}, err
	}
	root, resource, err := f.open(ctx, directory)
	if err != nil {
		return response, err
	}
	defer func() { _ = root.Close() }()
	value, err := f.dispatch(ctx, request, actor, root, resource)
	if err != nil {
		return response, err
	}
	payload, err := json.Marshal(value)
	return taskworkspace.Response{Target: request.Target, Area: request.Area, Payload: payload}, err
}

func (f *TaskWorkspaceFiles) open(ctx context.Context, directory string) (*os.Root, state.WorkspaceResource, error) {
	var resource state.WorkspaceResource
	boundary, err := os.OpenRoot(f.root)
	if err != nil {
		return nil, resource, err
	}
	defer func() { _ = boundary.Close() }()
	relative, err := filepath.Rel(f.root, directory)
	if err != nil || !filepath.IsLocal(relative) {
		return nil, resource, taskFileInvalid()
	}
	if err = ensureTaskFileDirectory(ctx, boundary, relative); err != nil {
		return nil, resource, err
	}
	pinned, err := safefs.ScopeRoot(boundary, relative)
	if err != nil {
		return nil, resource, taskFileInvalid()
	}
	defer func() { _ = pinned.Close() }()
	expected, err := pinned.Stat(".")
	if err != nil {
		return nil, resource, err
	}
	canonical, err := filepath.EvalSymlinks(directory)
	if err != nil || !pathWithin(f.root, canonical) {
		return nil, resource, taskFileInvalid()
	}
	root, err := os.OpenRoot(canonical)
	if err != nil {
		return nil, resource, err
	}
	info, err := root.Stat(".")
	if err != nil {
		return nil, resource, errors.Join(err, root.Close())
	}
	if !os.SameFile(expected, info) {
		return nil, resource, errors.Join(taskFileInvalid(), root.Close())
	}
	resource = state.WorkspaceResource{ID: contentRevision([]byte(canonical)), Path: canonical, Identity: objectIdentity(info), Generation: f.editor.generation, ProjectBound: true}
	resource.SourceFence = workspaceSourceFence(resource.ID, resource.Identity, resource.Generation)
	return root, resource, nil
}

func taskFileInvalid() error { return &state.WorkspaceEditError{Code: "invalid"} }

func decodeTaskPayload(raw json.RawMessage, value any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(value) != nil || decoder.Decode(new(any)) != io.EOF {
		return taskFileInvalid()
	}
	return nil
}

func (f *TaskWorkspaceFiles) dispatch(ctx context.Context, request taskworkspace.Request, actor string, root *os.Root, resource state.WorkspaceResource) (any, error) {
	switch request.Operation {
	case "list":
		if err := decodeTaskPayload(request.Payload, &struct{}{}); err != nil {
			return nil, err
		}
		return listWorkspaceFiles(root)
	case "read":
		var value struct {
			Path   string `json:"path"`
			Offset int64  `json:"offset"`
			Limit  int    `json:"limit"`
		}
		if err := decodeTaskPayload(request.Payload, &value); err != nil {
			return nil, err
		}
		return readWorkspaceFile(root, value.Path, value.Offset, value.Limit)
	case "control", "acquire", "renew", "release":
		return f.control(ctx, resource, actor, request.Operation, request.Payload)
	case "edit":
		return f.edit(ctx, resource, root, actor, request.Area, request.Payload)
	case "status", "reconcile":
		return f.status(ctx, resource, root, actor, request.Area, request.Operation, request.Payload)
	case "changes", "diff":
		return f.diff(ctx, root, request.Operation, request.Payload)
	}
	return nil, taskFileInvalid()
}

func (f *TaskWorkspaceFiles) control(ctx context.Context, resource state.WorkspaceResource, actor, action string, raw json.RawMessage) (workspaceedit.Control, error) {
	var value workspaceedit.ControlRequest
	if decodeTaskPayload(raw, &value) != nil || value.WorkspaceID != "" || value.ConversationID != "" || !validSessionIdentifier(value.ClientID) {
		return workspaceedit.Control{}, taskFileInvalid()
	}
	if action != "control" {
		return f.editor.control(ctx, resource, editHolder(actor, value.ClientID), value, action)
	}
	handler := &sessionWorkspaceHandler{editor: f.editor}
	return handler.queryEditControl(ctx, resource)
}

func taskEngineScope(area string) string {
	if area == "inputs" {
		return "inputs"
	}
	return "project"
}

func (f *TaskWorkspaceFiles) edit(ctx context.Context, resource state.WorkspaceResource, root *os.Root, actor, area string, raw json.RawMessage) (workspaceedit.FileEditResult, error) {
	var value workspaceedit.FileEditRequest
	if decodeTaskPayload(raw, &value) != nil || value.WorkspaceID != "" || value.ConversationID != "" || value.Scope != "" {
		return workspaceedit.FileEditResult{}, taskFileInvalid()
	}
	value.Scope = taskEngineScope(area)
	intent, content, err := parseBoundFileIntent(value)
	if err != nil {
		return workspaceedit.FileEditResult{}, err
	}
	if !validIntentPaths(root, intent) {
		return workspaceedit.FileEditResult{}, taskFileInvalid()
	}
	receipt, err := f.editor.command(ctx, resource, root, editHolder(actor, value.ClientID), value, intent, content)
	return receipt.Result, err
}

func (f *TaskWorkspaceFiles) status(ctx context.Context, resource state.WorkspaceResource, root *os.Root, actor, area, action string, raw json.RawMessage) (workspaceedit.FileEditResult, error) {
	value, err := decodeTaskFileStatus(raw)
	if err != nil {
		return workspaceedit.FileEditResult{}, err
	}

	value.Scope = taskEngineScope(area)
	if err := f.editor.store.CheckWorkspaceResource(ctx, resource); err != nil {
		return workspaceedit.FileEditResult{}, err
	}
	handler := &sessionWorkspaceHandler{editor: f.editor, ownerID: actor}
	receipt, err := handler.lookupFileEdit(ctx, resource, value, action)
	if err != nil {
		return receipt.Result, err
	}
	intent, err := decodeReceiptIntent(receipt.Intent, value.Scope)
	if err != nil {
		return receipt.Result, err
	}
	if action == "reconcile" {
		receipt, err = f.editor.reconcile(ctx, resource, root, receipt, intent, value.Resolution)
	}
	return receipt.Result, err
}

func decodeTaskFileStatus(raw json.RawMessage) (workspaceedit.ReconcileRequest, error) {
	var value workspaceedit.ReconcileRequest
	if decodeTaskPayload(raw, &value) != nil || value.WorkspaceID != "" || value.ConversationID != "" || value.Scope != "" {
		return value, taskFileInvalid()
	}
	if !validSessionIdentifier(value.ClientID) || !validSessionIdentifier(value.RequestID) {
		return value, taskFileInvalid()
	}
	if value.Resolution != "" && value.Resolution != "adopt_current" {
		return value, taskFileInvalid()
	}
	return value, nil
}

func ensureTaskFileDirectory(ctx context.Context, root *os.Root, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	safe, err := safefs.OpenRoot(root)
	if err != nil {
		return err
	}
	defer func() { _ = safe.Close() }()
	return safe.MkdirAll(name, 0o750)
}
