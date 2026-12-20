package source

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	sourcev1 "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
)

func localTestVolume() *sourcev1.Volume {
	return &sourcev1.Volume{Kind: "local", PVName: "pv-a", PVUID: "pv-uid", StorageClassName: "local-path", StorageClassUID: "sc-uid", Local: &sourcev1.LocalVolume{Provisioner: "rancher.io/local-path", NodeName: "node-a", NodeUID: "node-uid", LocalPathDigest: testNonce}}
}

func TestLocalSourceInitAndRunnerConsumeOnce(t *testing.T) {
	fixture := newVerifyFixture(t)
	fixture.result.Volume = localTestVolume()
	fixture.write(t)
	paths := initPaths{provider: fixture.paths.provider, markerDirectory: filepath.Dir(fixture.paths.marker), volume: fixture.paths.root}
	consumption := sourcev1.Consumption{SchemaVersion: sourcev1.SchemaVersion, Nonce: fixture.expected.nonce, PodUID: fixture.expected.pod}
	marker := initializeSource(t.Context(), paths, consumption, time.Second)
	if marker.Status != "ready" {
		t.Fatal(marker)
	}
	if err := writeDocument(paths.markerDirectory, sourcev1.MarkerName, marker); err != nil {
		t.Fatal(err)
	}
	verified, err := verifyAndConsume(fixture.paths, fixture.expected, allowKernelStub)
	if err != nil || !verified.ValidForRoot(paths.volume) {
		t.Fatal(verified, err)
	}
	if _, err = verifyAndConsume(fixture.paths, fixture.expected, allowKernelStub); err == nil {
		t.Fatal("repeated Runner accepted")
	}
	if retry := initializeSource(t.Context(), paths, consumption, time.Second); retry.Reason != "source_already_consumed" {
		t.Fatal(retry)
	}
}

func TestLocalSourceRejectsMixedAndIncompleteProof(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*sourcev1.Volume)
	}{
		{"missing-local", func(v *sourcev1.Volume) { v.Local = nil }},
		{"missing-node", func(v *sourcev1.Volume) { v.Local.NodeUID = "" }},
		{"missing-name", func(v *sourcev1.Volume) { v.Local.NodeName = "" }},
		{"bad-digest", func(v *sourcev1.Volume) { v.Local.LocalPathDigest = "bad" }},
		{"unknown-provider", func(v *sourcev1.Volume) { v.Local.Provisioner = "other" }},
		{"mixed-driver", func(v *sourcev1.Volume) { v.CSIDriver = "rancher.io/local-path" }},
		{"mixed-handle", func(v *sourcev1.Volume) { v.VolumeHandleDigest = testNonce }},
		{"unknown-kind", func(v *sourcev1.Volume) { v.Kind = "hostpath" }},
		{"implicit-csi", func(v *sourcev1.Volume) { v.Kind = "" }},
		{"explicit-csi", func(v *sourcev1.Volume) { v.Kind = "csi" }},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			fixture := newVerifyFixture(t)
			fixture.result.Volume = localTestVolume()
			test.mutate(fixture.result.Volume)
			raw, err := json.Marshal(fixture.result)
			if err != nil {
				t.Fatal(err)
			}
			fixture.marker.ProviderDigest = digest(raw)
			fixture.write(t)
			if _, err = verifyAndConsume(fixture.paths, fixture.expected, allowKernelStub); err == nil {
				t.Fatal("bad union accepted by Runner")
			}
			consumption := sourcev1.Consumption{SchemaVersion: sourcev1.SchemaVersion, Nonce: fixture.expected.nonce, PodUID: fixture.expected.pod}
			paths := initPaths{provider: fixture.paths.provider, volume: fixture.paths.root}
			if marker := initializeSource(t.Context(), paths, consumption, time.Second); marker.Status == "ready" {
				t.Fatal("bad union accepted by init")
			}
		})
	}
}

func TestLocalSourceRejectsUsedVolume(t *testing.T) {
	fixture := newVerifyFixture(t)
	fixture.result.Volume = localTestVolume()
	fixture.write(t)
	if err := os.WriteFile(filepath.Join(fixture.paths.root, "existing"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	consumption := sourcev1.Consumption{SchemaVersion: sourcev1.SchemaVersion, Nonce: fixture.expected.nonce, PodUID: fixture.expected.pod}
	if marker := initializeSource(t.Context(), initPaths{provider: fixture.paths.provider, volume: fixture.paths.root}, consumption, time.Second); marker.Reason != "source_unsupported" {
		t.Fatal(marker)
	}
}
