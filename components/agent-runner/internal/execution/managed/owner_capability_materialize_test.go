package managed

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

func TestTwoUsersMaterializeOnlyTheirOwnSkills(t *testing.T) {
	goSkill := compileOwnerSkill(t, "---\nname: go\ndescription: Owner Go skill\nversion: 1.0.0\n---\n\n# Go\n")
	javaSkill := compileOwnerSkill(t, "---\nname: java\ndescription: Owner Java skill\nversion: 1.0.0\n---\n\n# Java\n")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/go":
			_, _ = w.Write(goSkill.Archive)
		case "/java":
			_, _ = w.Write(javaSkill.Archive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	engine := NewSupervisorManagedEngine("owner", t.TempDir(), nil)
	aliceRoot, aliceHome := t.TempDir(), t.TempDir()
	bobRoot, bobHome := t.TempDir(), t.TempDir()
	if err := engine.materializeMemberSkills(t.Context(), aliceRoot, aliceHome, ownerSkillRequest("go", goSkill.SHA256, server.URL+"/go")); err != nil {
		t.Fatal(err)
	}
	if err := engine.materializeMemberSkills(t.Context(), bobRoot, bobHome, ownerSkillRequest("java", javaSkill.SHA256, server.URL+"/java")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(aliceRoot, "capabilities", "skills", "go")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(aliceRoot, "capabilities", "skills", "java")); !os.IsNotExist(err) {
		t.Fatalf("alice received bob's skill: %v", err)
	}
	if _, err := os.Stat(filepath.Join(bobRoot, "capabilities", "skills", "java")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(bobRoot, "capabilities", "skills", "go")); !os.IsNotExist(err) {
		t.Fatalf("bob received alice's skill: %v", err)
	}
	rejected := ownerSkillRequest("go", strings.Repeat("c", 64), server.URL+"/go")
	if err := engine.materializeMemberSkills(t.Context(), t.TempDir(), t.TempDir(), rejected); err == nil {
		t.Fatal("a skill whose bytes do not match the frozen digest was materialized")
	}
}

func compileOwnerSkill(t *testing.T, body string) skillbundle.Result {
	t.Helper()
	compiler, err := skillbundle.New(skillbundle.DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	archive, err := compiler.Compile([]skillbundle.File{{Path: "SKILL.md", Content: []byte(body), Mode: 0o644}})
	if err != nil {
		t.Fatal(err)
	}
	return archive
}

func ownerSkillRequest(name, digest, downloadURL string) managedrole.StartRequest {
	request := managedEngineTestRequest()
	request.CapabilityDownloadToken = "download-token"
	request.Capabilities.Version = runnerv1.CapabilityLockVersion
	request.Capabilities.Skills = []runnerv1.SkillBundleLock{{ID: name, SkillName: name, Version: "1.0.0", Digest: "sha256:" + digest, BlobRef: digest, DownloadURL: downloadURL, EntryPoint: "SKILL.md", Required: true}}
	request.Capabilities.StageProfiles = []runnerv1.StageCapabilityProfile{{WorkNodeID: managedWorkNodeID, Skills: []string{name}}}
	return request
}
