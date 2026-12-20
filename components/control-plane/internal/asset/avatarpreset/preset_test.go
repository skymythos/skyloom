package avatarpreset_test

import (
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/avatarpreset"
)

func TestValidPresetAndEffectivePreset(t *testing.T) {
	t.Parallel()

	for _, valid := range []string{"", "cloud-amber", "diamond-blue", "sphere-cyan"} {
		if !avatarpreset.ValidPreset(valid) {
			t.Fatalf("expected ValidPreset(%q) to be true", valid)
		}
	}
	for _, invalid := range []string{"invalid", "cloud-green", "star-amber", "-amber"} {
		if avatarpreset.ValidPreset(invalid) {
			t.Fatalf("expected ValidPreset(%q) to be false", invalid)
		}
	}

	if got := avatarpreset.EffectivePreset("cube-rose", "seed-1"); got != "cube-rose" {
		t.Fatalf("expected explicit preset cube-rose, got %q", got)
	}
	fallback1 := avatarpreset.EffectivePreset("bad", "user-42")
	fallback2 := avatarpreset.EffectivePreset("", "user-42")
	if fallback1 != fallback2 || !avatarpreset.ValidPreset(fallback1) || fallback1 == "" {
		t.Fatalf("unexpected deterministic fallback: %q vs %q", fallback1, fallback2)
	}
}
