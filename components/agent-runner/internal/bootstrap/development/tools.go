package development

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/processgroup"
)

const toolEnvCacheRelPath = ".fusion/tool-env-cache.json"

type toolEnvFileStat struct {
	Exists      bool  `json:"exists"`
	Size        int64 `json:"size"`
	ModTimeNano int64 `json:"modTimeNano"`
}

type toolEnvFingerprint struct {
	RunnerPath           string          `json:"runnerPath"`
	RunnerStat           toolEnvFileStat `json:"runnerStat"`
	NPMPath              string          `json:"npmPath"`
	NPMStat              toolEnvFileStat `json:"npmStat"`
	UserNPMRC            toolEnvFileStat `json:"userNpmrc"`
	GlobalNPMRC          toolEnvFileStat `json:"globalNpmrc"`
	EffectiveUserNPMRC   toolEnvFileStat `json:"effectiveUserNpmrc"`
	EffectiveGlobalNPMRC toolEnvFileStat `json:"effectiveGlobalNpmrc"`
	EnvPrefix            string          `json:"envPrefix"`
	EnvUserConfig        string          `json:"envUserConfig"`
	EnvGlobalConfig      string          `json:"envGlobalConfig"`
}

type toolEnvCache struct {
	Fingerprint toolEnvFingerprint `json:"fingerprint"`
	NPMPrefix   string             `json:"npmPrefix"`
}

// prepareDevelopmentTools 在启动子进程前统一个人工具目录，Agent 的会话 HOME 仍可独立。
// 默认安装到持久 HOME；显式环境和 npm 用户配置保留，已有 PATH 优先级不变。
// 例如 pip/go/cargo 安装的 CLI → 终端和 Agent 均可查找，Workflow 不调用本初始化。
func prepareDevelopmentTools(ctx context.Context, home string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := prepareDevelopmentToolEnvironment(home); err != nil {
		return err
	}
	prefix, err := resolveDevelopmentNPMPrefix(ctx, home)
	if err != nil {
		return err
	}
	goBin := os.Getenv("GOBIN")
	if goBin == "" {
		goPaths := filepath.SplitList(os.Getenv("GOPATH"))
		if len(goPaths) > 0 {
			goBin = filepath.Join(goPaths[0], "bin")
		}
	}
	path := appendDevelopmentToolPaths(os.Getenv("PATH"),
		filepath.Join(prefix, "bin"), os.Getenv("PNPM_HOME"),
		filepath.Join(os.Getenv("PYTHONUSERBASE"), "bin"),
		goBin, filepath.Join(os.Getenv("CARGO_HOME"), "bin"))
	return os.Setenv("PATH", path)
}

func resolveDevelopmentNPMPrefix(ctx context.Context, home string) (string, error) {
	cacheDir := filepath.Join(home, ".fusion")
	cachePath := filepath.Join(home, toolEnvCacheRelPath)
	fp, cacheable := currentToolEnvFingerprint(home)
	if cacheable {
		if cached, hit := readToolEnvCache(cacheDir, fp); hit {
			return cached, nil
		}
	}
	// 交给 npm 解析配置优先级和用户自定义 prefix，不自行解析 .npmrc 或覆盖它。
	output, err := developmentNPMPrefix(ctx, home)
	if err != nil {
		return "", fmt.Errorf("resolve development npm prefix: %w", err)
	}
	prefix := strings.TrimSpace(string(output))
	if !validNPMPrefix(prefix) {
		return "", fmt.Errorf("development npm prefix must be an absolute directory")
	}
	if cacheable {
		if err := writeToolEnvCache(cachePath, toolEnvCache{Fingerprint: fp, NPMPrefix: prefix}); err != nil {
			slog.Warn("write development tool env cache", "error", err)
		}
	}
	return prefix, nil
}

func validNPMPrefix(prefix string) bool {
	return prefix != "" && filepath.IsAbs(prefix) && !strings.ContainsAny(prefix, "\r\n")
}

