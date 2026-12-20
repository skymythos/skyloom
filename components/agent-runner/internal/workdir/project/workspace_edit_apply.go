package project

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/state"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/safefs"
	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

func syncEditParent(root editFileSystem, name string) error {
	directory, err := root.Open(path.Dir(name))
	if err != nil {
		return err
	}
	return errors.Join(directory.Sync(), directory.Close())
}

func prepareEditObject(root editFileSystem, intent fileIntent, content []byte, name string) (string, fileObject, fs.FileInfo, error) {
	if intent.Action == "mkdir" {
		if err := root.Mkdir(name, 0o750); err != nil {
			return "", fileObject{}, nil, err
		}
		original, err := root.Stat(name)
		if err != nil {
			return name, fileObject{}, original, err
		}
		object, err := inspectFile(root, name)
		return name, object, original, err
	}
	mode := os.FileMode(0o640)
	if info, err := root.Stat(intent.Path); err == nil {
		mode = info.Mode().Perm()
	}
	file, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return "", fileObject{}, nil, err
	}
	_, writeErr := file.Write(content)
	syncErr := file.Sync()
	original, statErr := file.Stat()
	err = errors.Join(writeErr, syncErr, statErr, file.Close())
	if err != nil {
		return name, fileObject{}, original, err
	}
	if !original.Mode().IsRegular() || original.Size() != int64(len(content)) {
		return name, fileObject{}, original, fs.ErrInvalid
	}
	// 回执只使用已写 FD 与本次内容；临时路径换成别的文件时不能采用替换者证据。
	return name, fileObjectFromInfo(original, contentRevision(content)), original, nil
}

func cleanEditObject(root editFileSystem, name string, original fs.FileInfo) error {
	if name == "" || original == nil {
		return nil
	}
	// 临时名属于本命令，正常编辑路径不接受该前缀。已观察到同名替换时保留替换者。
	current, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !os.SameFile(original, current) {
		return fs.ErrInvalid
	}
	if err := root.Remove(name); err != nil {
		return err
	}
	return syncEditParent(root, name)
}

func plannedEvidence(intent fileIntent, before fileEvidence, prepared fileObject) fileEvidence {
	planned := before
	switch intent.Action {
	case "delete":
		planned.Source = fileObject{}
	case "rename":
		planned.Source, planned.Destination = fileObject{}, before.Source
	default:
		planned.Source = prepared
	}
	return planned
}

func mutateEditObject(root editFileSystem, intent fileIntent, temp string, original fs.FileInfo) error {
	switch intent.Action {
	case "delete":
		return root.Remove(intent.Path)
	case "rename":
		return renameEditNoReplace(root, intent.Path, intent.Destination)
	case "mkdir":
		return renameEditNoReplace(root, temp, intent.Path)
	case "create":
		return publishEditFileNoReplace(root, temp, intent.Path, original)
	case "upload":
		if intent.Revision == "" {
			return publishEditFileNoReplace(root, temp, intent.Path, original)
		}
	}
	return root.Rename(temp, intent.Path)
}

