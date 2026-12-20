package application

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func profileRunnerSkillCatalog(t *testing.T) (ownerCapabilityCatalog, assetlibrary.ManagedCapabilityReference, assetlibrary.ManagedCapabilityReference) {
	t.Helper()
	compiler, err := skillbundle.New(skillbundle.DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	bundles := make(map[string]skillbundle.Result)
	for _, name := range []string{"go", "java"} {
		bundle, err := compiler.Compile([]skillbundle.File{{Path: "SKILL.md", Content: []byte("---\nname: " + name + "\ndescription: Owner " + name + " skill\nversion: 1.0.0\n---\n\n# " + name + "\n"), Mode: 0o644}})
		if err != nil {
			t.Fatal(err)
		}
		bundles[name] = bundle
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-download-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		bundle, ok := bundles[r.URL.Path[1:]]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(bundle.Archive)
	}))
	t.Cleanup(server.Close)
	catalog := ownerCapabilityCatalog{skills: make(map[string]sandbox.SkillBundleLock), token: "fixture-download-token"}
	refs := make(map[string]assetlibrary.ManagedCapabilityReference)
	for name, bundle := range bundles {
		digest := "sha256:" + bundle.SHA256
		catalog.skills[name] = sandbox.SkillBundleLock{ID: name, SkillName: name, Version: "1.0.0", Digest: digest, BlobRef: bundle.SHA256, DownloadURL: server.URL + "/" + name, EntryPoint: "SKILL.md", Required: true}
		optional := false
		refs[name] = assetlibrary.ManagedCapabilityReference{Required: &optional, Kind: "skill", Name: name, Version: "1.0.0", Digest: digest}
	}
	return catalog, refs["go"], refs["java"]
}

func assertConfiguredProfilesInRunner(t *testing.T, requests ...managedrole.StartRequest) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(requests)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "requests.json")
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	clear(data)
	repo := repoRootFromWD(t)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	binary := cachedGoBinary(t, filepath.Join(repo, "components/agent-runner"), "test", "-c", "./internal/execution/managed")
	proxy := cachedGoBinary(t, filepath.Join(repo, "components/helpers/mcp-proxy"), "build", "./cmd/mcp-proxy")
	command := exec.CommandContext(ctx, binary, "-test.run=^TestConfiguredProfileWireFixture$", "-test.timeout=30s")
	command.Env = append(os.Environ(), "FUSION_CONFIGURED_PROFILE_REQUEST="+file, "FUSION_CONFIGURED_PROFILE_PROXY="+proxy)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("configured profile Runner: %v\n%s", err, output)
	}
}
