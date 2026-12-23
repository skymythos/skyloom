package systemskills

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

const begin = "<!-- fusion-system-skills:start -->"
const end = "<!-- fusion-system-skills:end -->"

// Instructions 激活默认技能，与运行时平台指令共用代码导航规则，不授予数据权限。
const Instructions = begin + `
## SkyMythos 默认系统 Skill

` + CodeNavigationInstructions + "\n\n" + CodeDeliveryInstructions + `

- 查询项目知识、产品约定、架构决策或核对仓库之外的事实时，先读取 skills/skymythos-kg-query/SKILL.md，普通会话使用平台提供的 knowledge_recall__v1 工具，Workflow/Employee/Task Sandbox 使用已授权的 skymythos knowledge recall 命令；按 Skill 说明查询并引用返回的证据。
- 需要在 Sandbox 中查询/读写工作区知识文档、查询工作区任务状态或发现平台项目与仓库时，先读取 skills/skymythos-platform-cli/SKILL.md，使用内置 skymythos CLI（knowledge / tasks / projects 子命令）。
- SkyMythos 知识、平台 CLI 与代码导航 Skill 随 Harness 提供，无需用户选择或 Marketplace 发布。只有相关场景才调用。平台能力仍使用运行时提供的短期令牌与实时身份；缺少上下文或无权访问时如实报告，不索取机器凭据，不直连数据库。

## Lark/飞书

- 当当前会话按需挂载了 Lark/飞书 MCP 时，先调用 lark_connections_list 查看当前工作区授权连接，并用 lark_skill_read（skill_name="lark-shared" 及对应业务 Skill 名称）读取同版本官方指引。授权与凭据由 SkyMythos MCP Gateway 统一管理，不要在命令行运行 lark-cli 的 auth、config、profile 或 update 命令，也不索取 AppSecret、access token 或 refresh token。
- 多个连接尚未选定时，在工具调用中指定目标 connection_id 或先请用户确认连接。Skill 指引不授予额外权限，执行仍以当前用户、连接授权范围、共享群只读隔离及 Lark 资源权限为准。
- 飞书/Lark 提示缺少用户授权、授权失效或 scope 不足时，先读取 skills/skymythos-connector-authorization/SKILL.md，并按工具返回的授权引导链接协助用户打开自己的连接页面重新授权，完成后再重试；不能只复述权限错误。

## 开发环境浏览器

- 用户需要在 SkyBot 内查看项目网页时，在预览页登记端口并取得系统返回的 basePath；Vite 将该值作为 base，路由器同步设置 basename。静态站点使用 strip-base 和相对资源路径。仅重启本任务的开发服务，再验证平台路径的资源与 HMR；截图浏览器可直接访问 loopback 加相同 basePath，无需平台登录凭据。
- 在个人开发环境需要浏览器预览、交互或截图时，先运行 command -v playwright 确认 CLI 可用；Workflow 不预装该工具，缺失时按实际环境报告。
- 截图先运行 mkdir -p artifacts，再运行 timeout 45s playwright screenshot --channel chromium --viewport-size '1440,900' --timeout 15000 URL artifacts/preview.png，将 URL 换成实际地址。超时或失败须按命令结果报告。
- 复杂交互可从 process.env.FUSION_PLAYWRIGHT_MODULE 动态导入 Playwright，在 try 中操作浏览器，并在 finally 中调用 browser.close()；仅在模块路径存在时使用。
- 需要根据截图判断视觉效果时，用当前原生 Agent 的图像读取工具打开 artifacts/preview.png。若该工具不可用，只报告截图文件已生成，不声称已看过图片。
` + end + "\n"

var materializeMu sync.Mutex

// PrepareHome installs the Fusion defaults into the native CLI homes,
// including isolated conversations, WorkNodes and delegated sessions.
func PrepareHome(home string) error {
	return prepareHome(home, "")
}

// PrepareHomeWithLark installs official Lark Skills only for the native CLI
// running the authorized Turn. Other CLI homes retain their Fusion defaults.
func PrepareHomeWithLark(home, cli string) error {
	if _, ok := agentruntime.Get(cli); !ok {
		return errors.New("unsupported system Skill CLI")
	}
	return prepareHome(home, cli)
}

