package environmentconfig_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	ec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	sandboxprofiletest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxprofiletest"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

const (
	skillAsset = "0b6f2c1e-7a4d-4c1b-9f3e-2d5a6b7c8d9e"
	cliAsset   = "1c7a3d2f-8b5e-4d2c-8a4f-3e6b7c8d9e0f"
	mcpAsset   = "2d8b4e3a-9c6f-4e3d-9b5a-4f7c8d9e0a1b"
)

// stubCatalog 按引用文本返回解析结果，并记录调用的工作区。
type stubCatalog struct {
	known      map[string]ec.ResolvedCapability
	err        error
	workspaces []string
}

func (s *stubCatalog) ResolveCapability(_ context.Context, _ iam.Principal, workspaceID string, ref automation.CapabilityRef) (ec.ResolvedCapability, error) {
	s.workspaces = append(s.workspaces, workspaceID)
	if s.err != nil {
		return ec.ResolvedCapability{}, s.err
	}
	resolved, ok := s.known[ref.String()]
	if !ok {
		return ec.ResolvedCapability{}, ec.ErrInvalid
	}
	resolved.Ref = ref
	return resolved, nil
}

func capRef(kind, asset, version string) string { return kind + "/" + asset + "@" + version }

func catalogService(t *testing.T) (*ec.Service, *stubCatalog) {
	t.Helper()
	service, _ := ec.New(sandboxprofiletest.NewMemoryRepository(), testCipher{}, &allowAuthorizer{})
	catalog := &stubCatalog{known: map[string]ec.ResolvedCapability{
		capRef("skill", skillAsset, "1.0.0"): {Name: "review", Digest: strings.Repeat("a", 64)},
		capRef("cli", cliAsset, "2.0.0"):     {Name: "count", Digest: strings.Repeat("b", 64), Platform: "linux/arm64"},
		capRef("mcp", mcpAsset, "0.4.1"):     {Name: "search", Digest: strings.Repeat("c", 64), Platform: "ignored"},
		capRef("cli", cliAsset, "3.0.0"):     {Name: "count", Digest: strings.Repeat("d", 64)},
		capRef("skill", skillAsset, "9.0.0"): {Name: "Bad Name", Digest: strings.Repeat("a", 64)},
	}}
	if err := service.SetCapabilityResolver(catalog); err != nil {
		t.Fatal(err)
	}
	return service, catalog
}

