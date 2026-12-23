package source

import (
	"encoding/json"
	"errors"
	"os"
	"testing"

	sourcev1 "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
)

func workflowVerifyFixture(t *testing.T) verifyFixture {
	t.Helper()
	fixture := newVerifyFixture(t)
	fixture.result.Binding.SourceKind = sourcev1.EphemeralWorkflow
	fixture.result.Binding.PVCName, fixture.result.Binding.PVCUID, fixture.result.Volume = "", "", nil
	fixture.expected.kind = sourcev1.EphemeralWorkflow
	raw, err := json.Marshal(fixture.result)
	if err != nil {
		t.Fatal(err)
	}
	fixture.raw, fixture.marker.ProviderDigest = raw, digest(raw)
	fixture.write(t)
	return fixture
}

func TestWorkflowSourceConsumesExactPodAndRootOnce(t *testing.T) {
	f := workflowVerifyFixture(t)
	if reason := validateInitResult(f.result, sourcev1.Consumption{Nonce: f.expected.nonce, PodUID: f.expected.pod}); reason != "" {
		t.Fatal(reason)
	}
	proof, err := verifyAndConsume(f.paths, f.expected, allowKernelStub)
	if err != nil || !proof.ValidForRoot(f.paths.root) {
		t.Fatalf("proof=%v err=%v", proof, err)
	}
	if proof.ValidForRoot(t.TempDir()) {
		t.Fatal("proof escaped its root")
	}
	if _, err = verifyAndConsume(f.paths, f.expected, allowKernelStub); !errors.Is(err, ErrUnproven) {
		t.Fatalf("repeat=%v", err)
	}
}

func TestWorkflowSourceNeverWeakensPVCOrIdentityChecks(t *testing.T) {
	tests := []struct {
		name   string
		change func(*verifyFixture)
	}{
		{"development entry", func(f *verifyFixture) { f.expected.kind = "" }},
		{"unknown kind", func(f *verifyFixture) { f.result.Binding.SourceKind = "fresh"; f.expected.kind = "fresh" }},
		{"PVC hybrid", func(f *verifyFixture) { f.result.Binding.PVCName = "claim" }},
		{"volume hybrid", func(f *verifyFixture) { f.result.Volume = &sourcev1.Volume{PVName: "pv"} }},
		{"missing pod", func(f *verifyFixture) { f.result.Binding.PodUID = "" }},
		{"second generation", func(f *verifyFixture) { f.result.Binding.ConsumerGeneration = 2 }},
		{"mutable image", func(f *verifyFixture) { f.result.Binding.RunnerImage = "runner:latest" }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := workflowVerifyFixture(t)
			test.change(&f)
			raw, _ := json.Marshal(f.result)
			f.marker.ProviderDigest = digest(raw)
			f.write(t)
			if proof, err := verifyAndConsume(f.paths, f.expected, allowKernelStub); !errors.Is(err, ErrUnproven) || proof != nil {
				t.Fatalf("proof=%v err=%v", proof, err)
			}
			if _, err := os.Stat(f.paths.process); !os.IsNotExist(err) {
				t.Fatalf("failed identity consumed process: %v", err)
			}
		})
	}
}

func TestWorkflowProductionEntryRejectsMissingProtectedSource(t *testing.T) {
	// 单测进程不是PID 1，也没有固定只读Provider/marker挂载；不能用环境变量自签来源。
	t.Setenv(sourcev1.NonceEnv, testNonce)
	t.Setenv(sourcev1.PodUIDEnv, "forged-pod")
	if value, err := VerifyWorkflowAndConsume("workspace", "task", 1); value != nil || !errors.Is(err, ErrUnproven) {
		t.Fatalf("environment forged source: %v %v", value, err)
	}
}

func TestWorkflowFreshSourceBindsNewRuntimeGeneration(t *testing.T) {
	f := workflowVerifyFixture(t)
	f.result.Binding.ConsumerGeneration, f.expected.generation = 4, 4
	raw, _ := json.Marshal(f.result)
	f.marker.ProviderDigest = digest(raw)
	f.write(t)
	if reason := validateInitResult(f.result, sourcev1.Consumption{Nonce: f.expected.nonce, PodUID: f.expected.pod}); reason != "" {
		t.Fatal(reason)
	}
	if proof, err := verifyAndConsume(f.paths, f.expected, allowKernelStub); err != nil || proof == nil {
		t.Fatalf("fresh runtime 4: %v", err)
	}
}
