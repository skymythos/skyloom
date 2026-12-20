package project

import (
	"io/fs"
	"os"
)

type editFileSystem interface {
	Open(string) (*os.File, error)
	OpenFile(string, int, fs.FileMode) (*os.File, error)
	Stat(string) (fs.FileInfo, error)
	Lstat(string) (fs.FileInfo, error)
	Mkdir(string, fs.FileMode) error
	Remove(string) error
	Rename(string, string) error
}

func renameEditNoReplace(root editFileSystem, source, destination string) error {
	if safe, ok := root.(interface{ RenameNoReplace(string, string) error }); ok {
		return safe.RenameNoReplace(source, destination)
	}
	return renameSessionFile(root.(*os.Root), source, destination)
}

func publishEditFileNoReplace(root editFileSystem, source, destination string, original fs.FileInfo) error {
	if publisher, ok := root.(interface {
		PublishFileNoReplace(string, string, fs.FileInfo) error
	}); ok {
		return publisher.PublishFileNoReplace(source, destination, original)
	}
	return renameEditNoReplace(root, source, destination)
}
