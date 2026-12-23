package capabilityregistry

import (
	"strings"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

func TestSaveCurrentPreservesPublishedLatestAndUsesPreviewTag(t *testing.T) {
	r := newTestRegistry(t)
	p := identity.Principal{SubjectID: "author", WorkspaceIDs: []string{"engineering"}}
	req := currentBoundaryRequest()
	req.PreferredVersion = "1.0.0"
	req.MarkPublished = true

	pub, err := r.SaveCurrent(t.Context(), p, req)
	if err != nil {
		t.Fatal(err)
	}
	if pub.Tags["latest"] != "1.0.0" || pub.Tags["published"] != "1.0.0" || pub.Tags["preview"] != "" {
		t.Fatalf("published tags = %#v", pub.Tags)
	}

	req.Revision++
	req.MarkPublished = false
	req.Files = []skillbundle.File{{Path: "SKILL.md", Mode: 0o644, Content: []byte("---\nname: review\ndescription: Review changes v2\n---\n\n# Review v2\n")}}
	saved, err := r.SaveCurrent(t.Context(), p, req)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Tags["latest"] != "1.0.0" || !strings.HasPrefix(saved.Tags["preview"], "0.0.0-saved.") {
		t.Fatalf("after draft edit tags = %#v, want latest=1.0.0 and preview=0.0.0-saved.*", saved.Tags)
	}

	req.Revision++
	req.PreferredVersion = "1.0.1"
	req.MarkPublished = true
	repub, err := r.SaveCurrent(t.Context(), p, req)
	if err != nil {
		t.Fatal(err)
	}
	if repub.Tags["latest"] != "1.0.1" || repub.Tags["published"] != "1.0.1" || repub.Tags["preview"] != "" {
		t.Fatalf("republished tags = %#v", repub.Tags)
	}
}
