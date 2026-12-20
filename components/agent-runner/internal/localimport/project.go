package localimport

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func scanProjects(dirs []string, m *Manifest, add func(Item, []byte), stop func() bool) {
	seen := make(map[string]struct{}, len(dirs))
	for _, rawDir := range dirs {
		if stop() {
			return
		}
		trimmed := strings.TrimSpace(rawDir)
		if trimmed == "" {
			continue
		}
		cleanDir := filepath.Clean(trimmed)
		if _, dup := seen[cleanDir]; dup {
			continue
		}
		seen[cleanDir] = struct{}{}
		scanProject(cleanDir, m, add, stop)
	}
}

func scanProject(cleanDir string, m *Manifest, add func(Item, []byte), stop func() bool) {
	root, err := os.OpenRoot(cleanDir)
	if err != nil {
		m.Warnings = append(m.Warnings, "无法读取工程目录")
		return
	}
	defer func() { _ = root.Close() }()

	meta := Item{
		Scope:       ScopeProject,
		ProjectName: filepath.Base(cleanDir),
		ProjectPath: cleanDir,
	}
	scanProjectInstructions(root, meta, m, add)
	if stop() {
		return
	}
	scanProjectSkills(root, meta, m, add, stop)
	if stop() {
		return
	}
	scanProjectMCP(root, meta, m, add, stop)
}

func readProjectRegularFile(root *os.Root, relPath string) ([]byte, error) {
	info, err := root.Lstat(relPath)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxRead {
		return nil, fmt.Errorf("invalid file")
	}
	return readOpenedRootFile(root, relPath)
}

func scanProjectInstructions(root *os.Root, meta Item, m *Manifest, add func(Item, []byte)) {
	for _, name := range []string{"AGENTS.override.md", "AGENTS.md"} {
		b, err := readProjectRegularFile(root, name)
		if err != nil {
			if !os.IsNotExist(err) {
				m.Warnings = append(m.Warnings, "无法读取工程指令文件")
			}
			continue
		}
		if strings.TrimSpace(string(b)) == "" {
			continue
		}
		item := meta
		item.Kind = "instructions"
		item.Source = "codex"
		item.Name = name
		item.Text = string(b)
		add(item, b)
		break
	}
	b, err := readProjectRegularFile(root, "CLAUDE.md")
	if err != nil {
		if !os.IsNotExist(err) {
			m.Warnings = append(m.Warnings, "无法读取工程指令文件")
		}
		return
	}
	if strings.TrimSpace(string(b)) == "" {
		return
	}
	item := meta
	item.Kind = "instructions"
	item.Source = "claude"
	item.Name = "CLAUDE.md"
	item.Text = string(b)
	add(item, b)
}

func scanProjectSkills(root *os.Root, meta Item, m *Manifest, add func(Item, []byte), stop func() bool) {
	for _, spec := range []struct{ relDir, source string }{
		{filepath.Join(".agents", "skills"), "codex"},
		{filepath.Join(".claude", "skills"), "claude"},
	} {
		if stop() {
			return
		}
		scanProjectSkillDir(root, spec.relDir, spec.source, meta, m, add, stop)
	}
}

func scanProjectSkillDir(projectRoot *os.Root, relDir, source string, meta Item, m *Manifest, add func(Item, []byte), stop func() bool) {
	skillsRoot, err := projectRoot.OpenRoot(relDir)
	if err != nil {
		if !os.IsNotExist(err) {
			m.Warnings = append(m.Warnings, "跳过不安全的 Skill 目录")
		}
		return
	}
	defer func() { _ = skillsRoot.Close() }()

	entries, err := fs.ReadDir(skillsRoot.FS(), ".")
	if err != nil {
		warnSkillDirectory(m, err)
		return
	}
	base := meta
	base.Source = source
	for _, entry := range entries {
		if stop() {
			return
		}
		if !entry.IsDir() || entry.Name() == ".system" {
			continue
		}
		scanProjectSingleSkill(skillsRoot, entry.Name(), base, m, add)
	}
}

func scanProjectSingleSkill(skillsRoot *os.Root, name string, base Item, m *Manifest, add func(Item, []byte)) {
	skillRoot, err := skillsRoot.OpenRoot(name)
	if err != nil {
		m.Warnings = append(m.Warnings, "跳过无法安全读取的 Skill")
		return
	}
	defer func() { _ = skillRoot.Close() }()
	scanSkillFromRoot(skillRoot, base, m, add)
}

func scanProjectMCP(root *os.Root, meta Item, m *Manifest, add func(Item, []byte), stop func() bool) {
	for _, spec := range []struct {
		relPath, source string
		toml            bool
	}{
		{filepath.Join(".codex", "config.toml"), "codex", true},
		{".mcp.json", "claude", false},
	} {
		if stop() {
			return
		}
		b, err := readProjectRegularFile(root, spec.relPath)
		if err != nil {
			if !os.IsNotExist(err) {
				m.Warnings = append(m.Warnings, "无法读取 MCP 配置")
			}
			continue
		}
		base := meta
		base.Source = spec.source
		scanMCPBytes(b, spec.toml, base, m, add, stop)
	}
}
