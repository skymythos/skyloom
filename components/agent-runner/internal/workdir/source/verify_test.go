package source

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	sourcev1 "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
)

const testNonce = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func TestVerifyAndConsumeRequiresEveryExpectedIdentityAndExactProviderBytes(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*sourcev1.Result, *sourcev1.Marker, *expectedIdentity)
	}{
		{"owner mismatch", func(_ *sourcev1.Result, _ *sourcev1.Marker, expected *expectedIdentity) {
			expected.owner = "other-owner"
		}},
		{"environment mismatch", func(_ *sourcev1.Result, _ *sourcev1.Marker, expected *expectedIdentity) {
			expected.environment = "other-env"
		}},
		{"nonce mismatch", func(_ *sourcev1.Result, marker *sourcev1.Marker, expected *expectedIdentity) {
			marker.Nonce = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
			expected.nonce = marker.Nonce
		}},
		{"pod mismatch", func(_ *sourcev1.Result, marker *sourcev1.Marker, expected *expectedIdentity) {
			marker.PodUID = "other-pod"
			expected.pod = marker.PodUID
		}},
		{"generation mismatch", func(_ *sourcev1.Result, _ *sourcev1.Marker, expected *expectedIdentity) { expected.generation = 2 }},
		{"provider bytes changed", func(result *sourcev1.Result, marker *sourcev1.Marker, _ *expectedIdentity) {
			result.Binding.SpecDigest = "different"
			raw, _ := json.Marshal(result)
			if len(raw) == 0 {
				panic("empty fixture")
			}
			marker.ProviderDigest = digest(raw[:len(raw)-1])
		}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			fixture := newVerifyFixture(t)
			test.mutate(&fixture.result, &fixture.marker, &fixture.expected)
			fixture.write(t)
			if verified, err := verifyAndConsume(fixture.paths, fixture.expected, allowKernelStub); err == nil || verified != nil {
				t.Fatalf("verification = %#v, %v; want rejection", verified, err)
			}
			if _, err := os.Stat(fixture.paths.process); !os.IsNotExist(err) {
				t.Fatalf("process consumption was created: %v", err)
			}
		})
	}
}

func TestVerifyAndConsumePinsReadyMarkerToRawProviderDigest(t *testing.T) {
	fixture := newVerifyFixture(t)
	fixture.write(t)
	verified, err := verifyAndConsume(fixture.paths, fixture.expected, allowKernelStub)
	if err != nil {
		t.Fatal(err)
	}
	if verified.Identity() != digest(fixture.raw) {
		t.Fatalf("identity=%q want raw-byte digest %q", verified.Identity(), digest(fixture.raw))
	}
	if !verified.ValidForRoot(fixture.paths.root) {
		t.Fatal("verified source is not valid for original workspace root")
	}
	// Deleting unrelated execution state cannot erase the persistent source process token.
	executionDB := filepath.Join(filepath.Dir(fixture.paths.process), "execution.sqlite")
	if err = os.WriteFile(executionDB, []byte("state"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(executionDB); err != nil {
		t.Fatal(err)
	}
	if second, secondErr := verifyAndConsume(fixture.paths, fixture.expected, allowKernelStub); secondErr == nil || second != nil {
		t.Fatalf("second verification = %#v, %v; want O_EXCL rejection", second, secondErr)
	}
}

func TestVerifiedProofDoesNotFollowWorkspaceDirectoryReplacement(t *testing.T) {
	fixture := newVerifyFixture(t)
	fixture.write(t)
	verified, err := verifyAndConsume(fixture.paths, fixture.expected, allowKernelStub)
	if err != nil {
		t.Fatal(err)
	}
	original := fixture.paths.root
	replacement := original + "-replacement"
	if err = os.Rename(original, replacement); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(original, 0o700); err != nil {
		t.Fatal(err)
	}
	if verified.ValidForRoot(original) {
		t.Fatal("proof remained valid for a replacement workspace directory")
	}
	if !verified.ValidForRoot(replacement) {
		t.Fatal("proof lost binding to the original workspace directory")
	}
}

type verifyFixture struct {
	paths    verifyPaths
	expected expectedIdentity
	result   sourcev1.Result
	marker   sourcev1.Marker
	raw      []byte
}

func newVerifyFixture(t *testing.T) verifyFixture {
	t.Helper()
	base := t.TempDir()
	providerDir, markerDir, root, processDir := filepath.Join(base, "provider"), filepath.Join(base, "marker"), filepath.Join(base, "workspace"), filepath.Join(base, "process")
	for _, dir := range []string{providerDir, markerDir, root, processDir} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	consumption := sourcev1.Consumption{SchemaVersion: sourcev1.SchemaVersion, Nonce: testNonce, PodUID: "pod-a"}
	result := sourceReadyResult(consumption.Nonce, consumption.PodUID, "owner-a", "env-a", 1)
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	return verifyFixture{
		paths:    verifyPaths{provider: filepath.Join(providerDir, sourcev1.ProviderDataKey), marker: filepath.Join(markerDir, sourcev1.MarkerName), process: filepath.Join(processDir, "consumption.json"), root: root},
		expected: expectedIdentity{owner: "owner-a", environment: "env-a", nonce: testNonce, pod: "pod-a", generation: 1},
		result:   result, marker: sourcev1.Marker{SchemaVersion: sourcev1.SchemaVersion, Status: "ready", Nonce: testNonce, PodUID: "pod-a", ProviderDigest: digest(raw)}, raw: raw,
	}
}

func (fixture verifyFixture) write(t *testing.T) {
	t.Helper()
	raw, err := json.Marshal(fixture.result)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(fixture.paths.provider, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	marker, err := json.Marshal(fixture.marker)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(fixture.paths.marker, marker, 0o600); err != nil {
		t.Fatal(err)
	}
}

func sourceReadyResult(nonce, pod, owner, environment string, generation uint64) sourcev1.Result {
	return sourcev1.Result{
		SchemaVersion: sourcev1.SchemaVersion, Status: "ready",
		Binding: sourcev1.Binding{Nonce: nonce, InstallationID: "install-a", ProviderInstanceID: "provider-a", OwnerID: owner, EnvironmentID: environment, PVCName: "pvc-a", PVCUID: "pvc-uid-a", SandboxName: "sandbox-a", SandboxUID: "sandbox-uid-a", SpecDigest: "sha256:spec", PodUID: pod, ConsumerGeneration: generation, RunnerImage: "runner@sha256:" + testNonce},
		Volume:  &sourcev1.Volume{PVName: "pv-a", PVUID: "pv-uid-a", StorageClassName: "sc-a", StorageClassUID: "sc-uid-a", CSIDriver: "csi.example", VolumeHandleDigest: testNonce},
	}
}

func allowKernelStub(string, string) error { return nil }
