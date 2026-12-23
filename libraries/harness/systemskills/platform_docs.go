package systemskills

import (
	"embed"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
	"sync"
)

const (
	// PlatformDocsSkillName 是内置平台官方文档富 Skill 的固定名称。
	PlatformDocsSkillName = "skymythos-platform-docs"
	// PlatformDocsSkillID 是平台助手冻结并读取官方文档 Skill 的固定标识。
	PlatformDocsSkillID = "builtin:skymythos-platform-docs"
	platformDocsRoot    = "platform-docs"
)

//go:embed all:platform-docs
var platformDocsFiles embed.FS

type platformDocsStore struct {
	bundle Bundle
	paths  []string
	byPath map[string]File
}

var platformDocsCache struct {
	sync.Once
	store platformDocsStore
	err   error
}

// PlatformDocsMeta 返回仅包含名称、版本与摘要的平台官方文档元数据副本。
// 该副本不含文件正文，供会话 Turn 持久化快照冻结版本而避免写入整份文档体积。
func PlatformDocsMeta() Bundle {
	store := loadPlatformDocsCached()
	return Bundle{Name: store.bundle.Name, Version: store.bundle.Version, Digest: store.bundle.Digest}
}

// PlatformDocsSkill 返回内置平台官方文档富 Skill 的完整深拷贝副本。
// 它只供平台助手按需读取，不加入 DefaultBundles 或 Bundles，避免注入开发沙箱。
func PlatformDocsSkill() Bundle {
	return cloneBundle(loadPlatformDocsCached().bundle)
}

// PlatformDocsPaths 返回内置平台官方文档包内全部文件的有序相对路径副本。
func PlatformDocsPaths() []string {
	store := loadPlatformDocsCached()
	return append([]string(nil), store.paths...)
}

// PlatformDocsFile 按精确相对路径返回内置平台官方文档的单文件深拷贝副本。
// 路径不存在或包含越界段时返回零值与 false。
func PlatformDocsFile(relPath string) (File, bool) {
	if relPath == "" || strings.HasPrefix(relPath, "/") || strings.Contains(relPath, "\\") {
		return File{}, false
	}
	for segment := range strings.SplitSeq(relPath, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return File{}, false
		}
	}
	file, ok := loadPlatformDocsCached().byPath[relPath]
	if !ok {
		return File{}, false
	}
	file.Content = append([]byte(nil), file.Content...)
	return file, true
}

func loadPlatformDocsCached() platformDocsStore {
	platformDocsCache.Do(func() {
		platformDocsCache.store, platformDocsCache.err = buildPlatformDocsStore()
	})
	if platformDocsCache.err != nil {
		panic("invalid bundled platform docs skill: " + platformDocsCache.err.Error())
	}
	return platformDocsCache.store
}

func buildPlatformDocsStore() (platformDocsStore, error) {
	sourceBytes, err := platformDocsFiles.ReadFile(platformDocsRoot + "/SOURCE.txt")
	if err != nil {
		return platformDocsStore{}, err
	}
	version := parsePlatformDocsVersion(string(sourceBytes))
	if version == "" {
		return platformDocsStore{}, fmt.Errorf("platform docs SOURCE.txt is missing version")
	}
	files, err := walkPlatformDocsFiles()
	if err != nil {
		return platformDocsStore{}, err
	}
	if len(files) == 0 || files[0].Path != "SKILL.md" {
		return platformDocsStore{}, fmt.Errorf("platform docs bundle is missing SKILL.md")
	}
	bundle := Bundle{Name: PlatformDocsSkillName, Version: version, Files: files}
	bundle.Digest = bundleDigest(bundle)

	paths := make([]string, len(files))
	byPath := make(map[string]File, len(files))
	for i, file := range files {
		paths[i] = file.Path
		byPath[file.Path] = file
	}
	return platformDocsStore{bundle: bundle, paths: paths, byPath: byPath}, nil
}

func parsePlatformDocsVersion(sourceText string) string {
	for line := range strings.SplitSeq(sourceText, "\n") {
		if version, ok := strings.CutPrefix(line, "version:"); ok {
			return strings.TrimSpace(version)
		}
	}
	return ""
}

func walkPlatformDocsFiles() ([]File, error) {
	var files []File
	err := fs.WalkDir(platformDocsFiles, platformDocsRoot, func(entryPath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		data, err := platformDocsFiles.ReadFile(entryPath)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(entryPath, platformDocsRoot+"/")
		if rel == path.Clean(rel) {
			files = append(files, File{Path: rel, Content: data})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].Path == "SKILL.md" {
			return true
		}
		if files[j].Path == "SKILL.md" {
			return false
		}
		return files[i].Path < files[j].Path
	})
	return files, nil
}
