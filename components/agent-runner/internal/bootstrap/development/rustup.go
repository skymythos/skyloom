package development

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const bundledRustupHome = "/usr/local/rustup"

// prepareDevelopmentRustup 将旧镜像的只读 Rustup 路径迁到个人持久目录。
// 空 HOME → 离线复制预装工具链后导出 .rustup；已有非空 .rustup 或自定义路径 → 保留用户状态。
// 仅在开发机启动、终端和 Agent 创建前调用；Workflow 的冻结工具链不走此迁移。
func prepareDevelopmentRustup(home, seed string, lookup func(string) (string, bool), setenv func(string, string) error) error {
	configured, _ := lookup("RUSTUP_HOME")
	configured = strings.TrimSpace(configured)
	target := filepath.Join(home, ".rustup")
	if configured != "" && filepath.Clean(configured) != bundledRustupHome && filepath.Clean(configured) != target {
		return nil
	}
	if err := seedDevelopmentRustup(seed, target); err != nil {
		return fmt.Errorf("prepare writable development Rustup home: %w", err)
	}
	if err := setenv("RUSTUP_HOME", target); err != nil {
		return fmt.Errorf("export development Rustup home: %w", err)
	}
	return nil
}

// seedDevelopmentRustup 只初始化缺失或空目录，不覆盖用户的默认版本、override 和安装内容。
// 同卷临时目录复制完成后 rename；复制失败不发布半成品，下次启动仍可重试。
func seedDevelopmentRustup(seed, target string) error {
	// 兼容手工把 ~/.rustup 链接到镜像种子的旧环境：复制完成后才替换该链接。
	legacyLink := false
	if link, err := os.Readlink(target); err == nil {
		if !filepath.IsAbs(link) {
			link = filepath.Join(filepath.Dir(target), link)
		}
		legacyLink = filepath.Clean(link) == filepath.Clean(seed)
		if !legacyLink {
			return nil
		}
	}
	entries, err := os.ReadDir(target)
	if err == nil && len(entries) != 0 && !legacyLink {
		return nil
	}
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if _, err := os.Stat(filepath.Join(seed, "settings.toml")); err != nil {
		return fmt.Errorf("read bundled Rustup settings: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(filepath.Dir(target), ".fusion-rustup-seed-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	if err := os.CopyFS(staging, os.DirFS(seed)); err != nil {
		return fmt.Errorf("copy bundled Rustup toolchains: %w", err)
	}
	// macOS 不允许 rename 覆盖空目录；Remove 仅能移除空目录，期间新增的用户内容会使其失败。
	if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("replace empty Rustup home: %w", err)
	}
	if err := os.Rename(staging, target); err != nil {
		return fmt.Errorf("publish development Rustup home: %w", err)
	}
	return nil
}