// 保存时每项能力都通过 Marketplace 解析，名称、摘要和平台只取解析结果。
func TestSaveEnvironmentRecordsResolvedCapabilities(t *testing.T) {
	service, catalog := catalogService(t)
	env, err := service.SaveEnvironment(t.Context(), admin(), ec.SaveEnvironmentRequest{Environment: ec.Environment{WorkspaceID: "ws", Name: "prod", Capabilities: []ec.Capability{
		{Kind: "skill", Name: "spoofed", Ref: " " + capRef("skill", skillAsset, "1.0.0") + " ", Digest: "spoofed", WorkspaceID: "other"},
		{Ref: capRef("cli", cliAsset, "2.0.0"), Platform: "any"},
		{Kind: "mcp", Ref: capRef("mcp", mcpAsset, "0.4.1")},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	want := []ec.Capability{
		{Kind: "skill", Name: "review", Ref: capRef("skill", skillAsset, "1.0.0"), Digest: strings.Repeat("a", 64), WorkspaceID: "ws"},
		{Kind: "cli", Name: "count", Ref: capRef("cli", cliAsset, "2.0.0"), Digest: strings.Repeat("b", 64), Platform: "linux/arm64", WorkspaceID: "ws"},
		{Kind: "mcp", Name: "search", Ref: capRef("mcp", mcpAsset, "0.4.1"), Digest: strings.Repeat("c", 64), WorkspaceID: "ws"},
	}
	for i := range want {
		if env.Capabilities[i] != want[i] {
			t.Fatalf("capability %d = %#v", i, env.Capabilities[i])
		}
	}
	if strings.Join(catalog.workspaces, ",") != "ws,ws,ws" {
		t.Fatalf("resolved in %v", catalog.workspaces)
	}
	kept, err := service.SaveEnvironment(t.Context(), admin(), ec.SaveEnvironmentRequest{Environment: ec.Environment{ID: env.ID, Name: "renamed"}, ExpectedRevision: env.Revision})
	if err != nil || len(kept.Capabilities) != len(want) || len(catalog.workspaces) != 3 {
		t.Fatalf("kept = %#v, %v", kept, err)
	}
	cleared, err := service.SaveEnvironment(t.Context(), admin(), ec.SaveEnvironmentRequest{Environment: ec.Environment{ID: env.ID, Name: "prod", Capabilities: []ec.Capability{}}, ExpectedRevision: kept.Revision})
	if err != nil || len(cleared.Capabilities) != 0 || cleared.Revision != kept.Revision+1 {
		t.Fatalf("cleared = %#v, %v", cleared, err)
	}
}

func TestSaveEnvironmentRejectsInvalidCapabilities(t *testing.T) {
	service, _ := catalogService(t)
	save := func(capabilities ...ec.Capability) error {
		_, err := service.SaveEnvironment(t.Context(), admin(), ec.SaveEnvironmentRequest{Environment: ec.Environment{WorkspaceID: "ws", Name: "prod", Capabilities: capabilities}})
		return err
	}
	skill := ec.Capability{Ref: capRef("skill", skillAsset, "1.0.0")}
	cases := map[string][]ec.Capability{
		"legacy format":  {{Kind: "skill", Ref: "review@1.0.0"}},
		"kind mismatch":  {{Kind: "mcp", Ref: skill.Ref}},
		"same asset":     {skill, {Ref: capRef("skill", skillAsset, "1.0.1")}},
		"unknown":        {{Ref: capRef("mcp", mcpAsset, "9.9.9")}},
		"no platform":    {{Ref: capRef("cli", cliAsset, "3.0.0")}},
		"bad asset name": {{Ref: capRef("skill", skillAsset, "9.0.0")}},
	}
	for name, capabilities := range cases {
		if err := save(capabilities...); !errors.Is(err, ec.ErrInvalid) {
			t.Fatalf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	tooMany := make([]ec.Capability, ec.MaxCapabilities+1)
	if err := save(tooMany...); !errors.Is(err, ec.ErrInvalid) {
		t.Fatalf("too many: %v", err)
	}
	if _, err := service.SaveEnvironment(t.Context(), iam.Principal{SubjectID: "member"}, ec.SaveEnvironmentRequest{Environment: ec.Environment{Name: "prod", Capabilities: []ec.Capability{skill}}}); !errors.Is(err, ec.ErrForbidden) {
		t.Fatalf("non-operator err = %v", err)
	}
}

func TestSaveEnvironmentNeedsCatalogOnlyForCapabilities(t *testing.T) {
	service, _ := ec.New(sandboxprofiletest.NewMemoryRepository(), testCipher{}, &allowAuthorizer{})
	if err := service.SetCapabilityResolver(nil); !errors.Is(err, ec.ErrInvalid) {
		t.Fatal(err)
	}
	_, err := service.SaveEnvironment(t.Context(), admin(), ec.SaveEnvironmentRequest{Environment: ec.Environment{Name: "prod", Capabilities: []ec.Capability{{Ref: capRef("skill", skillAsset, "1.0.0")}}}})
	if !errors.Is(err, ec.ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if _, err = service.SaveEnvironment(t.Context(), admin(), ec.SaveEnvironmentRequest{Environment: ec.Environment{Name: "prod"}}); err != nil {
		t.Fatal(err)
	}
	catalog := &stubCatalog{err: ec.ErrForbidden}
	_ = service.SetCapabilityResolver(catalog)
	_, err = service.SaveEnvironment(t.Context(), admin(), ec.SaveEnvironmentRequest{Environment: ec.Environment{Name: "prod", Capabilities: []ec.Capability{{Ref: capRef("skill", skillAsset, "1.0.0"), WorkspaceID: "ws-2"}}}})
	if !errors.Is(err, ec.ErrForbidden) || catalog.workspaces[0] != "ws-2" {
		t.Fatalf("platform environment: err = %v, workspaces %v", err, catalog.workspaces)
	}
}

func TestMigrateCapabilityConvertsLegacyReferences(t *testing.T) {
	cases := []struct {
		in   ec.Capability
		want string
		ok   bool
	}{
		{ec.Capability{Kind: "skill", Name: "notes", Ref: "notes@1.0.0"}, "notes@1.0.0", false},
		{ec.Capability{Kind: "mcp", Ref: mcpAsset + "@0.4.1"}, capRef("mcp", mcpAsset, "0.4.1"), true},
		{ec.Capability{Kind: "cli", Ref: capRef("cli", cliAsset, "2.0.0")}, capRef("cli", cliAsset, "2.0.0"), true},
		{ec.Capability{Kind: "mcp", Ref: "not-a-uuid@0.4.1"}, "not-a-uuid@0.4.1", false},
		{ec.Capability{Kind: "skill", Ref: "notes"}, "notes", false},
		{ec.Capability{Kind: "agent", Ref: "x@1.0.0"}, "x@1.0.0", false},
	}
	for _, c := range cases {
		got, ok := ec.MigrateCapability(c.in)
		if got.Ref != c.want || ok != c.ok || got.Name != c.in.Name {
			t.Fatalf("%q: %#v %v", c.in.Ref, got, ok)
		}
	}
	migrated, changed := ec.MigrateCapabilities([]ec.Capability{cases[2].in, cases[3].in})
	if changed || len(migrated) != 2 {
		t.Fatalf("unchanged list reported %v", migrated)
	}
	if _, changed = ec.MigrateCapabilities([]ec.Capability{cases[1].in}); !changed {
		t.Fatal("legacy MCP reference with a stable ID was not migrated")
	}
}
