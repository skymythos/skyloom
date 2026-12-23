// Package avatarpreset defines built-in employee avatar shape/color presets and deterministic fallback selection.
package avatarpreset

import (
	"hash/fnv"
	"strings"
)

// EffectivePreset returns preset when valid, or selects a deterministic preset derived from seed.
func EffectivePreset(preset, seed string) string {
	if preset != "" && ValidPreset(preset) {
		return preset
	}
	presets := [...]string{"cloud-amber", "cloud-rose", "cloud-violet", "cloud-cyan", "cloud-lime", "cloud-blue"}
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(seed))
	return presets[hash.Sum32()%uint32(len(presets))]
}

// ValidPreset reports whether preset is empty or a supported shape-color pair.
func ValidPreset(preset string) bool {
	if preset == "" {
		return true
	}
	shape, color, ok := strings.Cut(preset, "-")
	if !ok {
		return false
	}
	switch shape {
	case "cloud", "sphere", "cube", "capsule", "cylinder", "cone", "diamond":
	default:
		return false
	}
	switch color {
	case "amber", "rose", "violet", "cyan", "lime", "blue":
		return true
	default:
		return false
	}
}
