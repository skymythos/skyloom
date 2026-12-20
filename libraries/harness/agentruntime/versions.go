package agentruntime

import (
	_ "embed"
	"encoding/json"
)

// 安装锁本身同时供 npm ci 与 Go 目录读取，不生成另一份版本描述。
//
//go:embed npm/package-lock.json
var bundledInstallationLock []byte

//go:embed npm/overlays/claude/package-lock.json
var claudeOverlayLock []byte

//go:embed npm/overlays/qwen/package-lock.json
var qwenOverlayLock []byte

type installedPackage struct {
	Version  string `json:"version"`
	Resolved string `json:"resolved"`
	Link     bool   `json:"link"`
}

var installation = readInstallation()

func readInstallation() map[string]installedPackage {
	merged := make(map[string]installedPackage)
	for _, raw := range [][]byte{bundledInstallationLock, claudeOverlayLock, qwenOverlayLock} {
		var lock struct {
			Packages map[string]installedPackage `json:"packages"`
		}
		if err := json.Unmarshal(raw, &lock); err != nil || len(lock.Packages) == 0 {
			panic("invalid embedded Harness installation lock")
		}
		for key, entry := range lock.Packages {
			if key == "" {
				continue
			}
			if entry.Link {
				entry = lock.Packages[entry.Resolved]
			}
			merged[key] = entry
		}
	}
	return merged
}

// PackageVersion 返回实际安装锁中的包版本，缺失意味着构建输入不完整，拒绝启动。
func PackageVersion(name string) string {
	entry := installation["node_modules/"+name]
	if entry.Version == "" {
		panic("Harness package missing from installation lock: " + name)
	}
	return entry.Version
}
