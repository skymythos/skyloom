package project

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/safefs"
)

// openWorkspaceRoot 从可信路径逐级 nofollow 固定对象，再保留 os.Root 的真实路径。
// 身份核对只读根目录本身；并发换成管理目录或根外 symlink 时不读取其子文件。
func openWorkspaceRoot(directory string) (string, *os.Root, error) {
	pinned, err := safefs.Open(directory)
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = pinned.Close() }()
	expected, err := pinned.Stat(".")
	if err != nil {
		return "", nil, err
	}
	canonical, err := filepath.EvalSymlinks(directory)
	if err != nil {
		return "", nil, err
	}
	root, err := os.OpenRoot(canonical)
	if err != nil {
		return "", nil, err
	}
	actual, err := root.Stat(".")
	if err != nil || !os.SameFile(expected, actual) {
		return "", nil, errors.Join(fs.ErrInvalid, err, root.Close())
	}
	return canonical, root, nil
}
