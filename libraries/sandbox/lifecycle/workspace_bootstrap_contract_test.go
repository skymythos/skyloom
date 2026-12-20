package sandbox

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestPersistentWorkspaceBootstrapFieldsAreOptionalForLegacyDigest(t *testing.T) {
	workspace := PersistentWorkspace{Reference: "dev-user-a"}
	encoded, err := json.Marshal(workspace)
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != `{"claimName":"dev-user-a"}` {
		t.Fatalf("legacy workspace JSON = %s", encoded)
	}
	spec := SandboxSpec{
		Purpose: PurposeDevelopment, InstallationID: "fusion-local", SandboxID: "dev-a", TaskID: "dev-a",
		OwnerID: "user-a", RuntimeRevision: 1, TemplateRef: "dev-workbench@1", PersistentWorkspace: &workspace,
		Resources: ResourceRequirements{Requests: map[string]string{"cpu": "2"}},
		Bootstrap: BootstrapPlan{
			Runtime:   RuntimePlan{Image: "registry.example/fusion@sha256:" + strings.Repeat("a", 64), Command: []string{"/app/fusion-harness", "sandbox"}},
			Network:   NetworkIntent{EgressPolicy: EgressAllowList, AllowedHosts: []string{"control-plane.fusion.svc:8082"}},
			Readiness: Readiness{HTTPPath: "/healthz", Port: 8081, Timeout: 30 * time.Second},
		},
		RequiredFeatures: []Feature{FeatureLifecycle, FeatureBootstrap},
	}
	digest, err := spec.SpecDigest()
	if err != nil {
		t.Fatal(err)
	}
	if digest != "sha256:1b9acd3aa96ebab6df3d37b9249e4c221dc4cdb3852c3c3d982c9c51f5c23826" {
		t.Fatalf("legacy digest changed: %s", digest)
	}
	workspace.Identity = "original-volume-identity"
	retryDigest, err := spec.SpecDigest()
	if err != nil || retryDigest == digest || workspace.Identity != "original-volume-identity" {
		t.Fatalf("workspace identity did not fence digest or caller changed: digest=%s retry=%s workspace=%+v err=%v", digest, retryDigest, workspace, err)
	}
	workspace.Identity = "replacement-volume-identity"
	replacedDigest, err := spec.SpecDigest()
	if err != nil || replacedDigest == retryDigest {
		t.Fatalf("same reference with different identity reused digest: first=%s replaced=%s err=%v", retryDigest, replacedDigest, err)
	}
}

func TestPersistentWorkspaceBootstrapStatusJSONRoundTrips(t *testing.T) {
	status := PersistentWorkspaceStatus{
		Reference: "dev-user-a", Identity: "pvc-uid-a", Ready: true, SizeGiB: 50,
		Bootstrap: &WorkspaceBootstrapRef{Nonce: "nonce-a", OwnerID: "owner-a", EnvironmentID: "env-a", Identity: "pvc-uid-a"},
	}
	encoded, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	var decoded PersistentWorkspaceStatus
	if err = json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Bootstrap == nil || *decoded.Bootstrap != *status.Bootstrap {
		t.Fatalf("bootstrap ref = %#v, want %#v", decoded.Bootstrap, status.Bootstrap)
	}
}
