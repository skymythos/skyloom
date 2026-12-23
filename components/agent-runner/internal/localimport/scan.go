package localimport

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	bundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

const maxRead = 4 << 20
const maxManifestBytes = 32 << 20
const maxItems = 256
const maxWarnings = 256

const (
	ScopeGlobal  = "global"
	ScopeProject = "project"
)

type Manifest struct {
	SchemaVersion int      `json:"schemaVersion"`
	Items         []Item   `json:"items"`
	Warnings      []string `json:"warnings,omitempty"`
}

type Item struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Source string `json:"source"`
	// Sources 按首次出现顺序保留合并条目的来源，首项与 Source 一致。
	Sources       []string `json:"sources,omitempty"`
	Name          string   `json:"name"`
	Scope         string   `json:"scope,omitempty"`
	ProjectName   string   `json:"projectName,omitempty"`
	ProjectPath   string   `json:"projectPath,omitempty"`
	Text          string   `json:"text,omitempty"`
	ArchiveBase64 []byte   `json:"archiveBase64,omitempty"`
	MCP           *MCP     `json:"mcp,omitempty"`
	Session       *Session `json:"session,omitempty"`
	Files         []string `json:"files,omitempty"`
}

type MCP struct {
	Transport         string   `json:"transport"`
	URL               string   `json:"url,omitempty"`
	HeaderNames       []string `json:"headerNames,omitempty"`
	BearerHeaderNames []string `json:"bearerHeaderNames,omitempty"`
	QueryNames        []string `json:"queryNames,omitempty"`
	Command           string   `json:"command,omitempty"`
	Args              []string `json:"args,omitempty"`
	EnvNames          []string `json:"envNames,omitempty"`
	Issue             string   `json:"issue,omitempty"`
}

type Paths struct{ Home, Codex, Claude string }

// ScanOptions 控制扫描范围：全局用户配置与/或指定工程目录。
type ScanOptions struct {
	Paths         Paths
	IncludeGlobal bool
	ProjectDirs   []string
}

// Scan 只读取指定用户目录，返回可预览的清单；不会执行配置中的命令。
func Scan(p Paths) (Manifest, error) {
	return ScanWithOptions(ScanOptions{Paths: p, IncludeGlobal: true})
}

// ScanWithOptions 按需扫描全局用户配置与指定工程目录，返回去重且脱敏的导入清单。
func ScanWithOptions(opts ScanOptions) (Manifest, error) {
	m := Manifest{SchemaVersion: 1, Items: []Item{}}
	collector := itemCollector{manifest: &m, seen: map[string]int{}, size: 64}
	stop := func() bool { return collector.err != nil || len(m.Warnings) > maxWarnings }
	if opts.IncludeGlobal {
		scanInstructions(opts.Paths, &m, collector.add)
		scanSkillPaths(opts.Paths, &m, collector.add, stop)
		if !stop() {
			scanMCP(opts.Paths, &m, collector.add, stop)
		}
	}
	if !stop() && len(opts.ProjectDirs) > 0 {
		scanProjects(opts.ProjectDirs, &m, collector.add, stop)
	}
	if !stop() && (opts.IncludeGlobal || len(opts.ProjectDirs) > 0) {
		scanSessions(opts, &m, collector.add, stop)
	}
	if collector.err != nil {
		return Manifest{}, collector.err
	}
	if _, err := marshalManifest(m); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

type itemCollector struct {
	manifest *Manifest
	seen     map[string]int
	size     int
	err      error
}

func (c *itemCollector) add(i Item, content []byte) {
	if c.err != nil {
		return
	}
	hashInput := make([]byte, 0, len(i.Kind)+1+len(i.ProjectPath)+10+len(content))
	hashInput = append(hashInput, i.Kind...)
	hashInput = append(hashInput, 0)
	if i.Scope == ScopeProject {
		hashInput = append(hashInput, "project\x00"...)
		hashInput = append(hashInput, i.ProjectPath...)
		hashInput = append(hashInput, 0)
	}
	hashInput = append(hashInput, content...)
	h := sha256.Sum256(hashInput)
	key := hex.EncodeToString(h[:])
	if index, ok := c.seen[key]; ok {
		c.addSource(index, i.Source)
		return
	}
	i.ID = key
	i.Sources = []string{i.Source}
	encoded, err := json.Marshal(i)
	if err != nil {
		c.err = err
		return
	}
	if len(c.manifest.Items) >= maxItems || c.size+len(encoded)+1 > maxManifestBytes {
		c.err = fmt.Errorf("导入清单超过大小或条目上限")
		return
	}
	c.size += len(encoded) + 1
	c.seen[key] = len(c.manifest.Items)
	c.manifest.Items = append(c.manifest.Items, i)
}

func (c *itemCollector) addSource(index int, source string) {
	item := &c.manifest.Items[index]
	if slices.Contains(item.Sources, source) {
		return
	}
	before, err := json.Marshal(item)
	if err != nil {
		c.err = err
		return
	}
	updated := *item
	updated.Sources = append(append([]string(nil), item.Sources...), source)
	after, err := json.Marshal(updated)
	if err != nil {
		c.err = err
		return
	}
	delta := len(after) - len(before)
	if c.size+delta > maxManifestBytes {
		c.err = fmt.Errorf("导入清单超过大小或条目上限")
		return
	}
	c.size += delta
	*item = updated
}

func scanInstructions(p Paths, m *Manifest, add func(Item, []byte)) {
	for _, name := range []string{"AGENTS.override.md", "AGENTS.md"} {
		b, err := readFile(filepath.Join(p.Codex, name))
		if err != nil {
			if !os.IsNotExist(err) {
				m.Warnings = append(m.Warnings, "无法读取用户指令文件")
			}
			continue
		}
		if strings.TrimSpace(string(b)) == "" {
			continue
		}
		add(Item{Kind: "instructions", Source: "codex", Scope: ScopeGlobal, Name: name, Text: string(b)}, b)
		break
	}
	b, err := readFile(filepath.Join(p.Claude, "CLAUDE.md"))
	if err != nil {
		if !os.IsNotExist(err) {
			m.Warnings = append(m.Warnings, "无法读取用户指令文件")
		}
		return
	}
	if strings.TrimSpace(string(b)) != "" {
		add(Item{Kind: "instructions", Source: "claude", Scope: ScopeGlobal, Name: "CLAUDE.md", Text: string(b)}, b)
	}
}

func scanSkillPaths(p Paths, m *Manifest, add func(Item, []byte), stop func() bool) {
	for _, spec := range []struct{ path, source string }{{filepath.Join(p.Home, ".agents", "skills"), "codex"}, {filepath.Join(p.Codex, "skills"), "codex"}, {filepath.Join(p.Claude, "skills"), "claude"}} {
		scanSkills(spec.path, spec.source, m, add, stop)
	}
}

func readFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxRead {
		return nil, fmt.Errorf("invalid file")
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	return readOpenedRootFile(root, filepath.Base(path))
}

func readOpenedRootFile(root *os.Root, relPath string) ([]byte, error) {
	f, err := root.Open(relPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, maxRead+1))
	if err == nil && len(b) > maxRead {
		err = fmt.Errorf("file too large")
	}
	return b, err
}

