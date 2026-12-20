package sandboxmodel

import (
	"context"
	"testing"
	"time"

	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

type fakeLifecycleProvider struct{ creates int }

func (f *fakeLifecycleProvider) Create(_ context.Context, spec sandbox.SandboxSpec) (sandbox.Handle, error) {
	f.creates++
	return sandbox.Handle{ID: spec.SandboxID, ProviderInstanceID: "builtin-1"}, nil
}
func (*fakeLifecycleProvider) Get(context.Context, sandbox.Handle) (sandbox.Status, error) {
	return sandbox.Status{}, nil
}
func (*fakeLifecycleProvider) List(context.Context) ([]sandbox.Handle, error) { return nil, nil }
func (*fakeLifecycleProvider) Bind(context.Context, sandbox.Handle, string, string) error {
	return nil
}
func (*fakeLifecycleProvider) Delete(context.Context, sandbox.Handle) error { return nil }

func validSpec() Spec {
	artifact := sandboxcatalog.RuntimeArtifactRef{Kind: sandboxcatalog.ArtifactOCIImage, Reference: "registry.example/fusion-runner", Digest: "sha256:" + repeat("a", 64), Platform: "linux/amd64"}
	return Spec{
		Selection:      sandboxcatalog.Selection{ProviderID: "builtin", ProviderRevision: 1, InstanceID: "builtin-1", InstanceRevision: 1, ProtocolVersion: ProtocolVersion, Template: sandboxcatalog.TemplateRef{ID: "default", Version: "1.0.0"}, Artifact: artifact, RunnerAccessMode: sandboxcatalog.RunnerAccessDirect, PolicyRevision: 1},
		PolicyRevision: 1,
		Lifecycle:      sandbox.SandboxSpec{InstallationID: "fusion-local", SandboxID: "sandbox-1", TaskID: "task-1", WorkspaceID: "workspace-1", RuntimeRevision: 1, TemplateRef: "default@1.0.0", Resources: sandbox.ResourceRequirements{Requests: map[string]string{"cpu": "100m"}}, Bootstrap: sandbox.BootstrapPlan{Runtime: sandbox.RuntimePlan{Image: artifact.Reference + "@" + artifact.Digest}, Repository: sandbox.RepositoryPlan{URL: "https://github.com/example/repo.git", BaseBranch: "main", BaseRevision: repeat("b", 40)}, Network: sandbox.NetworkIntent{EgressPolicy: sandbox.EgressDenyAll}, Readiness: sandbox.Readiness{HTTPPath: "/healthz", Port: 8080, Timeout: time.Second}}, RequiredFeatures: []sandbox.Feature{sandbox.FeatureLifecycle, sandbox.FeatureBootstrap}},
	}
}

func TestBridgeValidatesOCIAndFreezesInstance(t *testing.T) {
	backend := &fakeLifecycleProvider{}
	bridge, _ := NewBridge(backend)
	spec := validSpec()
	spec.Selection.Reasons = []string{"z", "a"}
	digestA, err := spec.Digest()
	if err != nil {
		t.Fatal(err)
	}
	spec.Selection.Reasons = []string{"a", "z"}
	digestB, err := spec.Digest()
	if err != nil {
		t.Fatal(err)
	}
	if digestA != digestB {
		t.Fatalf("digest is not canonical: %s != %s", digestA, digestB)
	}
	handle, err := bridge.Create(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if backend.creates != 1 || handle.ProviderInstanceID != "builtin-1" {
		t.Fatalf("create=%d handle=%+v", backend.creates, handle)
	}
}

func TestBridgeFailsClosedBeforeCallingLifecycleProvider(t *testing.T) {
	for name, mutate := range map[string]func(*Spec){
		"rootfs": func(s *Spec) { s.Selection.Artifact.Kind = sandboxcatalog.ArtifactRootFS },
		"unknown feature": func(s *Spec) {
			s.Lifecycle.RequiredFeatures = append(s.Lifecycle.RequiredFeatures, sandbox.Feature("vm-snapshot"))
		},
		"artifact mismatch": func(s *Spec) {
			s.Lifecycle.Bootstrap.Runtime.Image = "registry.example/other@sha256:" + repeat("c", 64)
		},
	} {
		t.Run(name, func(t *testing.T) {
			backend := &fakeLifecycleProvider{}
			bridge, _ := NewBridge(backend)
			spec := validSpec()
			mutate(&spec)
			_, err := bridge.Create(context.Background(), spec)
			if err == nil {
				t.Fatal("expected rejection")
			}
			if backend.creates != 0 {
				t.Fatal("lifecycle Create was called before validation")
			}
		})
	}
	if _, err := NewBridge(nil); err == nil {
		t.Fatal("nil provider must fail")
	}
}

func repeat(value string, count int) string {
	result := ""
	for i := 0; i < count; i++ {
		result += value
	}
	return result
}
