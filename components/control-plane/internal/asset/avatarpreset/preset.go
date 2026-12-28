// Package avatarpreset defines built-in employee avatar shape, color, and material presets and deterministic fallback selection.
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

// ValidPreset reports whether preset is empty or a supported shape-color(-material) preset.
func ValidPreset(preset string) bool {
	if preset == "" {
		return true
	}
	shape, rest, ok := strings.Cut(preset, "-")
	if !ok || !validShape(shape) {
		return false
	}
	color, material, hasMaterial := strings.Cut(rest, "-")
	if !validColor(color) {
		return false
	}
	if !hasMaterial {
		return true
	}
	return validMaterial(material)
}

func validShape(shape string) bool {
	switch shape {
	case "spark", "mochi", "bloom", "clover", "cloud", "shield", "dome", "hexagon", "pebble", "squircle",
		"sphere", "cube", "capsule", "cylinder", "cone", "diamond":
		return true
	default:
		return false
	}
}

func validColor(color string) bool {
	switch color {
	case "amber", "rose", "violet", "cyan", "lime", "blue":
		return true
	default:
		return false
	}
}

func validMaterial(material string) bool {
	switch material {
	case "flat", "plush", "sticker", "matrix":
		return true
	default:
		return false
	}
}