func currentToolEnvFingerprint(home string) (toolEnvFingerprint, bool) {
	npmPath, err := exec.LookPath("npm")
	if err != nil {
		return toolEnvFingerprint{}, false
	}
	npmStat, err := statToolEnvFile(npmPath)
	if err != nil || !npmStat.Exists {
		return toolEnvFingerprint{}, false
	}
	runnerPath, _ := os.Executable()
	runnerStat, err := statToolEnvFile(runnerPath)
	if err != nil {
		return toolEnvFingerprint{}, false
	}
	userNPMRC, err := statToolEnvFile(filepath.Join(home, ".npmrc"))
	if err != nil {
		return toolEnvFingerprint{}, false
	}
	globalNPMRC, err := statToolEnvFile(filepath.Join(home, ".config", "fusion", "npmrc"))
	if err != nil {
		return toolEnvFingerprint{}, false
	}
	envUserConfig := os.Getenv("NPM_CONFIG_USERCONFIG")
	envGlobalConfig := os.Getenv("NPM_CONFIG_GLOBALCONFIG")
	effectiveUser, err := statToolEnvFile(envUserConfig)
	if err != nil {
		return toolEnvFingerprint{}, false
	}
	effectiveGlobal, err := statToolEnvFile(envGlobalConfig)
	if err != nil {
		return toolEnvFingerprint{}, false
	}
	return toolEnvFingerprint{
		RunnerPath:           runnerPath,
		RunnerStat:           runnerStat,
		NPMPath:              npmPath,
		NPMStat:              npmStat,
		UserNPMRC:            userNPMRC,
		GlobalNPMRC:          globalNPMRC,
		EffectiveUserNPMRC:   effectiveUser,
		EffectiveGlobalNPMRC: effectiveGlobal,
		EnvPrefix:            os.Getenv("NPM_CONFIG_PREFIX"),
		EnvUserConfig:        envUserConfig,
		EnvGlobalConfig:      envGlobalConfig,
	}, true
}

func statToolEnvFile(path string) (toolEnvFileStat, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return toolEnvFileStat{}, nil
	}
	cleaned := filepath.Clean(trimmed)
	resolved, err := filepath.EvalSymlinks(cleaned)
	if errors.Is(err, os.ErrNotExist) {
		return toolEnvFileStat{}, nil
	}
	if err != nil {
		return toolEnvFileStat{}, err
	}
	root, err := os.OpenRoot(filepath.Dir(resolved))
	if errors.Is(err, os.ErrNotExist) {
		return toolEnvFileStat{}, nil
	}
	if err != nil {
		return toolEnvFileStat{}, err
	}
	defer func() { _ = root.Close() }()
	info, err := root.Stat(filepath.Base(resolved))
	if errors.Is(err, os.ErrNotExist) {
		return toolEnvFileStat{}, nil
	}
	if err != nil {
		return toolEnvFileStat{}, err
	}
	return toolEnvFileStat{
		Exists:      true,
		Size:        info.Size(),
		ModTimeNano: info.ModTime().UnixNano(),
	}, nil
}

func readToolEnvCache(cacheDir string, expected toolEnvFingerprint) (string, bool) {
	root, err := os.OpenRoot(cacheDir)
	if err != nil {
		return "", false
	}
	defer func() { _ = root.Close() }()
	raw, err := root.ReadFile("tool-env-cache.json")
	if err != nil {
		return "", false
	}
	var cached toolEnvCache
	if err := json.Unmarshal(raw, &cached); err != nil {
		return "", false
	}
	if cached.Fingerprint != expected || !validNPMPrefix(cached.NPMPrefix) {
		return "", false
	}
	return cached.NPMPrefix, true
}