// applyFile 仅在 applying 已持久之后触盘；临时对象身份先落库，随后才改可见路径。
// 不论 HTTP 是否断开，owner 和 API mutex 都会持有到本函数退出；不会暂停其他写者。
func (e *WorkspaceEditor) applyFile(ctx context.Context, root editFileSystem, intent fileIntent, content []byte, receipt state.WorkspaceFileReceipt, before fileEvidence) state.WorkspaceFileReceipt {
	receipt.Phase = workspaceedit.PhaseApplying
	if err := e.store.AdvanceWorkspaceFile(ctx, receipt, workspaceedit.PhaseReserved, e.now()); err != nil {
		return receiptFailure(receipt, "receipt_unavailable")
	}
	temp, prepared, err := "", fileObject{}, error(nil)
	var original fs.FileInfo

	if intent.Action != "delete" && intent.Action != "rename" {
		receipt.TempPath = path.Join(path.Dir(intent.Path), ".fusion-edit-"+randomEditSuffix())
		if err = e.store.AdvanceWorkspaceFile(ctx, receipt, workspaceedit.PhaseApplying, e.now()); err != nil {
			return e.unknownFile(ctx, receipt, "receipt_unavailable")
		}
		temp, prepared, original, err = prepareEditObject(root, intent, content, receipt.TempPath)
	}

	if temp != "" {
		defer func() { _ = cleanEditObject(root, temp, original) }()
	}
	if err != nil {
		return e.unknownFile(ctx, receipt, "prepare_failed")
	}
	planned := plannedEvidence(intent, before, prepared)
	receipt.Planned = marshalEvidence(planned)
	if err = e.store.AdvanceWorkspaceFile(ctx, receipt, workspaceedit.PhaseApplying, e.now()); err != nil {
		return e.unknownFile(ctx, receipt, "receipt_unavailable")
	}
	after, err := commitEditObject(root, intent, temp, original, before, planned)
	if err != nil {
		if errors.Is(err, safefs.ErrPublicationSourceChanged) {
			temp = ""
		}
		return e.unknownFile(ctx, receipt, "apply_unconfirmed")
	}
	err = cleanEditObject(root, temp, original)
	temp = ""
	if err != nil {
		return e.unknownFile(ctx, receipt, "apply_unconfirmed")
	}
	return e.completeFile(ctx, receipt, intent, after)
}

func commitEditObject(root editFileSystem, intent fileIntent, temp string, original fs.FileInfo, before, planned fileEvidence) (fileEvidence, error) {
	current, err := inspectEvidence(root, intent)
	if err != nil || current != before {
		return fileEvidence{}, errors.Join(err, errors.New("file changed"))
	}
	if err = mutateEditObject(root, intent, temp, original); err != nil {
		return fileEvidence{}, err
	}
	if err = syncEditParent(root, intent.Path); err != nil {
		return fileEvidence{}, err
	}
	if intent.Action == "rename" {
		if err = syncEditParent(root, intent.Destination); err != nil {
			return fileEvidence{}, err
		}
	}
	after, err := inspectEvidence(root, intent)
	if err != nil || after != planned {
		return after, errors.Join(err, errors.New("evidence changed"))
	}
	return after, nil
}

func (e *WorkspaceEditor) completeFile(ctx context.Context, receipt state.WorkspaceFileReceipt, intent fileIntent, after fileEvidence) state.WorkspaceFileReceipt {
	receipt.After, receipt.Phase = marshalEvidence(after), workspaceedit.PhaseApplied
	setFileResult(&receipt, intent, after)
	if err := e.store.AdvanceWorkspaceFile(ctx, receipt, workspaceedit.PhaseApplying, e.now()); err != nil {
		return e.unknownFile(ctx, receipt, "receipt_unavailable")
	}
	receipt.Phase = workspaceedit.PhaseCompleted
	if err := e.store.AdvanceWorkspaceFile(ctx, receipt, workspaceedit.PhaseApplied, e.now()); err != nil {
		return receiptFailure(receipt, "receipt_unavailable")
	}
	receipt.Result.Phase, receipt.Result.UpdatedAt = receipt.Phase, e.now()
	return receipt
}

func setFileResult(receipt *state.WorkspaceFileReceipt, intent fileIntent, after fileEvidence) {
	receipt.Result.Path = intent.Path
	object := after.Source
	if intent.Action == "rename" {
		receipt.Result.Path, object = intent.Destination, after.Destination
	}
	receipt.Result.Revision = object.Revision
}

func receiptFailure(receipt state.WorkspaceFileReceipt, code string) state.WorkspaceFileReceipt {
	receipt.Result.Phase, receipt.Result.Code = workspaceedit.PhaseUnknown, code
	return receipt
}

func (e *WorkspaceEditor) unknownFile(ctx context.Context, receipt state.WorkspaceFileReceipt, code string) state.WorkspaceFileReceipt {
	receipt.Phase, receipt.WasUnknown, receipt.Result.Code = workspaceedit.PhaseUnknown, true, code
	if err := e.store.AdvanceWorkspaceFile(ctx, receipt, workspaceedit.PhaseApplying, e.now()); err != nil {
		return receiptFailure(receipt, "receipt_unavailable")
	}
	receipt.Result.Phase, receipt.Result.UpdatedAt = receipt.Phase, e.now()
	return receipt
}
