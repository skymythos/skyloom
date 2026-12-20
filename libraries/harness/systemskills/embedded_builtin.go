package systemskills

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"sync"
)

const builtinSkillsRoot = "builtin"

var defaultBuiltinSkillNames = []string{
	"skymythos-codegraph",
	"skymythos-kg-query",
	"skymythos-platform-cli",
	"skymythos-connector-authorization",
}

const (
	planningGuidanceSkillName  = "skymythos-flow-planning"
	authoringGuidanceSkillName = "skymythos-resource-authoring"
)

//go:embed all:builtin
var builtinSkillFiles embed.FS

type embeddedBuiltinStore struct {
	defaults  []Bundle
	planning  Bundle
	authoring Bundle
}

var embeddedBuiltinCache struct {
	sync.Once
	store embeddedBuiltinStore
	err   error
}

func builtinDefaultBundles() []Bundle {
	return loadEmbeddedBuiltinCached().defaults
}

func builtinPlanningBundle() Bundle {
	return loadEmbeddedBuiltinCached().planning
}

func builtinAuthoringBundle() Bundle {
	return loadEmbeddedBuiltinCached().authoring
}

func loadEmbeddedBuiltinCached() embeddedBuiltinStore {
	embeddedBuiltinCache.Do(func() {
		embeddedBuiltinCache.store, embeddedBuiltinCache.err = loadEmbeddedBuiltins()
	})
	if embeddedBuiltinCache.err != nil {
		panic("invalid embedded builtin System Skills: " + embeddedBuiltinCache.err.Error())
	}
	return embeddedBuiltinCache.store
}

func loadEmbeddedBuiltins() (embeddedBuiltinStore, error) {
	defaults := make([]Bundle, 0, len(defaultBuiltinSkillNames))
	for _, name := range defaultBuiltinSkillNames {
		bundle, err := loadBuiltinSkillBundle(name)
		if err != nil {
			return embeddedBuiltinStore{}, err
		}
		defaults = append(defaults, bundle)
	}
	planning, err := loadBuiltinSkillBundle(planningGuidanceSkillName)
	if err != nil {
		return embeddedBuiltinStore{}, err
	}
	authoring, err := loadBuiltinSkillBundle(authoringGuidanceSkillName)
	if err != nil {
		return embeddedBuiltinStore{}, err
	}
	return embeddedBuiltinStore{
		defaults:  defaults,
		planning:  planning,
		authoring: authoring,
	}, nil
}

func loadBuiltinSkillBundle(name string) (Bundle, error) {
	root := path.Join(builtinSkillsRoot, name)
	skillRaw, err := builtinSkillFiles.ReadFile(path.Join(root, "SKILL.md"))
	if err != nil {
		return Bundle{}, fmt.Errorf("builtin skill %q missing SKILL.md: %w", name, err)
	}
	version, err := validateBuiltinSkillMetadata(name, root, string(skillRaw))
	if err != nil {
		return Bundle{}, err
	}
	files, err := collectBuiltinSkillFiles(root)
	if err != nil {
		return Bundle{}, err
	}
	bundle := Bundle{Name: name, Version: version, Files: files}
	bundle.Digest = bundleDigest(bundle)
	return bundle, nil
}

func validateBuiltinSkillMetadata(name, root, skillText string) (string, error) {
	if fmName := frontmatterField(skillText, "name"); fmName != name {
		return "", fmt.Errorf("builtin skill %q SKILL.md name = %q", name, fmName)
	}
	version := frontmatterField(skillText, "version")
	if version == "" {
		return "", fmt.Errorf("builtin skill %q SKILL.md missing version", name)
	}
	manifestRaw, err := builtinSkillFiles.ReadFile(path.Join(root, "manifest.yaml"))
	if err != nil {
		return "", fmt.Errorf("builtin skill %q missing manifest.yaml: %w", name, err)
	}
	manifestText := string(manifestRaw)
	if mName := manifestField(manifestText, "name"); mName != name {
		return "", fmt.Errorf("builtin skill %q manifest name = %q", name, mName)
	}
	if mVersion := manifestField(manifestText, "version"); mVersion != version {
		return "", fmt.Errorf("builtin skill %q manifest version = %q, want %q", name, mVersion, version)
	}
	return version, nil
}

func collectBuiltinSkillFiles(root string) ([]File, error) {
	var files []File
	err := fs.WalkDir(builtinSkillFiles, root, func(entryPath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		rel := strings.TrimPrefix(entryPath, root+"/")
		if strings.HasPrefix(path.Base(rel), ".") {
			return fmt.Errorf("hidden file %q forbidden in builtin skill", entryPath)
		}
		data, readErr := builtinSkillFiles.ReadFile(entryPath)
		if readErr != nil {
			return readErr
		}
		if len(data) == 0 {
			return fmt.Errorf("empty file %q forbidden in builtin skill", entryPath)
		}
		files = append(files, File{
			Path:       rel,
			Content:    data,
			Executable: strings.HasPrefix(rel, "scripts/"),
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, errors.New("builtin skill contains no files")
	}
	slices.SortFunc(files, func(a, b File) int {
		return slices.Compare(strings.Split(a.Path, "/"), strings.Split(b.Path, "/"))
	})
	return files, nil
}

func frontmatterField(text, key string) string {
	lines := strings.Split(text, "\n")
	if len(lines) == 0 || strings.TrimRight(lines[0], "\r") != "---" {
		return ""
	}
	for _, raw := range lines[1:] {
		line := strings.TrimRight(raw, "\r")
		if line == "---" {
			break
		}
		k, val, ok := strings.Cut(line, ":")
		if ok && strings.TrimSpace(k) == key {
			return stripYAMLInlineValue(val)
		}
	}
	return ""
}

func manifestField(text, key string) string {
	for line := range strings.SplitSeq(text, "\n") {
		trimmed := strings.TrimSpace(line)
		k, val, ok := strings.Cut(trimmed, ":")
		if ok && strings.TrimSpace(k) == key {
			return stripYAMLInlineValue(val)
		}
	}
	return ""
}

func stripYAMLInlineValue(raw string) string {
	if val, _, hasComment := strings.Cut(raw, "#"); hasComment {
		raw = val
	}
	return strings.Trim(strings.TrimSpace(raw), `"'`)
}
