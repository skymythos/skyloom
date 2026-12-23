// Package valuebinding 定义显式固定值和同环境变量引用；固定值中的模板外观不触发插值。
package valuebinding

import (
	"errors"
	"regexp"
	"strings"
)

var ErrInvalid = errors.New("invalid value binding")
var keyPattern = regexp.MustCompile(`^[A-Z_][A-Z0-9_]{0,127}$`)

// Value 的 kind 是唯一取值依据；nil Value 仅用于敏感值的安全回显和保留原值请求。
type Value struct {
	Kind   string  `json:"kind"`
	Value  *string `json:"value,omitempty"`
	Key    string  `json:"key,omitempty"`
	Secret bool    `json:"secret,omitempty"`
}

// ValidKey 检查完整变量名称或名称后缀。
func ValidKey(key string) bool { return keyPattern.MatchString(key) }

// Validate 拒绝混合分支；allowOmittedLiteral 仅用于保留已保存敏感值的请求。
func (v Value) Validate(allowOmittedLiteral bool) error {
	switch v.Kind {
	case "literal":
		if v.Key != "" || v.Value == nil && !allowOmittedLiteral || v.Value != nil && len(*v.Value) > 65536 {
			return ErrInvalid
		}
	case "envRef":
		if v.Value != nil || !ValidKey(v.Key) {
			return ErrInvalid
		}
	default:
		return ErrInvalid
	}
	return nil
}

// MCPPrefix 根据稳定英文服务名生成前缀，展示名称不参与变量身份。
func MCPPrefix(name string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(name) {
		if r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String() + "_"
}
