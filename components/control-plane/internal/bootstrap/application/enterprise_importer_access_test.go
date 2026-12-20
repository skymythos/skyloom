package application

import (
	"context"
	"errors"
	"strings"
	"testing"

	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	projectknowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/project"
	knowledgetest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgetest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/projecttest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/enterprisebridge"
)

type legacyConnectorIdentity struct {
	principal iam.Principal
	err       error
	calls     int
}

func (i *legacyConnectorIdentity) ResolveActivePrincipal(context.Context, string) (iam.Principal, error) {
	i.calls++
	return i.principal, i.err
}

type legacyConnectorBackend struct {
	knowledge.Backend
	creates, deletes int
}

func (b *legacyConnectorBackend) CreateManualDocument(context.Context, knowledge.BackendTarget, string, knowledge.CreateManualDocumentRequest) (knowledge.BackendDocument, error) {
	b.creates++
	return knowledge.BackendDocument{ID: "source-document"}, nil
}
func (b *legacyConnectorBackend) DeleteCurrentDocument(context.Context, knowledge.BackendTarget, string) error {
	b.deletes++
	return nil
}

type legacyConnectorCipher struct{}

func (legacyConnectorCipher) Version() string { return "fixture" }
func (legacyConnectorCipher) Wrap(context.Context, []byte, []byte) (string, error) {
	return "fixture-ciphertext", nil
}
func (legacyConnectorCipher) Unwrap(context.Context, string, string, []byte) ([]byte, error) {
	return []byte("fixture-runtime-key"), nil
}

func legacyConnectorImporterFixture(t *testing.T) (enterprisebridge.KnowledgeImporter, *legacyConnectorIdentity, *legacyConnectorBackend, *knowledgetest.MemoryRepository) {
	t.Helper()
	projectsRepository := projecttest.NewMemoryRepository()
	if err := projectsRepository.Create(t.Context(), projectknowledge.Project{ID: "project", WorkspaceID: "ws", Name: "Project"}); err != nil {
		t.Fatal(err)
	}
	projects, err := projectknowledge.New(projectsRepository)
	if err != nil {
		t.Fatal(err)
	}
	repository := knowledgetest.NewMemoryRepository()
	_, err = repository.SaveOrganizationRuntime(t.Context(), knowledge.OrganizationRuntimeBinding{OrganizationID: "default", BaseURL: "https://backend.fixture.invalid"}, knowledge.RuntimeCredential{APIKey: knowledge.SecretEnvelope{Ciphertext: "fixture-ciphertext", KeyVersion: "fixture"}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	err = repository.CreateKnowledgeBase(t.Context(), knowledge.KnowledgeBase{ID: "kb", OrganizationID: "default", OwnerWorkspaceID: "ws", Scope: knowledge.KnowledgeScopeWorkspace, ProjectID: "project", DraftBackendKBID: "namespace", Name: "Existing project knowledge", Status: knowledge.KnowledgeBaseActive})
	if err != nil {
		t.Fatal(err)
	}
	backend := &legacyConnectorBackend{}
	service, err := knowledge.New(knowledge.Config{Repository: repository, Backend: backend, Cipher: legacyConnectorCipher{}})
	if err != nil {
		t.Fatal(err)
	}
	identities := &legacyConnectorIdentity{principal: legacyDocumentPrincipal(iam.WorkspaceAdmin)}
	return enterprisebridge.KnowledgeImporter{Projects: projects, Knowledge: service, Identities: identities}, identities, backend, repository
}

func TestLegacyConnectorImporterResolvesCurrentOwnerAndPreservesContentAfterDemotion(t *testing.T) {
	t.Parallel()
	importer, identities, backend, repository := legacyConnectorImporterFixture(t)
	input := enterpriseconnector.ImportExternalDocumentRequest{WorkspaceID: "ws", ProjectID: "project", ActorID: "owner", IsWorkspaceAdmin: true, Source: enterpriseconnector.ExternalDocumentRef{Provider: "lark", ExternalDocumentID: "document"}, Title: "Title", Markdown: "# Original", SHA256: strings.Repeat("a", 64)}
	created, err := importer.ImportExternalDocument(t.Context(), input)
	if err != nil || created.PageID != "source-document" || backend.creates != 1 {
		t.Fatalf("admin import=%#v %v", created, err)
	}
	identities.principal = legacyDocumentPrincipal(iam.WorkspaceMember)
	input.Markdown, input.SHA256 = "# Unauthorized overwrite", strings.Repeat("b", 64)
	if _, err = importer.ImportExternalDocument(t.Context(), input); !errors.Is(err, projectknowledge.ErrForbidden) {
		t.Fatalf("demoted owner import=%v", err)
	}
	archive := enterpriseconnector.ArchiveExternalDocumentRequest{WorkspaceID: "ws", ProjectID: "project", ActorID: "owner", Provider: "lark", ExternalDocumentID: "document"}
	if err = importer.ArchiveExternalDocument(t.Context(), archive); !errors.Is(err, projectknowledge.ErrForbidden) {
		t.Fatalf("demoted owner archive=%v", err)
	}
	stored, err := repository.GetExternalDocument(t.Context(), "ws", "project", "lark", "document")
	if err != nil || stored.ContentSHA256 != strings.Repeat("a", 64) || backend.creates != 1 || backend.deletes != 0 {
		t.Fatalf("old knowledge changed=%#v creates=%d deletes=%d err=%v", stored, backend.creates, backend.deletes, err)
	}
	identities.principal = legacyDocumentPrincipal(iam.WorkspaceAdmin)
	if err = importer.ArchiveExternalDocument(t.Context(), archive); err != nil || backend.deletes != 1 {
		t.Fatalf("admin archive=%v deletes=%d", err, backend.deletes)
	}
	if identities.calls != 4 {
		t.Fatalf("principal cached instead of resolved each time: %d", identities.calls)
	}
}

func TestLegacyConnectorImporterRejectsForgedAdminAndMissingIdentity(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name          string
		principal     iam.Principal
		resolverError error
		adminFlag     bool
	}{
		{"caller missing admin flag", legacyDocumentPrincipal(iam.WorkspaceAdmin), nil, false},
		{"member forges admin flag", legacyDocumentPrincipal(iam.WorkspaceMember), nil, true},
		{"inactive owner", iam.Principal{}, iam.ErrAuthenticationFailed, true},
		{"different subject", iam.Principal{SubjectID: "other", PlatformRole: iam.PlatformRoleAdmin}, nil, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			importer := enterprisebridge.KnowledgeImporter{Identities: &legacyConnectorIdentity{principal: test.principal, err: test.resolverError}}
			_, err := importer.ImportExternalDocument(t.Context(), enterpriseconnector.ImportExternalDocumentRequest{WorkspaceID: "ws", ActorID: "owner", IsWorkspaceAdmin: test.adminFlag})
			if !errors.Is(err, projectknowledge.ErrForbidden) {
				t.Fatalf("forged principal accepted: %v", err)
			}
		})
	}
	if _, err := (enterprisebridge.KnowledgeImporter{}).ImportExternalDocument(t.Context(), enterpriseconnector.ImportExternalDocumentRequest{ActorID: "owner", WorkspaceID: "ws", IsWorkspaceAdmin: true}); !errors.Is(err, projectknowledge.ErrForbidden) {
		t.Fatalf("missing resolver=%v", err)
	}
}
