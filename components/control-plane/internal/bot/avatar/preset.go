package avatar

import "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/avatarpreset"

// EffectivePreset 优先使用有效预设，否则按稳定身份生成与前端一致的默认头像。
func EffectivePreset(preset, seed string) string {
	return avatarpreset.EffectivePreset(preset, seed)
}

// ValidPreset 判断头像预设是否为兼容的空值或受支持的形状与颜色组合。
func ValidPreset(preset string) bool {
	return avatarpreset.ValidPreset(preset)
}
