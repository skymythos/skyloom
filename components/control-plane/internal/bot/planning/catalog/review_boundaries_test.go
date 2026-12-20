package flowcatalog

import (
	"errors"
	"testing"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
)

func TestReviewReferencedWorkNodeReleaseChecksExactIdentity(t *testing.T) {
	for _, test := range []struct {
		name        string
		version     string
		digest      string
		latest      string
		wantVersion string
		wantErr     error
	}{
		{name: "exact release", version: "1.0.0", digest: "saved-digest", latest: "0.9.0", wantVersion: "1.0.0"},
		{name: "explicit latest", version: "latest", latest: "1.0.0", wantVersion: "1.0.0"},
		{name: "implicit latest", latest: "1.0.0", wantVersion: "1.0.0"},
		{name: "fixed digest mismatch", version: "1.0.0", digest: "different-digest", latest: "0.9.0", wantErr: ErrReleaseDigestChanged},
		{name: "fixed version missing", version: "2.0.0", digest: "saved-digest", latest: "1.0.0", wantErr: ErrReleaseNotFound},
		{name: "explicit latest missing", version: "latest", wantErr: ErrReleaseNotFound},
		{name: "implicit latest missing", wantErr: ErrReleaseNotFound},
		{name: "latest points to missing release", version: "latest", latest: "2.0.0", wantErr: ErrReleaseNotFound},
	} {
		t.Run(test.name, func(t *testing.T) {
			definition := stageregistry.Definition{WorkspaceID: "review-origin", Name: "review-node", Tags: map[string]string{}, Releases: []stageregistry.Release{
				{Version: "0.9.0", Digest: "previous-digest", Spec: stageregistry.Spec{Title: "Previous"}},
				{Version: "1.0.0", Digest: "saved-digest", Spec: stageregistry.Spec{Title: "Saved"}},
			}}
			if test.latest != "" {
				definition.Tags["latest"] = test.latest
			}
			reference := flowspec.WorkNodeReference{WorkspaceID: definition.WorkspaceID, Name: definition.Name, Version: test.version, Digest: test.digest}
			selected, err := referencedWorkNodeRelease(definition, reference)
			if !errors.Is(err, test.wantErr) {
				t.Fatalf("reference error = %v, want %v", err, test.wantErr)
			}
			if test.wantErr != nil {
				if selected.Version != "" || selected.Digest != "" || selected.Spec.Title != "" {
					t.Fatalf("rejected reference returned executable content: %#v", selected)
				}
				return
			}
			if selected.Version != test.wantVersion || selected.Digest != "saved-digest" || selected.Spec.Title != "Saved" {
				t.Fatalf("reference resolved a different immutable release: %#v", selected)
			}
		})
	}
}
