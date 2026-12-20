package knowledgesync

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgesynctest"
)

type SyncHTTPIdentity struct{ principal iam.Principal }

func (identity SyncHTTPIdentity) ResolveActivePrincipal(context.Context, string) (iam.Principal, error) {
	return identity.principal, nil
}

func (identity SyncHTTPIdentity) ListWorkspaces(context.Context, iam.Principal) ([]iam.Workspace, error) {
	return []iam.Workspace{{ID: "ws", OrganizationID: "org", Name: "Workspace", Status: "active"}}, nil
}

func SyncHTTPMemberService(t *testing.T) *SyncService {
	t.Helper()
	repository := knowledgesynctest.NewMemoryRepository()
	root := documentsync.SourceRoot{ID: "task", ConnectionID: "api:task", Provider: "api", WorkspaceID: "ws", ExternalRootID: "task", PollInterval: time.Hour, Task: &documentsync.TaskConfig{Name: "Business", SourceType: "api", ConnectorID: "api", OwnerUserID: "owner", KnowledgeBaseID: "kb-1", APISourceName: "Business", Frequency: "push"}}
	if _, err := repository.SaveRoot(t.Context(), root, 0); err != nil {
		t.Fatal(err)
	}
	principal := iam.Principal{SubjectID: "member", Memberships: []iam.Membership{{WorkspaceID: "ws", OrganizationID: "org", Role: iam.WorkspaceMember}}}
	return &SyncService{repository: repository, identities: SyncHTTPIdentity{principal: principal}}
}

func TestKnowledgeSyncHTTPRechecksCurrentMemberBeforeEveryCommand(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	RegisterSyncRoutes(mux, SyncHTTP{Service: SyncHTTPMemberService(t)}, func(next http.Handler) http.Handler { return next })
	for _, test := range []struct{ operation, body string }{
		{"save", `{"workspaceId":"ws","name":"Business","sourceType":"api","connectorId":"api","knowledgeBaseId":"kb-1","folderPath":"","selection":{"include":[],"exclude":[]},"frequency":"push","apiSourceName":"Business","expectedRevision":0}`},
		{"control", `{"workspaceId":"ws","taskId":"task","expectedRevision":1,"action":"pause"}`},
		{"delete", `{"workspaceId":"ws","taskId":"task","expectedRevision":1}`},
		{"run", `{"workspaceId":"ws","taskId":"task","expectedRevision":1}`},
		{"import", `{"workspaceId":"ws","taskId":"task","externalDocumentId":"doc","title":"Title","content":"Content"}`},
		{"capability-save", `{"workspaceId":"ws","connectorId":"enterprise-feishu","documentSyncEnabled":false,"expectedRevision":0}`},
		{"resolve", `{"workspaceId":"ws","connectorId":"enterprise-feishu","authorizationId":"other","url":"https://example.feishu.cn/wiki/node"}`},
	} {
		t.Run(test.operation, func(t *testing.T) {
			request := knowledgeSyncTestRequest(http.MethodPost, "/api/v1/knowledge-sync/"+test.operation, test.body)
			stale := iam.Principal{SubjectID: "member", PlatformRole: iam.PlatformRoleAdmin}
			request = request.WithContext(iam.WithPrincipal(request.Context(), stale))
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, request)
			requireKnowledgeSyncFault(t, response, http.StatusForbidden, "forbidden")
		})
	}
}

func TestKnowledgeSyncHTTPRunResultsUseArraysForEmptyItems(t *testing.T) {
	t.Parallel()
	for _, result := range []any{documentsync.SyncRun{ID: "empty"}, []documentsync.SyncRun{{ID: "empty"}}} {
		response := httptest.NewRecorder()
		writeKnowledgeSyncResult(response, httptest.NewRequest(http.MethodGet, "/", nil), result, nil)
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"items":[]`) {
			t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
		}
	}
}

func TestKnowledgeSyncHTTPRejectsContextWithoutAnIdentifiedSubject(t *testing.T) {
	t.Parallel()
	request := httptest.NewRequest(http.MethodGet, "/?workspaceId=ws", nil)
	request = request.WithContext(iam.WithPrincipal(request.Context(), iam.Principal{}))
	response := httptest.NewRecorder()
	SyncHTTP{Service: &SyncService{}}.List(response, request)
	requireKnowledgeSyncFault(t, response, http.StatusUnauthorized, "unauthenticated")
}