func writeToolEnvCache(cachePath string, entry toolEnvCache) error {
	dir := filepath.Dir(cachePath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	encoded, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	tempFile, err := os.CreateTemp(dir, ".tool-env-cache-*")
	if err != nil {
		return err
	}
	tempPath := tempFile.Name()
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(tempPath)
		}
	}()
	if err := tempFile.Chmod(0o600); err != nil {
		_ = tempFile.Close()
		return err
	}
	if _, err := tempFile.Write(encoded); err != nil {
		_ = tempFile.Close()
		return err
	}
	if err := tempFile.Close(); err != nil {
		return err
	}
	if err := os.Rename(tempPath, cachePath); err != nil {
		return err
	}
	keep = true
	return nil
}

func prepareDevelopmentToolEnvironment(home string) error {
	defaults := map[string]string{
		"PYTHONUSERBASE":        filepath.Join(home, ".local"),
		"PNPM_HOME":             filepath.Join(home, ".local", "share", "pnpm"),
		"CARGO_HOME":            filepath.Join(home, ".cargo"),
		"GOPATH":                filepath.Join(home, "go"),
		"GRADLE_USER_HOME":      filepath.Join(home, ".gradle"),
		"XDG_CACHE_HOME":        filepath.Join(home, ".cache"),
		"PIP_CACHE_DIR":         filepath.Join(home, ".cache", "pip"),
		"NPM_CONFIG_CACHE":      filepath.Join(home, ".cache", "npm"),
		"NPM_CONFIG_USERCONFIG": filepath.Join(home, ".npmrc"),
	}
	for name, value := range defaults {
		if strings.TrimSpace(os.Getenv(name)) == "" {
			if err := os.Setenv(name, value); err != nil {
				return err
			}
		}
	}
	// 旧镜像未带全局配置时，只在平台专用文件写默认 prefix；npm 的用户配置仍有更高优先级。
	if strings.TrimSpace(os.Getenv("NPM_CONFIG_GLOBALCONFIG")) == "" {
		config := filepath.Join(home, ".config", "fusion", "npmrc")
		if err := writeDevelopmentNPMDefaults(config, filepath.Join(home, ".local")); err != nil {
			return err
		}
		if err := os.Setenv("NPM_CONFIG_GLOBALCONFIG", config); err != nil {
			return err
		}
	}
	for _, dir := range []string{filepath.Join(home, ".local", "bin"), filepath.Join(home, ".local", "share", "pnpm"), filepath.Join(home, "go", "bin"), filepath.Join(home, ".cargo", "bin")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("prepare development tool directory: %w", err)
		}
	}
	return nil
}

func developmentNPMPrefix(ctx context.Context, home string) ([]byte, error) {
	probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	command := exec.CommandContext(probeCtx, "npm", "config", "get", "prefix")
	command.Dir = home
	processgroup.ConfigureCancellation(command)
	return command.Output()
}

func writeDevelopmentNPMDefaults(path, prefix string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if os.IsExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	_, writeErr := fmt.Fprintf(file, "prefix=%s\n", prefix)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}

func appendDevelopmentToolPaths(path string, directories ...string) string {
	entries := filepath.SplitList(path)
	for _, directory := range directories {
		found := false
		for _, entry := range entries {
			if filepath.Clean(entry) == filepath.Clean(directory) {
				found = true
				break
			}
		}
		if !found {
			entries = append(entries, directory)
		}
	}
	return strings.Join(entries, string(os.PathListSeparator))
}

// preferDevelopmentGoToolchain 让开发机按 go.mod 自动下载 Go 版本；共用镜像为 Workflow 固定 local。
// 用户显式设置的其他值（例如 go1.25.0）保留。
func preferDevelopmentGoToolchain(lookup func(string) (string, bool), setenv func(string, string) error) error {
	if value, _ := lookup("GOTOOLCHAIN"); strings.TrimSpace(value) != "" && strings.TrimSpace(value) != "local" {
		return nil
	}
	return setenv("GOTOOLCHAIN", "auto")
}
