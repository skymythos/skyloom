package project

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"path"
)

// fileObject 的身份和内容同时参与核对。相同内容的新对象不能冒充原对象。
type fileObject struct {
	Size      int64  `json:"size,omitempty"`
	Exists    bool   `json:"exists"`
	Identity  string `json:"identity,omitempty"`
	Revision  string `json:"revision,omitempty"`
	Directory bool   `json:"directory,omitempty"`
}

type fileEvidence struct {
	Source, Destination             fileObject
	SourceParent, DestinationParent string
}

type fileIntent struct {
	Scope, Action, Path, Destination, Revision, ContentHash string
}

func inspectFile(root editFileSystem, name string) (fileObject, error) {
	if name == "" {
		return fileObject{}, nil
	}
	revision, info, err := editRevision(root, name)
	if errors.Is(err, fs.ErrNotExist) {
		return fileObject{}, nil
	}
	if err != nil {
		return fileObject{}, err
	}
	return fileObjectFromInfo(info, revision), nil
}

func fileObjectFromInfo(info fs.FileInfo, revision string) fileObject {
	return fileObject{Exists: true, Identity: objectIdentity(info), Revision: revision, Directory: info.IsDir(), Size: info.Size()}
}

func inspectParent(root editFileSystem, name string) (string, error) {
	if name == "" {
		return "", nil
	}
	info, err := root.Stat(path.Dir(name))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fs.ErrInvalid
	}
	return objectIdentity(info), nil
}

func inspectEvidence(root editFileSystem, intent fileIntent) (fileEvidence, error) {
	var evidence fileEvidence
	var err error
	if evidence.Source, err = inspectFile(root, intent.Path); err != nil {
		return evidence, err
	}
	if evidence.Destination, err = inspectFile(root, intent.Destination); err != nil {
		return evidence, err
	}
	if evidence.SourceParent, err = inspectParent(root, intent.Path); err != nil {
		return evidence, err
	}
	evidence.DestinationParent, err = inspectParent(root, intent.Destination)
	return evidence, err
}

func marshalEvidence(value any) json.RawMessage {
	// 仅对本文件中不含自定义 marshaler 的字符串/布尔结构调用，不存在编码失败分支。
	raw, _ := json.Marshal(value)
	return raw
}

func validateFileBefore(root editFileSystem, intent fileIntent, before fileEvidence) string {
	creating := fileIntentCreates(intent)
	if creating {
		if before.Source.Exists {
			return "destination_exists"
		}
		return ""
	}
	if !before.Source.Exists {
		return "not_found"
	}
	if intent.Revision == "" || intent.Revision != before.Source.Revision {
		return "file_changed"
	}
	return validateExistingEdit(root, intent, before)
}

func fileIntentCreates(intent fileIntent) bool {
	return intent.Action == "create" || intent.Action == "mkdir" || intent.Action == "upload" && intent.Revision == ""
}

func validateExistingEdit(root editFileSystem, intent fileIntent, before fileEvidence) string {
	if intent.Action == "write" && before.Source.Size > maxSessionFileChunk {
		return "invalid"
	}
	if before.Source.Directory && (intent.Action == "write" || intent.Action == "upload") {
		return "invalid"
	}
	if intent.Action == "rename" && before.Destination.Exists {
		return "destination_exists"
	}
	if intent.Action == "delete" && before.Source.Directory {
		return validateEmptyEditDirectory(root, intent.Path)
	}
	return ""
}

func validateEmptyEditDirectory(root editFileSystem, name string) string {
	directory, err := root.Open(name)
	if err != nil {
		return "not_found"
	}
	defer func() { _ = directory.Close() }()
	entries, readErr := directory.Readdirnames(1)
	if len(entries) != 0 {
		return "directory_not_empty"
	}
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return "unavailable"
	}
	return ""
}