func prepareHome(home, _ string) error {
	if !filepath.IsAbs(home) {
		return errors.New("system Skill home must be absolute")
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return err
	}
	defer root.Close()
	bundles := builtinDefaultBundles()
	for _, entry := range agentruntime.All() {
		if err := safeDirectory(root, entry.Home); err != nil {
			return err
		}
		if err := Install(filepath.Join(home, entry.Home), entry.RuntimeID, bundles); err != nil {
			return err
		}
	}
	return nil
}

// Install adds image/binary-owned defaults without changing selected releases.
// All writes are rooted in the managed native CLI home. An existing user skill
// with a reserved name fails explicitly rather than being silently overwritten.
// The optional bundle set is used only when a managed Lark connection is present.
func Install(home, cli string, selected ...[]Bundle) error {
	bundles := builtinDefaultBundles()
	if len(selected) > 0 {
		bundles = selected[0]
	}
	materializeMu.Lock()
	defer materializeMu.Unlock()
	root, instructionFile, err := openSkillHome(home, cli)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	return installBundlesToRoot(root, home, instructionFile, bundles)
}

func openSkillHome(home, cli string) (*os.Root, string, error) {
	if !filepath.IsAbs(home) {
		return nil, "", errors.New("system Skill home must be absolute")
	}
	instructionFile, err := skillInstructionFile(cli)
	if err != nil {
		return nil, "", err
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, "", err
	}
	if info, err := os.Lstat(home); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, "", errors.New("unsafe system Skill home")
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return nil, "", err
	}
	for _, name := range []string{"skills", ".fusion-system-skills"} {
		if err := safeDirectory(root, name); err != nil {
			_ = root.Close()
			return nil, "", err
		}
	}
	return root, instructionFile, nil
}

func skillInstructionFile(cli string) (string, error) {
	definition, ok := agentruntime.Get(cli)
	if !ok {
		return "", errors.New("unsupported system Skill CLI")
	}
	return definition.InstructionFile, nil
}

func installBundlesToRoot(root *os.Root, home, instructionFile string, bundles []Bundle) error {
	type record struct{ Name, Version, Digest string }
	records := make([]record, 0, len(bundles))
	for _, bundle := range bundles {
		directory := filepath.Join(".fusion-system-skills", strings.TrimPrefix(bundle.Digest, "sha256:"), bundle.Name)
		if err := installBundleFiles(root, directory, bundle); err != nil {
			return err
		}
		target := filepath.Join("..", directory)
		if err := linkBundle(root, home, bundle.Name, target); err != nil {
			return err
		}
		records = append(records, record{bundle.Name, bundle.Version, bundle.Digest})
	}
	raw, _ := json.MarshalIndent(records, "", "  ")
	if err := writeRegular(root, ".fusion-system-skills.json", append(raw, '\n')); err != nil {
		return err
	}
	return writeInstructions(root, instructionFile)
}

func installBundleFiles(root *os.Root, directory string, bundle Bundle) error {
	if err := safeDirectory(root, directory); err != nil {
		return err
	}
	for _, file := range bundle.Files {
		if !filepath.IsLocal(file.Path) {
			return errors.New("invalid system Skill file path")
		}
		path := filepath.Join(directory, file.Path)
		if err := safeDirectory(root, filepath.Dir(path)); err != nil {
			return err
		}
		if err := installBundleFile(root, path, file); err != nil {
			return err
		}
	}
	return nil
}

func installBundleFile(root *os.Root, path string, file File) error {
	mode := os.FileMode(0o600)
	if file.Executable {
		mode = 0o700
	}
	if info, err := root.Lstat(path); err == nil {
		content, readErr := root.ReadFile(path)
		if !info.Mode().IsRegular() || readErr != nil || !bytes.Equal(content, file.Content) {
			return fmt.Errorf("system Skill content changed: %s", path)
		}
		// PVC 重挂载时 fsGroup 可能扩展组权限；确认内容完整后恢复私有权限。
		if info.Mode().Perm() != mode {
			return root.Chmod(path, mode)
		}
		return nil
	} else if errors.Is(err, os.ErrNotExist) {
		return root.WriteFile(path, file.Content, mode)
	} else {
		return err
	}
}

