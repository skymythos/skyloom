package project

import (
	"os"
	"path"
)

// 固定源/目标父目录，再执行不覆盖目标的原子重命名。
func renameSessionFile(root *os.Root, source, destination string) error {
	from, err := root.OpenRoot(path.Dir(source))
	if err != nil {
		return err
	}
	defer from.Close()
	to, err := root.OpenRoot(path.Dir(destination))
	if err != nil {
		return err
	}
	defer to.Close()
	fromDir, err := from.Open(".")
	if err != nil {
		return err
	}
	defer fromDir.Close()
	toDir, err := to.Open(".")
	if err != nil {
		return err
	}
	defer toDir.Close()
	return renameSessionNoReplace(int(fromDir.Fd()), path.Base(source), int(toDir.Fd()), path.Base(destination))
}
