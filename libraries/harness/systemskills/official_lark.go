package systemskills

import (
	"embed"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"sync"
)

const officialLarkVersion = "v1.0.98"
const officialLarkRoot = "official-lark/v1.0.98"

//go:embed all:official-lark/v1.0.98
var officialLarkFiles embed.FS

var officialLarkCache struct {
	sync.Once
	bundles []Bundle
	err     error
}

// officialLarkBundles 将固定上游 Skills 原文作为系统资产分发。
// 每个 Skill 加同一份 MIT License；不改写官方指令或相对引用。
func officialLarkBundles() []Bundle {
	officialLarkCache.Do(func() {
		officialLarkCache.bundles, officialLarkCache.err = loadOfficialLarkBundles()
	})
	if officialLarkCache.err != nil {
		panic("invalid bundled Lark Skills: " + officialLarkCache.err.Error())
	}
	return officialLarkCache.bundles
}

func loadOfficialLarkBundles() ([]Bundle, error) {
	license, err := officialLarkFiles.ReadFile(officialLarkRoot + "/LICENSE")
	if err != nil {
		return nil, err
	}
	directories, err := officialLarkFiles.ReadDir(officialLarkRoot + "/skills")
	if err != nil {
		return nil, err
	}
	bundles := make([]Bundle, 0, len(directories))
	for _, directory := range directories {
		if !directory.IsDir() || !strings.HasPrefix(directory.Name(), "lark-") {
			return nil, fmt.Errorf("unexpected Lark Skill entry %q", directory.Name())
		}
		bundle, err := loadOfficialLarkBundle(directory.Name(), license)
		if err != nil {
			return nil, err
		}
		bundles = append(bundles, bundle)
	}
	return bundles, nil
}

func loadOfficialLarkBundle(name string, license []byte) (Bundle, error) {
	root := path.Join(officialLarkRoot, "skills", name)
	bundle := Bundle{Name: name, Version: officialLarkVersion}
	err := fs.WalkDir(officialLarkFiles, root, func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		data, err := officialLarkFiles.ReadFile(name)
		if err != nil {
			return err
		}
		bundle.Files = append(bundle.Files, File{Path: strings.TrimPrefix(name, root+"/"), Content: data})
		return nil
	})
	if err != nil {
		return Bundle{}, err
	}
	if len(bundle.Files) == 0 || bundle.Files[0].Path != "SKILL.md" {
		return Bundle{}, fmt.Errorf("lark skill %q is missing SKILL.md", bundle.Name)
	}
	bundle.Files = append(bundle.Files, File{Path: "LICENSE.txt", Content: license})
	bundle.Digest = bundleDigest(bundle)
	return bundle, nil
}