func linkBundle(root *os.Root, home, name, target string) error {
	link := filepath.Join("skills", name)
	if existing, err := root.Readlink(link); err == nil {
		if existing != target {
			if err := replaceConflictingLink(root, home, link, name, existing); err != nil {
				return err
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("system Skill name conflict: %s", name)
	}
	if _, err := root.Lstat(link); errors.Is(err, os.ErrNotExist) {
		return root.Symlink(target, link)
	}
	return nil
}

func replaceConflictingLink(root *os.Root, home, link, name, existing string) error {
	if !strings.HasPrefix(existing, "../.fusion-system-skills/") {
		// 已发布角色仅在内容和文件集合完全一致时归并入口。
		path := existing
		if !filepath.IsAbs(path) {
			path = filepath.Join(home, "skills", path)
		}
		same, err := EquivalentDirectory(name, path)
		if err != nil || !same {
			return fmt.Errorf("system Skill name conflict: %s", name)
		}
	}
	return root.Remove(link)
}

func writeInstructions(root *os.Root, instructionFile string) error {
	previous, err := root.ReadFile(instructionFile)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	text := string(previous)
	if start := strings.Index(text, begin); start >= 0 {
		stop := strings.Index(text[start:], end)
		if stop < 0 {
			return errors.New("incomplete system Skill instructions")
		}
		text = text[:start] + text[start+stop+len(end):]
	}
	return writeRegular(root, instructionFile, []byte(strings.TrimSpace(text)+"\n\n"+Instructions))
}

// EquivalentDirectory 证明具名发布目录与当前内置 Skill 等价。只用于入口归并，
// 不按名称信任发布版本；额外文件、符号链接或任何内容差异都不是等价版本。
func EquivalentDirectory(name, directory string) (bool, error) {
	var bundle *Bundle
	for _, candidate := range Bundles() {
		if candidate.Name == name {
			bundle = &candidate
			break
		}
	}
	if bundle == nil {
		return false, nil
	}
	info, err := os.Lstat(directory)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return false, err
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return false, err
	}
	defer root.Close()
	allowed := map[string]bool{".fusion-digest": true}
	for _, file := range bundle.Files {
		allowed[filepath.FromSlash(file.Path)] = true
		info, err := root.Lstat(file.Path)
		if err != nil || !info.Mode().IsRegular() || (info.Mode().Perm()&0o111 != 0) != file.Executable {
			return false, err
		}
		f, err := root.Open(file.Path)
		if err != nil {
			return false, err
		}
		content, readErr := io.ReadAll(io.LimitReader(f, int64(len(file.Content))+1))
		closeErr := f.Close()
		if readErr != nil || closeErr != nil {
			return false, errors.Join(readErr, closeErr)
		}
		if !bytes.Equal(content, file.Content) {
			return false, nil
		}
	}
	var walk func(string) (bool, error)
	walk = func(path string) (bool, error) {
		f, err := root.Open(path)
		if err != nil {
			return false, err
		}
		entries, readErr := f.ReadDir(-1)
		closeErr := f.Close()
		if readErr != nil || closeErr != nil {
			return false, errors.Join(readErr, closeErr)
		}
		for _, entry := range entries {
			child := filepath.Join(path, entry.Name())
			if entry.Type()&os.ModeSymlink != 0 {
				return false, nil
			}
			if entry.IsDir() {
				if ok, err := walk(child); err != nil || !ok {
					return ok, err
				}
			} else if !entry.Type().IsRegular() || !allowed[child] {
				return false, nil
			}
		}
		return true, nil
	}
	return walk(".")
}

func safeDirectory(root *os.Root, path string) error {
	current := ""
	for _, part := range strings.Split(path, string(filepath.Separator)) {
		current = filepath.Join(current, part)
		if err := root.Mkdir(current, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		info, err := root.Lstat(current)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("unsafe system Skill directory: %s", current)
		}
	}
	return nil
}

func writeRegular(root *os.Root, path string, content []byte) error {
	if info, err := root.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("unsafe system Skill file: %s", path)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return root.WriteFile(path, content, 0o600)
}
