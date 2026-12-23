package knowledge_test

import (
	"errors"
	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	knowledgetest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgetest"
	"testing"
)

func TestKnowledgeUploadContentValidationFailsClosed(t *testing.T) {
	tests := []struct {
		name, fileName, contentType string
		content                     []byte
		want                        bool
	}{
		{name: "markdown", fileName: "guide.md", contentType: "text/markdown", content: []byte("# guide"), want: true},
		{name: "nul text", fileName: "guide.txt", contentType: "text/plain", content: []byte{'a', 0, 'b'}},
		{name: "pdf", fileName: "guide.pdf", contentType: "application/pdf", content: []byte("%PDF-1.7\n"), want: true},
		{name: "fake pdf", fileName: "guide.pdf", contentType: "application/pdf", content: []byte("not-pdf")},
		{name: "png", fileName: "diagram.png", contentType: "image/png", content: []byte("\x89PNG\r\n\x1a\n"), want: true},
		{name: "mp3 disguised as png", fileName: "diagram.png", contentType: "image/png", content: []byte("ID3\x04\x00\x00")},
		{name: "svg", fileName: "diagram.svg", contentType: "image/svg+xml", content: []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), want: true},
		{name: "html disguised as svg", fileName: "diagram.svg", contentType: "image/svg+xml", content: []byte(`<html/>`)},
		{name: "drawio rejected", fileName: "diagram.drawio", contentType: "application/vnd.jgraph.mxfile", content: []byte(`<mxfile><diagram/></mxfile>`)},
		{name: "excalidraw rejected", fileName: "diagram.excalidraw", contentType: "application/vnd.excalidraw+json", content: []byte(`{"type":"excalidraw","elements":[]}`)},
		{name: "audio rejected", fileName: "recording.mp3", contentType: "audio/mpeg", content: []byte("ID3")},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			contentType, allowed := knowledge.NormalizeKnowledgeUploadType(test.fileName, test.contentType)
			got := allowed && knowledge.ValidateKnowledgeUploadContent(test.fileName, contentType, test.content)
			if got != test.want {
				t.Fatalf("validation=%t, want %t (normalized=%q allowed=%t)", got, test.want, contentType, allowed)
			}
		})
	}
}

func TestAttachmentPublishMakesImmutableSourceVisibleToGrantedViewer(t *testing.T) {
	repository := knowledgetest.NewMemoryRepository()
	backend := newDocumentWorkspaceTestBackend()
	service, err := knowledge.New(knowledge.Config{Repository: repository, Backend: backend, Cipher: testCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	system := knowledge.Principal{SubjectID: "system", SystemAdmin: true}
	owner := knowledge.Principal{SubjectID: "owner", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-a"}, WorkspaceAdminIDs: []string{"workspace-a"}, WorkspaceOrganizations: map[string]string{"workspace-a": "org-a", "workspace-b": "org-a"}}
	viewer := knowledge.Principal{SubjectID: "viewer", OrganizationIDs: []string{"org-a"}, WorkspaceIDs: []string{"workspace-b"}, WorkspaceOrganizations: map[string]string{"workspace-b": "org-a"}}
	if _, err = service.ConfigureOrganizationRuntime(t.Context(), system, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: "org-a", BaseURL: "https://lightrag.invalid", APIKey: "runtime"}); err != nil {
		t.Fatal(err)
	}
	base, err := service.CreateKnowledgeBase(t.Context(), owner, knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: "workspace-a", Scope: knowledge.KnowledgeScopeWorkspace, Name: "Design"})
	if err != nil {
		t.Fatal(err)
	}
	assetBody := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><rect width="1" height="1"/></svg>`)
	uploaded, err := service.UploadDocument(t.Context(), owner, knowledge.UploadDocumentInput{KnowledgeBaseID: base.ID, FileName: "diagram.svg", ContentType: "image/svg+xml", Content: assetBody})
	if err != nil {
		t.Fatal(err)
	}
	documents, err := service.ListWorkspaceDocuments(t.Context(), owner, base.ID)
	if err != nil || len(documents) != 1 || documents[0].SourceKind != knowledge.DocumentSourceUpload {
		t.Fatalf("uploaded source projection=%#v err=%v", documents, err)
	}
	if _, err = service.GetAssetContent(t.Context(), owner, base.ID, uploaded.ID, ""); err != nil {
		t.Fatalf("owner cannot read draft attachment: %v", err)
	}
	grant, err := service.SaveGrant(t.Context(), owner, knowledge.SaveGrantRequest{KnowledgeBaseID: base.ID, GranteeType: knowledge.GranteeWorkspace, WorkspaceID: "workspace-b"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.GetAssetContent(t.Context(), viewer, base.ID, uploaded.ID, ""); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("viewer read unpublished attachment: %v", err)
	}
	revision, err := service.PublishWorkspaceDocument(t.Context(), owner, knowledge.PublishDocumentInput{KnowledgeBaseID: base.ID, DocumentID: uploaded.ID, ExpectedDraftRevision: 1})
	if err != nil || revision.Status != "ready" || revision.BackendBuildID != "" {
		t.Fatalf("attachment publish=%#v err=%v", revision, err)
	}
	viewerDetail, err := service.GetWorkspaceDocument(t.Context(), viewer, base.ID, uploaded.ID)
	if err != nil || viewerDetail.CanDownloadRawFile {
		t.Fatalf("viewer without raw grant projection=%#v err=%v", viewerDetail, err)
	}
	if _, err = service.GetAssetContent(t.Context(), viewer, base.ID, uploaded.ID, ""); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("viewer with rawFileDownload=false downloaded asset: %v", err)
	}
	if err = service.RevokeGrant(t.Context(), owner, base.ID, grant.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = service.SaveGrant(t.Context(), owner, knowledge.SaveGrantRequest{KnowledgeBaseID: base.ID, GranteeType: knowledge.GranteeWorkspace, WorkspaceID: "workspace-b", RawFileDownload: true}); err != nil {
		t.Fatal(err)
	}
	asset, err := service.GetAssetContent(t.Context(), viewer, base.ID, uploaded.ID, "")
	if err != nil || string(asset.Content) != string(assetBody) {
		t.Fatalf("published attachment=%#v err=%v", asset, err)
	}
	viewerDetail, err = service.GetWorkspaceDocument(t.Context(), viewer, base.ID, uploaded.ID)
	if err != nil || !viewerDetail.CanDownloadRawFile {
		t.Fatalf("viewer with raw grant projection=%#v err=%v", viewerDetail, err)
	}
	revisionDetail, err := service.GetDocumentRevision(t.Context(), viewer, base.ID, uploaded.ID, revision.ID)
	if err != nil || revisionDetail.Content != "" {
		t.Fatalf("binary revision must not enter JSON content: %#v err=%v", revisionDetail, err)
	}
	restored, err := service.RestoreDocumentRevision(t.Context(), owner, knowledge.RestoreDocumentInput{KnowledgeBaseID: base.ID, DocumentID: uploaded.ID, RevisionID: revision.ID, ExpectedDraftRevision: 1})
	if err != nil || restored.DraftRevision != 2 {
		t.Fatalf("restore attachment=%#v err=%v", restored, err)
	}
}
