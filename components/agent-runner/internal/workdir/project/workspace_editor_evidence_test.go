package project

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestWorkspaceEvidenceClassifiesFilesystemObjectsAndParents(t *testing.T) {
	t.Parallel()
	rootPath := t.TempDir()
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if object, inspectErr := inspectFile(root, ""); inspectErr != nil || object.Exists {
		t.Fatalf("empty file identity=%#v err=%v", object, inspectErr)
	}
	if object, inspectErr := inspectFile(root, "missing"); inspectErr != nil || object.Exists {
		t.Fatalf("missing file identity=%#v err=%v", object, inspectErr)
	}
	if parent, parentErr := inspectParent(root, ""); parentErr != nil || parent != "" {
		t.Fatalf("empty parent=%q err=%v", parent, parentErr)
	}
	if parent, parentErr := inspectParent(root, "missing/file"); parentErr != nil || parent != "" {
		t.Fatalf("missing parent=%q err=%v", parent, parentErr)
	}
	if err = os.WriteFile(filepath.Join(rootPath, "regular"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, parentErr := inspectParent(root, "regular/file"); !errors.Is(parentErr, fs.ErrInvalid) {
		t.Fatalf("non-directory parent error=%v", parentErr)
	}
	if err = os.Mkdir(filepath.Join(rootPath, "empty-dir"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(rootPath, "empty-dir", "item"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if object, inspectErr := inspectFile(root, "empty-dir"); inspectErr != nil || !object.Exists || !object.Directory {
		t.Fatalf("directory object=%#v err=%v", object, inspectErr)
	}
	if err = os.Symlink(filepath.Join(t.TempDir(), "outside"), filepath.Join(rootPath, "outside-link")); err != nil {
		t.Fatal(err)
	}
	if _, inspectErr := inspectFile(root, "outside-link"); inspectErr == nil {
		t.Fatal("external symlink was inspected as a workspace file")
	}
}

func TestWorkspaceEditValidationPreservesMissingAndConflictSemantics(t *testing.T) {
	t.Parallel()
	rootPath := t.TempDir()
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if err = os.Mkdir(filepath.Join(rootPath, "folder"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(rootPath, "folder", "item"), []byte("value"), 0600); err != nil {
		t.Fatal(err)
	}
	fileBefore, err := inspectEvidence(root, fileIntent{Path: "folder/item"})
	if err != nil {
		t.Fatal(err)
	}
	if got := validateFileBefore(root, fileIntent{Action: "create", Path: "folder/item"}, fileBefore); got != "destination_exists" {
		t.Fatalf("create existing=%q", got)
	}
	if got := validateFileBefore(root, fileIntent{Action: "write", Path: "missing"}, fileEvidence{}); got != "not_found" {
		t.Fatalf("write missing=%q", got)
	}
	if got := validateFileBefore(root, fileIntent{Action: "write", Path: "folder/item", Revision: "stale"}, fileBefore); got != "file_changed" {
		t.Fatalf("stale write=%q", got)
	}
	if err = os.Mkdir(filepath.Join(rootPath, "dest"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(rootPath, "dest", "occupied"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	renameIntent := fileIntent{Action: "rename", Path: "folder/item", Destination: "dest/occupied", Revision: fileBefore.Source.Revision}
	renameBefore, err := inspectEvidence(root, renameIntent)
	if err != nil {
		t.Fatal(err)
	}
	if got := validateFileBefore(root, renameIntent, renameBefore); got != "destination_exists" {
		t.Fatalf("rename occupied=%q", got)
	}
	if got := validateEmptyEditDirectory(root, "folder"); got != "directory_not_empty" {
		t.Fatalf("nonempty directory=%q", got)
	}
	if err = os.Remove(filepath.Join(rootPath, "folder", "item")); err != nil {
		t.Fatal(err)
	}
	if got := validateEmptyEditDirectory(root, "folder"); got != "" {
		t.Fatalf("empty directory=%q", got)
	}
	if got := validateEmptyEditDirectory(root, "missing"); got != "not_found" {
		t.Fatalf("missing directory=%q", got)
	}
}

func TestWorkspaceEditPreparationAndCommitRejectRacedFilesystemChanges(t *testing.T) {
	t.Parallel()
	rootPath := t.TempDir()
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	intent := fileIntent{Action: "create", Path: "file"}
	before, err := inspectEvidence(root, intent)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err = prepareEditObject(root, intent, []byte("payload"), "temp"); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err = prepareEditObject(root, intent, []byte("again"), "temp"); err == nil {
		t.Fatal("exclusive temporary object was overwritten")
	}
	if err = root.Rename("temp", "file"); err != nil {
		t.Fatal(err)
	}
	if _, err = commitEditObject(root, intent, "unused", nil, before, fileEvidence{}); err == nil {
		t.Fatal("stale before-evidence committed over a concurrent file")
	}
	if err = syncEditParent(root, "missing/file"); err == nil {
		t.Fatal("missing parent sync was accepted")
	}
	if _, _, _, err = prepareEditObject(root, fileIntent{Action: "mkdir", Path: "file"}, nil, "file"); err == nil {
		t.Fatal("mkdir replaced a file")
	}
}
