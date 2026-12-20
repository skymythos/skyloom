package project

import "golang.org/x/sys/unix"

func renameSessionNoReplace(from int, source string, to int, destination string) error {
	return unix.Renameat2(from, source, to, destination, unix.RENAME_NOREPLACE)
}
