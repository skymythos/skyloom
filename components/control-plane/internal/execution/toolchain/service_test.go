package toolchain_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/toolchaintest"
)

func TestDetectControlledRepositoryRequirements(t *testing.T) {
	files := map[string][]byte{
		".java-version": []byte("17\n"), "go.mod": []byte("module example\ngo 1.25\ntoolchain go1.26.5\n"),
		"rust-toolchain.toml": []byte("[toolchain]\nchannel = \"1.89.0\"\n"), ".python-version": []byte("3.13\n"), ".nvmrc": []byte("v24\n"),
		".mvn/wrapper/maven-wrapper.properties":    []byte("distributionUrl=https\\://repo.maven.apache.org/maven2/org/apache/maven/apache-maven/3.9.11/apache-maven-3.9.11-bin.zip\n"),
		"gradle/wrapper/gradle-wrapper.properties": []byte("distributionUrl=https\\://services.gradle.org/distributions/gradle-9.0.0-bin.zip\n"),
	}
	r, err := toolchain.Detect(files)
	if err != nil {
		t.Fatal(err)
	}
	want := map[toolchain.Kind]string{toolchain.Java: "17", toolchain.Go: "1.26.5", toolchain.Rust: "1.89.0", toolchain.Python: "3.13", toolchain.NodeJS: "24", toolchain.Maven: "3.9.11", toolchain.Gradle: "9.0.0"}
	for kind, version := range want {
		if r.Versions[kind] != version {
			t.Fatalf("%s=%q want %q", kind, r.Versions[kind], version)
		}
	}
	if len(r.Inputs) != len(files) {
		t.Fatalf("inputs=%d", len(r.Inputs))
	}
}
func TestDetectRejectsFloatingAndUnsafeWrapper(t *testing.T) {
	for name, files := range map[string]map[string][]byte{"floating": {".nvmrc": []byte("latest")}, "unsafe": {"gradle/wrapper/gradle-wrapper.properties": []byte("distributionUrl=https://user:secret@example/gradle-9.0.0-bin.zip")}} {
		t.Run(name, func(t *testing.T) {
			if _, err := toolchain.Detect(files); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestServiceFreezesApprovedCatalogPolicyAndPrivateSources(t *testing.T) {
	repo := toolchaintest.NewMemoryRepository()
	svc, _ := toolchain.New(repo)
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	digest := "sha256:" + strings.Repeat("a", 64)
	platform := "linux/arm64"
	versions := map[toolchain.Kind]string{toolchain.Java: "21.0.11", toolchain.Go: "1.26.5", toolchain.Rust: "1.89.0", toolchain.Python: "3.13.15", toolchain.NodeJS: "24.19.0", toolchain.Maven: "3.9.11", toolchain.Gradle: "9.0.0"}
	var releases []toolchain.Release
	defaults := map[toolchain.Kind]string{}
	for _, kind := range toolchain.OrderedKinds {
		id := string(kind) + "-approved"
		release, err := svc.PublishRelease(context.Background(), admin, toolchain.PublishReleaseRequest{Release: toolchain.Release{ID: id, Kind: kind, Version: versions[kind], Platform: platform, RunnerImageDigest: digest}})
		if err != nil {
			t.Fatal(err)
		}
		releases = append(releases, release)
		defaults[kind] = id
	}
	endpoints := map[toolchain.Kind]string{}
	for _, kind := range toolchain.OrderedKinds {
		endpoints[kind] = "https://packages.example/" + string(kind)
	}
	profile, err := svc.SaveSourceProfile(context.Background(), admin, toolchain.SaveSourceProfileRequest{Profile: toolchain.SourceProfile{ID: "enterprise", Name: "Enterprise", Endpoints: endpoints, PublicFallback: false}})
	if err != nil {
		t.Fatal(err)
	}
	policy, err := svc.SavePolicy(context.Background(), admin, toolchain.SavePolicyRequest{Policy: toolchain.WorkspacePolicy{WorkspaceID: "platform", AllowedReleaseIDs: releaseIDs(releases), Defaults: defaults, SourceProfileID: profile.ID}})
	if err != nil {
		t.Fatal(err)
	}
	revision := strings.Repeat("b", 40)
	lock, err := svc.Resolve(context.Background(), toolchain.ResolveRequest{WorkspaceID: "platform", RepositoryRevision: revision, Platform: platform, RunnerImageDigest: digest, Files: map[string][]byte{".java-version": []byte("21")}})
	if err != nil {
		t.Fatal(err)
	}
	if lock.PolicyRevision != policy.Revision || lock.SourceProfile.Revision != profile.Revision || lock.SourceProfile.PublicFallback {
		t.Fatalf("lock=%+v", lock)
	}
	if got, err := lock.Digest(); err != nil || !strings.HasPrefix(got, "sha256:") {
		t.Fatalf("digest=%q err=%v", got, err)
	}
	if _, err := svc.Resolve(context.Background(), toolchain.ResolveRequest{WorkspaceID: "platform", RepositoryRevision: revision, Platform: platform, RunnerImageDigest: digest, Files: map[string][]byte{".java-version": []byte("25")}}); err == nil {
		t.Fatal("unapproved explicit version must fail")
	}
}
func releaseIDs(values []toolchain.Release) []string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = v.ID
	}
	return out
}

func TestMemoryRepositoryCASAndImmutableRelease(t *testing.T) {
	repo := toolchaintest.NewMemoryRepository()
	svc, _ := toolchain.New(repo)
	admin := identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}}
	release := toolchain.Release{ID: "java-approved", Kind: toolchain.Java, Version: "21.0.11", Platform: "linux/arm64", RunnerImageDigest: "sha256:" + strings.Repeat("a", 64)}
	if _, err := svc.PublishRelease(t.Context(), admin, toolchain.PublishReleaseRequest{Release: release}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PublishRelease(t.Context(), admin, toolchain.PublishReleaseRequest{Release: release}); !errors.Is(err, toolchain.ErrReleaseExists) {
		t.Fatalf("duplicate=%v", err)
	}
}
