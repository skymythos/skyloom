// Package runtimefeature 定义 Sandbox 可选功能的查询与命令合同，不包含下载地址或进程凭据。
package runtimefeature

import "time"

const (
	Browser = "browser"

	// ModeHeadless 是无显示的默认模式；ModeHeaded 在 Sandbox 内用虚拟显示运行有头浏览器。
	ModeHeadless = "headless"
	ModeHeaded   = "headed"
)

// Status 同时表达安装和运行事实；DownloadedBytes 为实测已保存字节（含续传部分），0 总量表示未知。
type Status struct {
	ID        string `json:"id"`
	Version   string `json:"version"`
	State     string `json:"state"`
	Installed bool   `json:"installed"`
	// DownloadCachePresent 表示 HOME 中确有可清理制品；nil 表示旧 Runtime 尚未报告此事实。
	DownloadCachePresent *bool     `json:"downloadCachePresent,omitempty"`
	Revision             uint64    `json:"revision"`
	DownloadedBytes      int64     `json:"downloadedBytes"`
	TotalBytes           int64     `json:"totalBytes"`
	ErrorCode            string    `json:"errorCode,omitempty"`
	Mode                 string    `json:"mode"`
	UpdatedAt            time.Time `json:"updatedAt"`
}

// Command 使用客户端操作 ID 去重，版本只在命令受理时增加，下载进度不使停止按钮失效。
// 例如 revision=2 的 enable 受理后返回 revision=3；重复 operationId 不会重放旧 enable。
type Command struct {
	Action           string `json:"action"`
	OperationID      string `json:"operationId"`
	ExpectedRevision uint64 `json:"expectedRevision"`
	// Mode 只在 enable/start 时生效；省略表示保留当前模式。
	Mode string `json:"mode,omitempty"`
}

func ValidAction(action string) bool {
	return action == "enable" || action == "start" || action == "stop" || action == "uninstall"
}

// ValidMode 允许空值表示沿用当前模式；显式取值只有 headless 与 headed。
func ValidMode(mode string) bool {
	return mode == "" || mode == ModeHeadless || mode == ModeHeaded
}

// NormalizeMode 把契约中的空值解释为默认 headless，不做其它宽松兼容。
func NormalizeMode(mode string) string {
	if mode == "" {
		return ModeHeadless
	}
	return mode
}
