package development

import (
	"errors"
	"fmt"
	"os"
)

// zshStartupFiles 是 zsh 判断新用户时检查的文件；任一存在时不启动 zsh-newuser-install 向导。
var zshStartupFiles = []string{".zshenv", ".zprofile", ".zshrc", ".zlogin"}

// prepareDevelopmentShellEnvironment 在终端和 Agent 启动前准备只属于开发机的设置：
// 可写的 Rustup、GOTOOLCHAIN=auto 和 zsh 启动文件。共用镜像不带这些设置，Workflow 不调用本函数。
func prepareDevelopmentShellEnvironment(home, rustupSeed string, lookup func(string) (string, bool), setenv func(string, string) error) error {
	if err := prepareDevelopmentRustup(home, rustupSeed, lookup, setenv); err != nil {
		return err
	}
	if err := preferDevelopmentGoToolchain(lookup, setenv); err != nil {
		return err
	}
	if err := prepareDevelopmentShell(home); err != nil {
		return fmt.Errorf("prepare development shell: %w", err)
	}
	return nil
}

// prepareDevelopmentShell 在个人 HOME 没有任何 zsh 启动文件时写一个只含注释的 .zshrc，
// 让终端首次打开时直接进入 shell，不显示新用户向导。已有文件一律保留。
func prepareDevelopmentShell(home string) (err error) {
	root, err := os.OpenRoot(home)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	for _, name := range zshStartupFiles {
		if _, err := root.Lstat(name); err == nil || !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return root.WriteFile(".zshrc", []byte("# SkyMythos 云电脑创建的空配置，可自由修改。\n"), 0o600)
}
