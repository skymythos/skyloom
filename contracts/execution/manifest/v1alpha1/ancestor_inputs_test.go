package v1alpha1

import (
	"strings"
	"testing"
)

func TestManifestValidatesAncestorArtifactBindings(t *testing.T) {
	for _, test := range []struct {
		name, from string
		unordered  bool
		wantErr    bool
	}{
		{name: "ancestor", from: "a.report"},
		{name: "self", from: "c.report", wantErr: true},
		{name: "missing output", from: "a.missing", wantErr: true},
		{name: "missing producer", from: "missing.report", wantErr: true},
		{name: "unordered", from: "a.report", unordered: true, wantErr: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			manifest := validManifest()
			base := manifest.Spec.Flow.WorkNodes[0]
			manifest.Spec.Flow.WorkNodes = nil
			for i, id := range []string{"a", "b", "c"} {
				node := base
				node.ID = id
				node.Inputs = nil
				node.Outputs = []StageOutput{{Name: "report", Type: "document", Required: true}}
				if i > 0 {
					node.DependsOn = []string{[]string{"a", "b"}[i-1]}
				}
				if id == "c" {
					node.Inputs = map[string]InputBinding{"report": {From: test.from}}
					if test.unordered {
						node.DependsOn = nil
					}
				}
				manifest.Spec.Flow.WorkNodes = append(manifest.Spec.Flow.WorkNodes, node)
			}
			_, _, err := Encode(manifest)
			if (err != nil) != test.wantErr {
				t.Fatalf("Encode error = %v, want error %v", err, test.wantErr)
			}
			if err != nil && !strings.Contains(err.Error(), "input") {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}
