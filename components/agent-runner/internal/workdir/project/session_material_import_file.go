package project

import (
	"errors"
	"io"
	"io/fs"
	"os"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/state"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/safefs"
	material "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/material/v1"
)

func materialConflict() error { return &state.WorkspaceEditError{Code: "revision_conflict"} }

// 固定目录句柄并比较对象身份；symlink/非目录不能成为准备写目标。
func openMaterialDirectory(root *os.Root, name string, create bool) (*os.Root, error) {
	if create {
		if err := createMaterialDirectory(root, name); err != nil {
			return nil, err
		}
	}

	before, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.IsDir() || before.Mode()&os.ModeSymlink != 0 {
		return nil, materialConflict()
	}
	directory, err := safefs.ScopeRoot(root, name)
	if err != nil {
		return nil, err
	}
	after, err := directory.Stat(".")
	if err != nil || !os.SameFile(before, after) {
		return nil, errors.Join(materialConflict(), err, directory.Close())
	}
	return directory, nil
}

func writeMaterial(inputs *os.Root, value material.ImportRequest, content []byte) (result material.ImportResult, err error) {
	group, err := openMaterialDirectory(inputs, "group-materials", true)
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, group.Close()) }()
	directory, err := openMaterialDirectory(group, value.InputID, true)
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, directory.Close()) }()
	name := value.AttachmentID + value.Extension
	present, err := materialPresent(directory, name, value.ContentDigest)
	if err != nil {
		return result, err
	}
	result = material.ImportResult{Path: "inputs/group-materials/" + value.InputID + "/" + name, ContentDigest: value.ContentDigest, State: "present"}
	if present {
		return result, nil
	}
	if err = publishMaterial(directory, name, content); err != nil {
		if !errors.Is(err, fs.ErrExist) {
			return result, err
		}
		present, err = materialPresent(directory, name, value.ContentDigest)
		if err != nil || !present {
			return result, errors.Join(materialConflict(), err)
		}
		return result, nil
	}
	result.State = "created"
	return result, nil
}

func materialPresent(root *os.Root, name, digest string) (bool, error) {
	return materialPresentSync(root, name, digest, func() error { return syncEditParent(root, name) })
}

func materialPresentSync(root *os.Root, name, digest string, syncParent func() error) (bool, error) {
	before, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !before.Mode().IsRegular() || before.Size() > maxSessionFileUpload {
		return false, materialConflict()
	}
	file, err := openMaterialFile(root, name, before)
	if err != nil {
		return false, err
	}
	defer func() { _ = file.Close() }()

	content, err := io.ReadAll(io.LimitReader(file, maxSessionFileUpload+1))
	if err != nil {
		return false, err
	}
	after, err := root.Lstat(name)
	if err != nil || !matchesMaterial(before, after, content, digest) {
		return false, errors.Join(materialConflict(), err)
	}
	if err = errors.Join(file.Sync(), syncParent()); err != nil {
		return false, err
	}
	return true, nil
}

func publishMaterial(boundary *os.Root, name string, content []byte) (err error) {
	root, err := safefs.OpenRoot(boundary)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if err = root.Pin(name); err != nil {
		return err
	}
	temporary := ".fusion-edit-" + randomEditSuffix()
	file, err := root.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	defer func() { _ = root.Remove(temporary) }()
	_, writeErr := file.Write(content)
	syncErr := file.Sync()
	original, statErr := file.Stat()
	if err = errors.Join(writeErr, syncErr, statErr, file.Close()); err != nil {
		return err
	}
	if err = root.PublishFileNoReplace(temporary, name, original); err != nil {
		return err
	}
	return syncEditParent(root, name)
}

func createMaterialDirectory(root *os.Root, name string) error {
	if err := root.Mkdir(name, 0o750); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return syncEditParent(root, name)
}

func matchesMaterial(before, after os.FileInfo, content []byte, digest string) bool {
	return os.SameFile(before, after) && before.Size() == int64(len(content)) && before.ModTime().Equal(after.ModTime()) && contentRevision(content) == digest
}

func openMaterialFile(root *os.Root, name string, before os.FileInfo) (*os.File, error) {
	safe, err := safefs.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = safe.Close() }()
	file, err := safe.Open(name)
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err != nil || !os.SameFile(before, opened) {
		return nil, errors.Join(materialConflict(), err, file.Close())
	}
	return file, nil
}
