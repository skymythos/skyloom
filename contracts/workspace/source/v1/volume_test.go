package workspacesourcev1

import (
	"strings"
	"testing"
)

func TestVolumeValidRequiresOneCompleteSource(t *testing.T) {
	for _, kind := range []string{"", "csi", "local"} {
		t.Run("valid-"+kind, func(t *testing.T) {
			volume := testVolume(kind)
			if !volume.Valid() {
				t.Fatalf("valid source rejected: %+v", volume)
			}
		})
	}
	for _, test := range []struct {
		name, kind string
		change     func(*Volume)
	}{
		{"missing identity", "", func(v *Volume) { v.PVUID = "" }},
		{"blank identity", "local", func(v *Volume) { v.StorageClassUID = " " }},
		{"missing driver", "", func(v *Volume) { v.CSIDriver = "" }},
		{"bad handle", "csi", func(v *Volume) { v.VolumeHandleDigest = "bad" }},
		{"uppercase digest", "csi", func(v *Volume) { v.VolumeHandleDigest = strings.Repeat("A", 64) }},
		{"mixed csi", "csi", func(v *Volume) { v.Local = &LocalVolume{} }},
		{"unknown", "local", func(v *Volume) { v.Kind = "hostpath" }},
		{"missing local", "local", func(v *Volume) { v.Local = nil }},
		{"local driver", "local", func(v *Volume) { v.CSIDriver = "fake" }},
		{"local handle", "local", func(v *Volume) { v.VolumeHandleDigest = strings.Repeat("a", 64) }},
		{"missing node", "local", func(v *Volume) { v.Local.NodeUID = "" }},
		{"unknown provisioner", "local", func(v *Volume) { v.Local.Provisioner = "other" }},
		{"bad path digest", "local", func(v *Volume) { v.Local.LocalPathDigest = "bad" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			volume := testVolume(test.kind)
			test.change(volume)
			if volume.Valid() {
				t.Fatalf("invalid source accepted: %+v", volume)
			}
		})
	}
	var missing *Volume
	if missing.Valid() {
		t.Fatal("nil volume accepted")
	}
}

func testVolume(kind string) *Volume {
	v := &Volume{Kind: kind, PVName: "pv", PVUID: "pv-uid", StorageClassName: "class", StorageClassUID: "class-uid"}
	if kind == "local" {
		v.Local = &LocalVolume{Provisioner: "rancher.io/local-path", NodeName: "node", NodeUID: "node-uid", LocalPathDigest: strings.Repeat("a", 64)}
	} else {
		v.CSIDriver, v.VolumeHandleDigest = "csi.example", strings.Repeat("a", 64)
	}
	return v
}
