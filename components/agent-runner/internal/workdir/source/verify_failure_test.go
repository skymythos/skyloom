package source

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	sourcev1 "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
)

func TestValidReadySourceRejectsEachMalformedProofFact(t *testing.T) {
	mutations := []struct {
		name  string
		apply func(*sourcev1.Result)
	}{
		{"schema", func(v *sourcev1.Result) { v.SchemaVersion = "other" }},
		{"status", func(v *sourcev1.Result) { v.Status = "unavailable" }},
		{"reason", func(v *sourcev1.Result) { v.Reason = "source_mismatch" }},
		{"missing volume", func(v *sourcev1.Result) { v.Volume = nil }},
		{"binding nonce", func(v *sourcev1.Result) { v.Binding.Nonce = "bad" }},
		{"binding pod", func(v *sourcev1.Result) { v.Binding.PodUID = "other" }},
		{"binding owner", func(v *sourcev1.Result) { v.Binding.OwnerID = "other" }},
		{"binding environment", func(v *sourcev1.Result) { v.Binding.EnvironmentID = "other" }},
		{"binding generation", func(v *sourcev1.Result) { v.Binding.ConsumerGeneration = 2 }},
		{"image", func(v *sourcev1.Result) { v.Binding.RunnerImage = "runner:latest" }},
		{"missing binding", func(v *sourcev1.Result) { v.Binding.PVCUID = " " }},
		{"volume digest", func(v *sourcev1.Result) { v.Volume.VolumeHandleDigest = "not-a-nonce" }},
		{"missing volume field", func(v *sourcev1.Result) { v.Volume.CSIDriver = "" }},
	}
	for _, test := range mutations {
		t.Run(test.name, func(t *testing.T) {
			result := sourceReadyResult(testNonce, "pod-a", "owner-a", "env-a", 1)
			test.apply(&result)
			expected := expectedIdentity{nonce: testNonce, pod: "pod-a", owner: "owner-a", environment: "env-a", generation: 1}
			if validReadySource(result, expected) {
				t.Fatal("malformed source proof accepted")
			}
		})
	}
}

func TestVerifyAndConsumeRejectsUnavailableOrUntrustedInputs(t *testing.T) {
	tests := []struct {
		name    string
		prepare func(*testing.T, *verifyFixture)
		kernel  func(string, string) error
	}{
		{"kernel check", func(_ *testing.T, _ *verifyFixture) {}, func(string, string) error { return errors.New("mount not read-only") }},
		{"marker unavailable", func(_ *testing.T, f *verifyFixture) {
			f.marker.Status = "unavailable"
			f.marker.Reason = "source_unsupported"
		}, allowKernelStub},
		{"marker schema", func(_ *testing.T, f *verifyFixture) { f.marker.SchemaVersion = "other" }, allowKernelStub},
		{"marker trailing JSON", func(t *testing.T, f *verifyFixture) {
			f.write(t)
			if err := os.WriteFile(f.paths.marker, []byte(`{} {}`), 0o600); err != nil {
				t.Fatal(err)
			}
		}, allowKernelStub},
		{"provider missing", func(t *testing.T, f *verifyFixture) {
			f.write(t)
			if err := os.Remove(f.paths.provider); err != nil {
				t.Fatal(err)
			}
		}, allowKernelStub},
		{"workspace missing", func(t *testing.T, f *verifyFixture) {
			f.write(t)
			if err := os.Remove(f.paths.root); err != nil {
				t.Fatal(err)
			}
		}, allowKernelStub},
		{"process store missing", func(t *testing.T, f *verifyFixture) {
			f.write(t)
			if err := os.Remove(filepath.Dir(f.paths.process)); err != nil {
				t.Fatal(err)
			}
		}, allowKernelStub},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := newVerifyFixture(t)
			test.prepare(t, &fixture)
			if test.name != "marker trailing JSON" && test.name != "provider missing" && test.name != "workspace missing" && test.name != "process store missing" {
				fixture.write(t)
			}
			if verified, err := verifyAndConsume(fixture.paths, fixture.expected, test.kernel); err == nil || verified != nil {
				t.Fatalf("verification = %#v, %v; want rejection", verified, err)
			}
		})
	}
}

func TestVerifiedNilAndRegularFileRootsAreRejected(t *testing.T) {
	if (*Verified)(nil).ValidForRoot(t.TempDir()) {
		t.Fatal("nil proof was accepted")
	}
	file := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if (&Verified{identity: "proof", rootIdentity: "1:1"}).ValidForRoot(file) {
		t.Fatal("regular file root was accepted")
	}
}
