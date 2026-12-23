package knowledgesync

import (
	"context"
	"errors"
	"testing"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type knowledgeSyncCatalogMetadataGit struct {
	knowledgeSyncGit
	resolutions int
}

func (g *knowledgeSyncCatalogMetadataGit) ResolveReadOnlySync(context.Context, gitconnector.ReadOnlySyncRequest) (gitconnector.ResolvedSyncCredential, error) {
	g.resolutions++
	return gitconnector.ResolvedSyncCredential{}, errors.New("catalog must not open a personal secret")
}

func TestKnowledgeSyncCatalogReadsConfigurationRevisionWithoutOpeningCredential(t *testing.T) {
	t.Parallel()
	f := newKnowledgeSyncApplicationFixture(t)
	f.connectors.configRevisions["github"] = 37
	git := &knowledgeSyncCatalogMetadataGit{knowledgeSyncGit: f.connectors}
	f.service.git = git
	for _, principal := range []iam.Principal{f.owner, f.platform} {
		catalog, err := f.service.Catalog(t.Context(), principal, knowledgeSyncApplicationWorkspace)
		if err != nil {
			t.Fatal(err)
		}
		source, err := findKnowledgeSyncSource(catalog.Sources, "git-github")
		if err != nil || source.ConnectorRevision != 37 {
			t.Fatalf("actor=%s source=%+v err=%v", principal.SubjectID, source, err)
		}
	}
	if git.resolutions != 0 {
		t.Fatalf("catalog opened the personal credential %d times", git.resolutions)
	}
}
