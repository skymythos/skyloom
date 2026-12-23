package application

import (
	"strings"
	"testing"
)

// 相同镜像身份可重复启动；registry、repository、platform 或 digest 不同都不能复用不可变版本。
func TestBuiltinSandboxTemplateVersionIdentity(t *testing.T) {
	t.Parallel()
	digest := "sha256:" + strings.Repeat("a", 64)
	reference := "localhost:5001/fusion-runtime"
	baseline := builtinSandboxTemplateVersion(reference, digest, "linux/arm64")
	if baseline != builtinSandboxTemplateVersion(reference, digest, "linux/arm64") {
		t.Fatal("same image and platform changed template version")
	}
	if !strings.HasPrefix(baseline, "1.0.0-"+strings.Repeat("a", 12)+"-") {
		t.Fatalf("digest prefix missing from template version: %q", baseline)
	}
	for name, changed := range map[string]string{
		"registry":           builtinSandboxTemplateVersion("ghcr.io/skymythos-ai/fusion-runtime", digest, "linux/arm64"),
		"repository":         builtinSandboxTemplateVersion("localhost:5001/another-runtime", digest, "linux/arm64"),
		"platform":           builtinSandboxTemplateVersion(reference, digest, "linux/amd64"),
		"digest":             builtinSandboxTemplateVersion(reference, "sha256:"+strings.Repeat("b", 64), "linux/arm64"),
		"digest-same-prefix": builtinSandboxTemplateVersion(reference, "sha256:"+strings.Repeat("a", 12)+strings.Repeat("b", 52), "linux/arm64"),
	} {
		if changed == baseline {
			t.Errorf("%s reused immutable template version %q", name, baseline)
		}
	}
	if got := builtinSandboxTemplateVersion(reference, "sha256:abc", "linux/arm64"); !strings.HasPrefix(got, "1.0.0-abc-") {
		t.Fatalf("short digest lost historical bound: %q", got)
	}
}
