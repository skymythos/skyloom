package knowledgesync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
)

func knowledgeSyncTestRequest(method, target, body string) *http.Request {
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	principal := iam.Principal{SubjectID: "member", Memberships: []iam.Membership{{WorkspaceID: "ws", OrganizationID: "org", Role: iam.WorkspaceMember}}}
	return request.WithContext(iam.WithPrincipal(request.Context(), principal))
}

func requireKnowledgeSyncFault(t *testing.T, response *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	var envelope struct {
		Code string `json:"code"`
		Info string `json:"info"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("invalid envelope: %v body=%s", err, response.Body.String())
	}
	if response.Code != status || envelope.Code != "knowledge_sync."+code || envelope.Info != http.StatusText(status) {
		t.Fatalf("status=%d envelope=%+v, want %d knowledge_sync.%s", response.Code, envelope, status, code)
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("knowledge sync response must not be cached")
	}
}

func TestKnowledgeSyncGETRejectsUnknownDuplicateAndMalformedParameters(t *testing.T) {
	t.Parallel()
	handler := SyncHTTP{Service: &SyncService{}}
	for _, query := range []string{
		"workspaceId=ws&ownerUserId=another", "workspaceId=ws&workspaceId=other", "", "workspaceId=", "workspaceId=ws;taskId=x", "workspaceId=%zz",
	} {
		t.Run(query, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.List(response, knowledgeSyncTestRequest(http.MethodGet, "/api/v1/knowledge-sync/list?"+query, ""))
			requireKnowledgeSyncFault(t, response, http.StatusBadRequest, "invalid")
		})
	}
}

func TestKnowledgeSyncGETRequiresTaskAndSourceIdentifiers(t *testing.T) {
	t.Parallel()
	handler := SyncHTTP{Service: &SyncService{}}
	for name, serve := range map[string]http.HandlerFunc{"get": handler.Get, "runs": handler.Runs, "sources": handler.Sources} {
		t.Run(name, func(t *testing.T) {
			response := httptest.NewRecorder()
			serve(response, knowledgeSyncTestRequest(http.MethodGet, "/api/v1/knowledge-sync/"+name+"?workspaceId=ws", ""))
			requireKnowledgeSyncFault(t, response, http.StatusBadRequest, "invalid")
		})
	}
}

func TestKnowledgeSyncSourcesPreserveAllDeclaredQueryFields(t *testing.T) {
	t.Parallel()
	response := httptest.NewRecorder()
	request := knowledgeSyncTestRequest(http.MethodGet, "/?workspaceId=ws&connectorId=git-a&authorizationId=credential-a&repository=team%2Fbook&parentId=guides&cursor=next%2Bpage", "")
	principal, query, ok := decodeKnowledgeSyncGET(response, request, []string{"workspaceId", "connectorId"}, []string{"authorizationId", "repository", "parentId", "cursor"})
	if !ok || principal.SubjectID != "member" || query.String("repository") != "team/book" || query.String("cursor") != "next+page" || query.String("parentId") != "guides" || query.String("authorizationId") != "credential-a" {
		t.Fatalf("ok=%v principal=%+v query=%v body=%s", ok, principal, query, response.Body.String())
	}
}

func TestKnowledgeSyncPOSTRejectsInvalidJSONBeforeCallingService(t *testing.T) {
	t.Parallel()
	handler := SyncHTTP{Service: &SyncService{}}
	for _, body := range []string{
		`null`, `[]`, `{}`, `{"workspaceId":"ws","taskId":"task"}`, `{"workspaceId":"ws","taskId":"task","expectedRevision":null}`,
		`{"workspaceId":"ws","taskId":"task","expectedRevision":1,"ownerUserId":"another"}`,
		`{"workspaceId":"ws","taskId":"task","expectedRevision":1} {}`, `{"workspaceId":"ws","taskId":"task","expectedRevision":1`,
	} {
		t.Run(body, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.Run(response, knowledgeSyncTestRequest(http.MethodPost, "/api/v1/knowledge-sync/run", body))
			requireKnowledgeSyncFault(t, response, http.StatusBadRequest, "invalid")
		})
	}
	response := httptest.NewRecorder()
	handler.Run(response, knowledgeSyncTestRequest(http.MethodPost, "/api/v1/knowledge-sync/run?workspaceId=other", `{"workspaceId":"ws","taskId":"task","expectedRevision":1}`))
	requireKnowledgeSyncFault(t, response, http.StatusBadRequest, "invalid")
}

func TestKnowledgeSyncWritePreservesExplicitFalseAndZeroAndActualPrincipal(t *testing.T) {
	t.Parallel()
	response := httptest.NewRecorder()
	request := knowledgeSyncTestRequest(http.MethodPost, "/", `{"workspaceId":"ws","connectorId":"enterprise-feishu","documentSyncEnabled":false,"expectedRevision":0}`)
	called := false
	execute := func(ctx context.Context, principal iam.Principal, input knowledgeSyncCapabilityRequest) (map[string]bool, error) {
		called = true
		if ctx != request.Context() || principal.SubjectID != "member" || input.DocumentSyncEnabled || input.ExpectedRevision != 0 || input.ConnectorID != "enterprise-feishu" {
			t.Fatalf("wrong principal/input: %+v %+v", principal, input)
		}
		return map[string]bool{"saved": true}, nil
	}
	knowledgeSyncWrite(response, request, execute, knowledgeSyncJSONLimit, "workspaceId", "connectorId", "documentSyncEnabled", "expectedRevision")
	if !called || response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"saved":true`) {
		t.Fatalf("called=%v status=%d body=%s", called, response.Code, response.Body.String())
	}
}

func TestKnowledgeSyncImportUsesTenMiBTransportLimit(t *testing.T) {
	t.Parallel()
	handler := SyncHTTP{Service: &SyncService{}}
	body := `{"workspaceId":"ws","taskId":"task","externalDocumentId":"doc","title":"Title","content":"` + strings.Repeat("x", 10<<20) + `"}`
	response := httptest.NewRecorder()
	handler.Import(response, knowledgeSyncTestRequest(http.MethodPost, "/api/v1/knowledge-sync/import", body))
	requireKnowledgeSyncFault(t, response, http.StatusRequestEntityTooLarge, "payload_too_large")
}

func TestKnowledgeSyncWriteRequiresEveryMandatoryCapabilityField(t *testing.T) {
	t.Parallel()
	handler := SyncHTTP{Service: &SyncService{}}
	for _, body := range []string{
		`{"workspaceId":"ws","connectorId":"enterprise-feishu","expectedRevision":0}`,
		`{"workspaceId":"ws","connectorId":"enterprise-feishu","documentSyncEnabled":false}`,
	} {
		response := httptest.NewRecorder()
		handler.SetCapability(response, knowledgeSyncTestRequest(http.MethodPost, "/", body))
		requireKnowledgeSyncFault(t, response, http.StatusBadRequest, "invalid")
	}
}

func TestKnowledgeSyncHTTPErrorMappingDoesNotExposeUnderlyingDetails(t *testing.T) {
	t.Parallel()
	cases := []struct {
		err    error
		status int
		code   string
	}{
		{documentsync.ErrInvalid, 400, "invalid"}, {knowledge.ErrInvalid, 400, "invalid"},
		{documentsync.ErrNotFound, 404, "not_found"}, {knowledge.ErrNotFound, 404, "not_found"},
		{errKnowledgeSyncSourceUnavailable, 409, "source_unavailable"}, {documentsync.ErrLeaseHeld, 409, "busy"},
		{documentsync.ErrRevision, 409, "revision_conflict"}, {knowledge.ErrRevisionConflict, 409, "revision_conflict"}, {gitconnector.ErrRevisionConflict, 409, "revision_conflict"},
		{documentsync.ErrAuthorization, 403, "forbidden"}, {knowledge.ErrForbidden, 403, "forbidden"}, {gitconnector.ErrSecretUnavailable, 403, "forbidden"}, {enterpriseconnector.ErrAuthorization, 403, "forbidden"},
		{enterpriseconnector.ErrProviderUnavailable, 502, "source_unavailable"}, {gitconnector.ErrRemoteUnavailable, 502, "source_unavailable"},
		{errors.New("unexpected database password=private-secret"), 500, "internal"},
	}
	for _, test := range cases {
		t.Run(test.err.Error(), func(t *testing.T) {
			response := httptest.NewRecorder()
			writeKnowledgeSyncError(response, httptest.NewRequest(http.MethodGet, "/", nil), fmt.Errorf("token=private-secret: %w", test.err))
			requireKnowledgeSyncFault(t, response, test.status, test.code)
			if strings.Contains(response.Body.String(), "private-secret") || strings.Contains(response.Body.String(), "password") {
				t.Fatalf("sensitive error escaped boundary: %s", response.Body.String())
			}
		})
	}
}

func TestKnowledgeSyncPOSTRejectsUnsupportedContentType(t *testing.T) {
	t.Parallel()
	handler := SyncHTTP{Service: &SyncService{}}
	request := knowledgeSyncTestRequest(http.MethodPost, "/", `{"workspaceId":"ws","taskId":"task","expectedRevision":1}`)
	request.Header.Set("Content-Type", "text/plain")
	response := httptest.NewRecorder()
	handler.Run(response, request)
	requireKnowledgeSyncFault(t, response, http.StatusUnsupportedMediaType, "unsupported_content_type")
}
