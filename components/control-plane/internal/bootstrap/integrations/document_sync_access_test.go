package integrations

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	projectknowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/project"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgesynctest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/projecttest"
)

type legacyDocumentValidator struct{}

func (legacyDocumentValidator) ValidateRoot(context.Context, documentsync.SourceRoot, string) error {
	return nil
}

type legacyDocumentProvider struct{}

func (legacyDocumentProvider) ListDocuments(context.Context, documentsync.ListRequest) (documentsync.ProviderPage, error) {
	return documentsync.ProviderPage{Complete: true}, nil
}
func (legacyDocumentProvider) FetchDocument(context.Context, documentsync.FetchRequest) (documentsync.ProviderContent, error) {
	return documentsync.ProviderContent{}, nil
}

type legacyDocumentImporter struct{}

func (legacyDocumentImporter) Import(context.Context, documentsync.ImportRequest) (documentsync.ImportResult, error) {
	return documentsync.ImportResult{}, nil
}
func (legacyDocumentImporter) Archive(context.Context, documentsync.ArchiveRequest) error { return nil }

func legacyDocumentPrincipal(role iam.WorkspaceRole) iam.Principal {
	return iam.Principal{SubjectID: "owner", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}, Memberships: []iam.Membership{{UserID: "owner", WorkspaceID: "ws", Role: role}}}
}

func legacyDocumentFixture(t *testing.T) (DocumentSyncHTTP, documentsync.SourceRoot) {
	t.Helper()
	repository := knowledgesynctest.NewMemoryRepository()
	root, err := repository.SaveRoot(t.Context(), documentsync.SourceRoot{ID: "legacy", ConnectionID: "connection", Provider: "lark", WorkspaceID: "ws", ProjectID: "project", ExternalRootID: "drive:folder", PollInterval: time.Minute}, 0)
	if err != nil {
		t.Fatal(err)
	}
	projectsRepository := projecttest.NewMemoryRepository()
	if err = projectsRepository.Create(t.Context(), projectknowledge.Project{ID: "project", WorkspaceID: "ws", Name: "Project"}); err != nil {
		t.Fatal(err)
	}
	projects, err := projectknowledge.New(projectsRepository)
	if err != nil {
		t.Fatal(err)
	}
	coordinator, err := documentsync.NewCoordinator(repository, legacyDocumentProvider{}, legacyDocumentImporter{}, documentsync.CoordinatorOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return DocumentSyncHTTP{Repository: repository, Coordinator: coordinator, Validator: legacyDocumentValidator{}, Projects: projects}, root
}

func TestLegacyDocumentSyncMutationsRequireWorkspaceAdmin(t *testing.T) {
	t.Parallel()
	for _, role := range []iam.WorkspaceRole{iam.WorkspaceMember, iam.WorkspaceAdmin} {
		for _, operation := range []string{"create", "pause", "sync"} {
			t.Run(string(role)+"/"+operation, func(t *testing.T) {
				handler, root := legacyDocumentFixture(t)
				body := fmt.Sprintf(`{"workspaceId":"ws","rootId":"%s","paused":true,"expectedRevision":%d}`, root.ID, root.Revision)
				action := handler.Pause
				if operation == "sync" {
					body = `{"workspaceId":"ws","rootId":"legacy"}`
					action = handler.SyncNow
				}
				if operation == "create" {
					body = `{"workspaceId":"ws","connectionId":"connection","provider":"lark","projectId":"project","externalRootId":"drive:other","pollIntervalSeconds":60}`
					action = handler.Roots
				}
				request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
				request = request.WithContext(iam.WithPrincipal(request.Context(), legacyDocumentPrincipal(role)))
				writer := httptest.NewRecorder()
				action(writer, request)
				expected := http.StatusForbidden
				if role == iam.WorkspaceAdmin {
					expected = http.StatusOK
					if operation == "create" {
						expected = http.StatusCreated
					}
				}
				if writer.Code != expected {
					t.Fatalf("status=%d want=%d body=%s", writer.Code, expected, writer.Body.String())
				}
				if role != iam.WorkspaceMember {
					return
				}
				current, _ := handler.Repository.GetRoot(t.Context(), root.ID)
				if current.Paused || current.Revision != root.Revision {
					t.Fatal("member changed synchronization state")
				}
			})
		}
	}
}

func TestLegacyDocumentSyncListStillAllowsMember(t *testing.T) {
	t.Parallel()
	handler, _ := legacyDocumentFixture(t)
	request := httptest.NewRequest(http.MethodGet, "/?workspaceId=ws", nil)
	request = request.WithContext(iam.WithPrincipal(request.Context(), legacyDocumentPrincipal(iam.WorkspaceMember)))
	writer := httptest.NewRecorder()
	handler.Roots(writer, request)
	if writer.Code != http.StatusOK || !strings.Contains(writer.Body.String(), `"legacy"`) {
		t.Fatalf("member read=%d %s", writer.Code, writer.Body.String())
	}
}
