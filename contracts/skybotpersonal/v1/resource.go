// Package skybotpersonalv1 定义个人设备公开的资源与用量，不包含厂商凭据。
package skybotpersonalv1

import (
	"encoding/base64"
	"errors"
	"strings"
	"time"
)

type Model struct {
	ID          string   `json:"id"`
	DisplayName string   `json:"displayName"`
	Runtimes    []string `json:"runtimes"`
	ResourceID  string   `json:"resourceId,omitempty"`
}

// Resource 描述由用户在本机显式配置的认证来源；configured 不代表已完成真实推理。
type Resource struct {
	ID       string `json:"id"`
	Provider string `json:"provider"`
	AuthMode string `json:"authMode"`
	State    string `json:"state"`
	Usage    Usage  `json:"usage"`
}

// Usage 的状态区分未取得数据、官方未提供查询、查询失败和有效零用量。
type Usage struct {
	State     string     `json:"state"`
	Source    string     `json:"source,omitempty"`
	UpdatedAt *time.Time `json:"updatedAt,omitempty"`
	Windows   []Window   `json:"windows,omitempty"`
	Balances  []Balance  `json:"balances,omitempty"`
}

type Window struct {
	ID             string    `json:"id"`
	UsedPercentage float64   `json:"usedPercentage"`
	ResetsAt       time.Time `json:"resetsAt"`
}

// Balance 沿用厂商的十进制字符串，避免金额经过浮点数舍入。
type Balance struct {
	Currency string `json:"currency"`
	Total    string `json:"total"`
}

// NativeModelID 为同名模型的不同个人认证来源生成互不冲突的引用。
func NativeModelID(resourceID, model string) string {
	return "native:" + resourceID + ":" + base64.RawURLEncoding.EncodeToString([]byte(model))
}

// ParseNativeModelID 将稳定模型身份还原为资源与原生模型；旧 ChatGPT ID 由调用方保留原合同。
func ParseNativeModelID(id string) (resourceID, model string, err error) {
	rest, ok := strings.CutPrefix(id, "native:")
	if !ok {
		return "", "", errors.New("not a native personal model")
	}
	resourceID, encoded, ok := strings.Cut(rest, ":")
	decoded, decodeErr := base64.RawURLEncoding.DecodeString(encoded)
	if !ok || resourceID == "" || decodeErr != nil || len(decoded) == 0 || len(decoded) > 64 || strings.TrimSpace(string(decoded)) != string(decoded) {
		return "", "", errors.New("invalid native personal model")
	}
	return resourceID, string(decoded), nil
}

// NativeRuntime 仅解析已支持的个人原生执行器，不回退到平台运行时。
func NativeRuntime(id string) (string, bool) {
	resourceID, _, err := ParseNativeModelID(id)
	if err != nil {
		return "", false
	}
	for _, runtime := range []string{"claude", "qwen", "deepseek"} {
		if resourceID == runtime+"-subscription" || resourceID == runtime+"-api-key" {
			return runtime, true
		}
	}
	return "", false
}
