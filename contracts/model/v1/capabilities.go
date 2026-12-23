package v1

import (
	"math"
	"slices"
)

// Capabilities captures a model's frozen token bounds and supported input
// modalities across contracts, control-plane, and harness layers.
type Capabilities struct {
	ContextWindowTokens int      `json:"contextWindowTokens,omitempty"`
	MaxOutputTokens     int      `json:"maxOutputTokens,omitempty"`
	InputModalities     []string `json:"inputModalities,omitempty"`
}

// Clone returns a copy of c with an independent InputModalities slice.
func (c Capabilities) Clone() Capabilities {
	return Capabilities{
		ContextWindowTokens: c.ContextWindowTokens,
		MaxOutputTokens:     c.MaxOutputTokens,
		InputModalities:     slices.Clone(c.InputModalities),
	}
}

// Equal reports whether c and other describe identical capabilities.
func (c Capabilities) Equal(other Capabilities) bool {
	return c.ContextWindowTokens == other.ContextWindowTokens &&
		c.MaxOutputTokens == other.MaxOutputTokens &&
		slices.Equal(c.InputModalities, other.InputModalities)
}

// Valid reports whether the token bounds are non-negative.
func (c Capabilities) Valid() bool {
	return c.ContextWindowTokens >= 0 && c.MaxOutputTokens >= 0
}

// HasTokenCapacities reports whether both context window and max output token
// capacities are strictly positive.
func (c Capabilities) HasTokenCapacities() bool {
	return c.ContextWindowTokens > 0 && c.MaxOutputTokens > 0
}

// ToRuntime converts signed capabilities into unsigned runtime capacities,
// clamping negative bounds to zero.
func (c Capabilities) ToRuntime() RuntimeCapabilities {
	return RuntimeCapabilities{
		ContextWindowTokens: clampToUint64(c.ContextWindowTokens),
		MaxOutputTokens:     clampToUint64(c.MaxOutputTokens),
		InputModalities:     slices.Clone(c.InputModalities),
	}
}

// RuntimeCapabilities carries unsigned token capacities for manifest, CLI, and
// agent-runner execution layers.
type RuntimeCapabilities struct {
	ContextWindowTokens uint64   `yaml:"contextWindowTokens,omitempty" json:"contextWindowTokens,omitempty"`
	MaxOutputTokens     uint64   `yaml:"maxOutputTokens,omitempty" json:"maxOutputTokens,omitempty"`
	InputModalities     []string `yaml:"inputModalities,omitempty" json:"inputModalities,omitempty"`
}

// Clone returns a copy of c with an independent InputModalities slice.
func (c RuntimeCapabilities) Clone() RuntimeCapabilities {
	return RuntimeCapabilities{
		ContextWindowTokens: c.ContextWindowTokens,
		MaxOutputTokens:     c.MaxOutputTokens,
		InputModalities:     slices.Clone(c.InputModalities),
	}
}

// Equal reports whether c and other describe identical runtime capabilities.
func (c RuntimeCapabilities) Equal(other RuntimeCapabilities) bool {
	return c.ContextWindowTokens == other.ContextWindowTokens &&
		c.MaxOutputTokens == other.MaxOutputTokens &&
		slices.Equal(c.InputModalities, other.InputModalities)
}

// ToCapabilities converts unsigned runtime capacities into signed capabilities,
// clamping values above math.MaxInt.
func (c RuntimeCapabilities) ToCapabilities() Capabilities {
	return Capabilities{
		ContextWindowTokens: clampToInt(c.ContextWindowTokens),
		MaxOutputTokens:     clampToInt(c.MaxOutputTokens),
		InputModalities:     slices.Clone(c.InputModalities),
	}
}

func clampToUint64(v int) uint64 {
	if v <= 0 {
		return 0
	}
	return uint64(v)
}

func clampToInt(v uint64) int {
	if v >= uint64(math.MaxInt) {
		return math.MaxInt
	}
	return int(v)
}
