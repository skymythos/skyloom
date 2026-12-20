package automation

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// 能力类型。Skill 和 CLI 是按摘要下载的包；MCP 是派发时渲染的服务地址。
const (
	CapabilitySkill = "skill"
	CapabilityCLI   = "cli"
	CapabilityMCP   = "mcp"
)

// 包布局。Skill 包的根目录有 SKILL.md。CLI 包的根目录有 CLI.md，命令放在 bin/ 下。
// 两种包都用同一个编译器生成确定的 ZIP，摘要是 ZIP 的 SHA-256。
const (
	SkillManifest = "SKILL.md"
	CLIManifest   = "CLI.md"
	CLIBinDir     = "bin"
)

// WorkerInfoPath 是 Worker 报告执行平台的路径。
const WorkerInfoPath = "/automation/info"

var marketplaceRef = regexp.MustCompile(`^(skill|cli|mcp)/([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})@([0-9]+\.[0-9]+\.[0-9]+(?:[-+][0-9A-Za-z.-]+)?)$`)

// CapabilityRef 引用 Marketplace 中一个资产的确定版本，文本形式是 <kind>/<资产 ID>@<版本>。
type CapabilityRef struct {
	Kind    string
	AssetID string
	Version string
}

// ParseCapabilityRef 解析步骤和环境中的能力引用。
func ParseCapabilityRef(raw string) (CapabilityRef, error) {
	match := marketplaceRef.FindStringSubmatch(raw)
	if match == nil {
		return CapabilityRef{}, fmt.Errorf("invalid capability reference %q", raw)
	}
	return CapabilityRef{Kind: match[1], AssetID: match[2], Version: match[3]}, nil
}

func (r CapabilityRef) String() string {
	return r.Kind + "/" + r.AssetID + "@" + r.Version
}

// Package 报告这种能力是否需要下载安装。
func (r CapabilityRef) Package() bool {
	return r.Kind == CapabilitySkill || r.Kind == CapabilityCLI
}

// CapabilityPackage 是步骤要安装的一个 Skill 或 CLI 包。Worker 按 Digest 下载并校验，
// 然后按 Kind 安装：Skill 链接到 Agent 的 Skill 目录，CLI 的命令链接到 PATH 中的目录。
type CapabilityPackage struct {
	Kind string `json:"kind"`
	Ref  string `json:"ref"`
	// Name 是 Skill 的安装目录名，也用于日志。它来自资产名称，满足 [a-z][a-z0-9-]*。
	Name string `json:"name"`
	// Digest 是包 ZIP 的 SHA-256，64 位小写十六进制。
	Digest string `json:"digest"`
}

// CapabilityDownloads 是派发时签发的下载凭据。它和 MCP 请求头一样是临时凭据：
// 不写入 Run 或 Revision，Worker 不写日志。Run 恢复时控制面签发新的凭据。
type CapabilityDownloads struct {
	// BaseURL 是控制面的包下载地址，不带结尾的 /。
	BaseURL   string    `json:"baseUrl"`
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// URL 返回一个包的下载地址。
func (d CapabilityDownloads) URL(digest string) string {
	return strings.TrimSuffix(d.BaseURL, "/") + "/" + digest
}

// WorkerInfo 是 Worker 报告的执行信息。发布时用 Platform 检查 CLI 包的平台。
type WorkerInfo struct {
	// Platform 是 GOOS/GOARCH，例如 linux/arm64。
	Platform string `json:"platform"`
}

// validateCapabilityRefs 检查步骤的能力引用：格式正确，同一资产只出现一次。
func validateCapabilityRefs(refs []string) error {
	seen := map[string]bool{}
	for _, raw := range refs {
		ref, err := ParseCapabilityRef(raw)
		if err != nil {
			return err
		}
		if seen[ref.Kind+"/"+ref.AssetID] {
			return fmt.Errorf("capability %s/%s is listed twice", ref.Kind, ref.AssetID)
		}
		seen[ref.Kind+"/"+ref.AssetID] = true
	}
	return nil
}
