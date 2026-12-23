package envbinding

import (
	"context"
	"errors"
	"strings"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

type stubCatalog struct {
	resolved assetlibrary.ResolvedCapability
	err      error
	last     string
}

func (s *stubCatalog) ResolveCapability(_ context.Context, _ identity.Principal, workspaceID string, ref automation.CapabilityRef) (assetlibrary.ResolvedCapability, error) {
	s.last = workspaceID + " " + ref.String()
	return s.resolved, s.err
}

// 环境能力按 Marketplace 的解析结果记录名称、摘要和 CLI 平台；Marketplace 的错误映射为环境配置的错误。
func TestEnvironmentCapabilityResolverUsesTheMarketplace(t *testing.T) {
	t.Parallel()
	ref, _ := automation.ParseCapabilityRef("cli/0b6f2c1e-7a4d-4c1b-9f3e-2d5a6b7c8d9e@1.0.0")
	digest := strings.Repeat("a", 64)
	catalog := &stubCatalog{resolved: assetlibrary.ResolvedCapability{Ref: ref, Name: "e2e-count", Digest: digest, Platform: "any"}}
	resolver := EnvironmentCapabilityResolver{Assets: catalog}
	got, err := resolver.ResolveCapability(t.Context(), identity.Principal{SubjectID: "u"}, "ws", ref)
	if err != nil || got.Name != "e2e-count" || got.Digest != digest || got.Platform != "any" || catalog.last != "ws "+ref.String() {
		t.Fatalf("resolved = %#v, %v (%s)", got, err, catalog.last)
	}
	for source, want := range map[error]error{assetlibrary.ErrForbidden: environmentconfig.ErrForbidden, assetlibrary.ErrNotFound: environmentconfig.ErrCapabilityNotFound, assetlibrary.ErrInvalid: environmentconfig.ErrInvalid} {
		catalog.err = source
		if _, err = resolver.ResolveCapability(t.Context(), identity.Principal{}, "ws", ref); !errors.Is(err, want) {
			t.Fatalf("%v mapped to %v", source, err)
		}
	}
	other := errors.New("down")
	catalog.err = other
	if _, err = resolver.ResolveCapability(t.Context(), identity.Principal{}, "ws", ref); !errors.Is(err, other) {
		t.Fatalf("unexpected mapping %v", err)
	}
	if _, err = (EnvironmentCapabilityResolver{}).ResolveCapability(t.Context(), identity.Principal{}, "ws", ref); !errors.Is(err, environmentconfig.ErrUnavailable) {
		t.Fatalf("missing catalog = %v", err)
	}
}