func scanSkills(root, source string, m *Manifest, add func(Item, []byte), stop func() bool) {
	if stop() {
		return
	}
	info, err := os.Lstat(root)
	if err != nil {
		if !os.IsNotExist(err) {
			m.Warnings = append(m.Warnings, "无法读取 Skill 目录")
		}
		return
	}
	if !info.IsDir() {
		m.Warnings = append(m.Warnings, "跳过不安全的 Skill 目录")
		return
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		warnSkillDirectory(m, err)
		return
	}
	base := Item{Source: source, Scope: ScopeGlobal}
	for _, entry := range entries {
		if stop() {
			return
		}
		if !entry.IsDir() || entry.Name() == ".system" {
			continue
		}
		scanSkill(filepath.Join(root, entry.Name()), base, m, add)
	}
}

func warnSkillDirectory(m *Manifest, err error) {
	if !os.IsNotExist(err) {
		m.Warnings = append(m.Warnings, "无法读取 Skill 目录")
	}
}

func scanSkill(root string, base Item, m *Manifest, add func(Item, []byte)) {
	rootHandle, err := os.OpenRoot(root)
	if err != nil {
		m.Warnings = append(m.Warnings, "跳过无法安全读取的 Skill")
		return
	}
	defer func() { _ = rootHandle.Close() }()
	scanSkillFromRoot(rootHandle, base, m, add)
}

func scanSkillFromRoot(rootHandle *os.Root, base Item, m *Manifest, add func(Item, []byte)) {
	files, err := skillFilesFromRoot(rootHandle)
	if err != nil {
		m.Warnings = append(m.Warnings, "跳过无法安全读取的 Skill")
		return
	}
	c, _ := bundle.New(bundle.DefaultLimits)
	result, err := c.Compile(files)
	if err != nil {
		m.Warnings = append(m.Warnings, "跳过无效 Skill")
		return
	}
	var paths []string
	for _, file := range result.Files {
		if file.Mode.IsRegular() {
			paths = append(paths, file.Path)
		}
	}
	item := base
	item.Kind = "skill"
	item.Name = result.Metadata.Name
	item.ArchiveBase64 = result.Archive
	item.Files = paths
	add(item, result.Archive)
}

func skillFilesFromRoot(rootHandle *os.Root) (files []bundle.File, err error) {
	var total int64
	err = fs.WalkDir(rootHandle.FS(), ".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == "." {
			return nil
		}
		if len(files) >= bundle.DefaultMaxEntries {
			return fmt.Errorf("too many files")
		}
		file, err := readSkillEntry(rootHandle, path, d)
		if err != nil {
			return err
		}
		total += int64(len(file.Content))
		if total > maxRead {
			return fmt.Errorf("too large")
		}
		files = append(files, file)
		return nil
	})
	return files, err
}

func readSkillEntry(root *os.Root, path string, d fs.DirEntry) (bundle.File, error) {
	info, err := d.Info()
	if err != nil {
		return bundle.File{}, err
	}
	file := bundle.File{Path: filepath.ToSlash(path), Mode: info.Mode()}
	if info.IsDir() {
		file.Mode = fs.ModeDir
		return file, nil
	}
	if !info.Mode().IsRegular() {
		return bundle.File{}, fmt.Errorf("unsafe entry")
	}
	f, err := root.Open(path)
	if err != nil {
		return bundle.File{}, err
	}
	opened, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return bundle.File{}, err
	}
	if !safeSkillFile(opened) {
		_ = f.Close()
		return bundle.File{}, fmt.Errorf("unsafe file")
	}
	file.Content, err = io.ReadAll(io.LimitReader(f, maxRead+1))
	closeErr := f.Close()
	if err != nil {
		return bundle.File{}, err
	}
	if closeErr != nil {
		return bundle.File{}, closeErr
	}
	if len(file.Content) > maxRead {
		return bundle.File{}, fmt.Errorf("too large")
	}
	return file, nil
}

func safeSkillFile(info fs.FileInfo) bool { return info.Mode().IsRegular() && info.Size() <= maxRead }
