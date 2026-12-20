package toolchain_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/toolchaintest"
)

// 复现仓库 go 1.25.0 与批准镜像 Go 1.26.5 的真实组合，经过 Detect、Policy 和 Resolve。
func TestResolveGoMinimumRequirement(t *testing.T) {
	svc, req := goRequirementFixture(t)
	req.Files = map[string][]byte{"go.mod": []byte("module example.org/repository\n\ngo 1.25.0\n")}
	lock, err := svc.Resolve(t.Context(), req)
	if err != nil {
		t.Fatalf("approved Go 1.26.5 must satisfy go 1.25.0: %v", err)
	}
	for _, component := range lock.Components {
		if component.Kind == toolchain.Go && component.Version != "1.26.5" {
			t.Fatalf("unexpected frozen Go: %+v", component)
		}
	}
	if len(lock.Inputs) != 1 || lock.Inputs[0].Path != "go.mod" {
		t.Fatalf("repository evidence missing: %+v", lock.Inputs)
	}
	if err := lock.Validate(); err != nil {
		t.Fatal(err)
	}
}

func goRequirementFixture(t *testing.T) (*toolchain.Service, toolchain.ResolveRequest) {
	t.Helper()
	svc, err := toolchain.New(toolchaintest.NewMemoryRepository())
	if err != nil {
		t.Fatal(err)
	}
	digest := "sha256:" + strings.Repeat("b", 64)
	versions := map[toolchain.Kind]string{toolchain.Java: "21.0.11", toolchain.Go: "1.26.5", toolchain.Rust: "1.89.0", toolchain.Python: "3.13.15", toolchain.NodeJS: "24.19.0", toolchain.Maven: "3.9.11", toolchain.Gradle: "9.0.0"}
	var releases []toolchain.Release
	endpoints := map[toolchain.Kind]string{}
	for _, kind := range toolchain.OrderedKinds {
		releases = append(releases, toolchain.Release{ID: string(kind) + "-approved", Kind: kind, Version: versions[kind], Platform: "linux/arm64", RunnerImageDigest: digest})
		endpoints[kind] = "https://packages.example/" + string(kind)
	}
	if err := svc.Bootstrap(t.Context(), releases, toolchain.SourceProfile{ID: "public-oss", Name: "Approved sources", Endpoints: endpoints}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.EnsureWorkspacePolicy(t.Context(), "workspace", releases, "public-oss"); err != nil {
		t.Fatal(err)
	}
	return svc, toolchain.ResolveRequest{WorkspaceID: "workspace", RepositoryRevision: strings.Repeat("a", 40), Platform: "linux/arm64", RunnerImageDigest: digest}
}

func TestResolveGoRequirementBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name, contents string
		wantError      bool
	}{
		{"same release", "go 1.26.5", false},
		{"newer patch satisfies minimum", "go 1.26.4", false},
		{"language version", "go 1.25", false},
		{"suggested toolchain", "go 1.25.0\ntoolchain go1.26.4", false},
		{"requested newer patch", "go 1.26.6", true},
		{"requested newer minor", "go 1.27.0", true},
		{"suggested newer toolchain", "go 1.25.0\ntoolchain go1.27.0", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, req := goRequirementFixture(t)
			req.Files = map[string][]byte{"go.mod": []byte("module example.org/repository\n" + tc.contents + "\n")}
			lock, err := svc.Resolve(t.Context(), req)
			if tc.wantError {
				if !errors.Is(err, toolchain.ErrNoMatch) {
					t.Fatalf("expected ErrNoMatch, got %v", err)
				}
				for _, detail := range []string{"kind=go", "required=", "reason=version_unavailable", "compatibleApprovedVersions=[1.26.5]"} {
					if !strings.Contains(err.Error(), detail) {
						t.Fatalf("missing %q: %v", detail, err)
					}
				}
			} else if err != nil || lock.Validate() != nil {
				t.Fatalf("lock=%+v error=%v", lock, err)
			}
		})
	}
}

func TestResolveGoPreservesCatalogBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name                              string
		approved                          bool
		platform, digest, version, reason string
	}{
		{"unapproved newer release", false, "linux/arm64", "", "1.27.0", "version_unavailable"},
		{"different platform", true, "linux/amd64", "", "1.27.0", "version_unavailable"},
		{"different image", true, "linux/arm64", "sha256:" + strings.Repeat("c", 64), "1.27.0", "version_unavailable"},
		{"ambiguous compatible releases", true, "linux/arm64", "", "1.26.4", "ambiguous_approved_versions"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, req := goRequirementFixture(t)
			admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
			digest := tc.digest
			if digest == "" {
				digest = req.RunnerImageDigest
			}
			_, err := svc.PublishRelease(t.Context(), admin, toolchain.PublishReleaseRequest{Release: toolchain.Release{ID: "another-go", Kind: toolchain.Go, Version: tc.version, Platform: tc.platform, RunnerImageDigest: digest}})
			if err != nil {
				t.Fatal(err)
			}
			if tc.approved {
				policy, err := svc.GetPolicy(t.Context(), admin, req.WorkspaceID)
				if err != nil {
					t.Fatal(err)
				}
				policy.AllowedReleaseIDs = append(policy.AllowedReleaseIDs, "another-go")
				if _, err = svc.SavePolicy(t.Context(), admin, toolchain.SavePolicyRequest{Policy: policy, ExpectedRevision: policy.Revision}); err != nil {
					t.Fatal(err)
				}
			}
			minimum := "1.27.0"
			if tc.reason == "ambiguous_approved_versions" {
				minimum = "1.25.0"
			}
			req.Files = map[string][]byte{"go.mod": []byte("module example\ngo " + minimum + "\n")}
			_, err = svc.Resolve(t.Context(), req)
			if !errors.Is(err, toolchain.ErrNoMatch) || !strings.Contains(err.Error(), "reason="+tc.reason) {
				t.Fatalf("expected %s: %v", tc.reason, err)
			}
		})
	}
}

func TestDetectRejectsGoToolchainBelowLanguageMinimum(t *testing.T) {
	_, err := toolchain.Detect(map[string][]byte{"go.mod": []byte("module example\ngo 1.27.0\ntoolchain go1.26.5\n")})
	if !errors.Is(err, toolchain.ErrInvalid) {
		t.Fatalf("invalid lower toolchain accepted: %v", err)
	}
}

func TestOtherToolchainsRetainVersionMatching(t *testing.T) {
	for _, kind := range []toolchain.Kind{toolchain.Java, toolchain.Rust, toolchain.Python, toolchain.NodeJS, toolchain.Maven, toolchain.Gradle} {
		if toolchain.MatchesVersion(kind, "1.25.0", "1.26.5") {
			t.Fatalf("%s unexpectedly allows newer exact version", kind)
		}
	}
}

func TestUnchangedBootstrapPolicyDoesNotAdvanceRevision(t *testing.T) {
	svc, req := goRequirementFixture(t)
	repo := toolchain.ServiceRepository(svc)
	before, err := repo.GetPolicy(t.Context(), req.WorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	releases, err := repo.ListReleases(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	after, err := svc.EnsureWorkspacePolicy(t.Context(), req.WorkspaceID, releases, before.SourceProfileID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Revision != before.Revision {
		t.Fatalf("unchanged preflight changed policy revision: %d -> %d", before.Revision, after.Revision)
	}
}

func TestBootstrapPolicyStillUpdatesChangedBaselineAndPreservesAdministratorPolicy(t *testing.T) {
	svc, req := goRequirementFixture(t)
	repo := toolchain.ServiceRepository(svc)
	before, err := repo.GetPolicy(t.Context(), req.WorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	releases, err := repo.ListReleases(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for i := range releases {
		if releases[i].Kind == toolchain.Go {
			releases[i].ID = "go-new"
			releases[i].Version = "1.26.8"
		}
	}
	profile, err := repo.GetSourceProfile(t.Context(), before.SourceProfileID)
	if err != nil {
		t.Fatal(err)
	}
	if err = svc.Bootstrap(t.Context(), releases, profile); err != nil {
		t.Fatal(err)
	}
	changed, err := svc.EnsureWorkspacePolicy(t.Context(), req.WorkspaceID, releases, profile.ID)
	if err != nil || changed.Revision != before.Revision+1 || changed.Defaults[toolchain.Go] != "go-new" {
		t.Fatalf("baseline failed to advance: %+v %v", changed, err)
	}
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	changed.Defaults[toolchain.Go] = before.Defaults[toolchain.Go]
	changed.AllowedReleaseIDs = append(changed.AllowedReleaseIDs, before.Defaults[toolchain.Go])
	manual, err := svc.SavePolicy(t.Context(), admin, toolchain.SavePolicyRequest{Policy: changed, ExpectedRevision: changed.Revision})
	if err != nil {
		t.Fatal(err)
	}
	kept, err := svc.EnsureWorkspacePolicy(t.Context(), req.WorkspaceID, releases, profile.ID)
	if err != nil || kept.Revision != manual.Revision || kept.Defaults[toolchain.Go] != manual.Defaults[toolchain.Go] {
		t.Fatalf("administrator policy replaced: %+v %v", kept, err)
	}
}
