package acpdriver

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestWorkNodeEnvironmentUsesOnlyPreparedHomes(t *testing.T) {
	shared := t.TempDir()
	private := t.TempDir()
	d := &Driver{config: Config{Environment: []string{"HOME=" + shared, "CODEX_HOME=" + filepath.Join(shared, ".codex"), "CLAUDE_CONFIG_DIR=" + filepath.Join(shared, ".claude")}, WorkNodeHomes: map[string]string{"configured": private}}}
	for _, tc := range []struct{ id, home string }{{"ordinary", shared}, {"configured", private}, {"other", shared}} {
		env := d.environmentForWorkNode("codex", tc.id)
		for key, path := range map[string]string{"HOME": tc.home, "CODEX_HOME": filepath.Join(tc.home, ".codex"), "CLAUDE_CONFIG_DIR": filepath.Join(tc.home, ".claude")} {
			if !slices.Contains(env, key+"="+path) {
				t.Errorf("%s does not use prepared %s", tc.id, key)
			}
		}
	}
}
