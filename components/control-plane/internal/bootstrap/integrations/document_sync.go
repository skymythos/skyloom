package integrations

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	projectknowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/project"
	httpresponse "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	"github.com/google/uuid"
)

type DocumentRootValidator interface {
	ValidateRoot(context.Context, documentsync.SourceRoot, string) error
}

type DocumentSyncHTTP struct {
	Retired     bool
	Repository  documentsync.Repository
	Coordinator *documentsync.Coordinator
	Validator   DocumentRootValidator
	Projects    projectknowledge.Service
}

type documentSyncRootBody struct {
	WorkspaceID         string `json:"workspaceId"`
	ConnectionID        string `json:"connectionId"`
	Provider            string `json:"provider"`
	ProjectID           string `json:"projectId"`
	ExternalRootID      string `json:"externalRootId"`
	PollIntervalSeconds int64  `json:"pollIntervalSeconds"`
}

func (handler DocumentSyncHTTP) Roots(writer http.ResponseWriter, request *http.Request) {
	principal, ok := iam.PrincipalFromContext(request.Context())
	if request.Method == http.MethodPost {
		handler.postRoot(writer, request, principal)
		return
	}
	workspaceID := strings.TrimSpace(request.URL.Query().Get("workspaceId"))
	if !ok || !principal.CanAccessWorkspace(workspaceID) {
		writeDocumentSyncError(writer, request, documentsync.ErrAuthorization)
		return
	}
	if request.Method == http.MethodGet {
		handler.listRoots(writer, request, principal.SubjectID, workspaceID)
		return
	}
	writeDocumentSyncError(writer, request, documentsync.ErrInvalid)
}

func (handler DocumentSyncHTTP) postRoot(writer http.ResponseWriter, request *http.Request, principal iam.Principal) {
	if handler.Retired {
		writeRetiredDocumentSync(writer, request)
		return
	}
	var body documentSyncRootBody
	if err := decodeDocumentSyncJSON(writer, request, &body); err != nil {
		writeDocumentSyncError(writer, request, documentsync.ErrInvalid)
		return
	}
	handler.createRoot(writer, request, principal, body)
}

func (handler DocumentSyncHTTP) listRoots(writer http.ResponseWriter, request *http.Request, subjectID, workspaceID string) {
	roots, err := handler.Repository.ListRoots(request.Context())
	if err != nil {
		http.Error(writer, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	filtered := []documentsync.SourceRoot{}
	for _, root := range roots {
		if root.WorkspaceID == workspaceID && handler.Validator.ValidateRoot(request.Context(), root, subjectID) == nil {
			root.Task = nil
			filtered = append(filtered, root)
		}
	}
	httpresponse.OK(writer, request, filtered)
}

func (handler DocumentSyncHTTP) createRoot(writer http.ResponseWriter, request *http.Request, principal iam.Principal, body documentSyncRootBody) {
	workspaceID := strings.TrimSpace(body.WorkspaceID)
	if principal.SubjectID == "" || !principal.CanManageWorkspace(workspaceID) {
		writeDocumentSyncError(writer, request, documentsync.ErrAuthorization)
		return
	}
	if body.PollIntervalSeconds < 60 {
		writeDocumentSyncError(writer, request, documentsync.ErrInvalid)
		return
	}
	project, err := handler.Projects.Get(request.Context(), principal, strings.TrimSpace(body.ProjectID))
	if err != nil || project.WorkspaceID != workspaceID {
		writeDocumentSyncError(writer, request, documentsync.ErrAuthorization)
		return
	}
	root := documentsync.SourceRoot{ID: "document-root-" + uuid.NewString(), ConnectionID: strings.TrimSpace(body.ConnectionID), Provider: strings.ToLower(strings.TrimSpace(body.Provider)), WorkspaceID: workspaceID, ProjectID: strings.TrimSpace(body.ProjectID), ExternalRootID: strings.TrimSpace(body.ExternalRootID), PollInterval: time.Duration(body.PollIntervalSeconds) * time.Second, Status: documentsync.RootActive}
	if err := root.Validate(); err != nil {
		writeDocumentSyncError(writer, request, documentsync.ErrInvalid)
		return
	}
	if err := handler.Validator.ValidateRoot(request.Context(), root, principal.SubjectID); err != nil {
		writeDocumentSyncError(writer, request, err)
		return
	}
	saved, err := handler.Repository.SaveRoot(request.Context(), root, 0)
	if err != nil {
		writeDocumentSyncError(writer, request, err)
		return
	}
	httpresponse.Created(writer, request, saved)
}

func (handler DocumentSyncHTTP) SyncNow(writer http.ResponseWriter, request *http.Request) {
	if handler.Retired {
		writeRetiredDocumentSync(writer, request)
		return
	}
	var body struct {
		WorkspaceID string `json:"workspaceId"`
		RootID      string `json:"rootId"`
	}
	if err := decodeDocumentSyncJSON(writer, request, &body); err != nil {
		writeDocumentSyncError(writer, request, documentsync.ErrInvalid)
		return
	}
	principal, root, ok := handler.authorizedRoot(writer, request, body.WorkspaceID, body.RootID)
	_ = principal
	if !ok {
		return
	}
	run, err := handler.Coordinator.SyncRoot(request.Context(), root.ID)
	if err != nil && run.ID == "" {
		writeDocumentSyncError(writer, request, err)
		return
	}
	if err != nil {
		httpresponse.Failure(writer, request, httpresponse.Fault{Status: http.StatusBadGateway, Code: "lark_document_sync_failed", Info: http.StatusText(http.StatusBadGateway), Data: run})
		return
	}
	httpresponse.OK(writer, request, run)
}

type documentSyncPauseBody struct {
	WorkspaceID      string `json:"workspaceId"`
	RootID           string `json:"rootId"`
	Paused           bool   `json:"paused"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

func (handler DocumentSyncHTTP) Pause(writer http.ResponseWriter, request *http.Request) {
	if handler.Retired {
		writeRetiredDocumentSync(writer, request)
		return
	}
	var body documentSyncPauseBody
	if err := decodeDocumentSyncJSON(writer, request, &body); err != nil || body.ExpectedRevision == 0 {
		writeDocumentSyncError(writer, request, documentsync.ErrInvalid)
		return
	}
	_, root, ok := handler.authorizedRoot(writer, request, body.WorkspaceID, body.RootID)
	if !ok {
		return
	}
	root.Paused = body.Paused
	saved, err := handler.Repository.SaveRoot(request.Context(), root, body.ExpectedRevision)
	if err != nil {
		writeDocumentSyncError(writer, request, err)
		return
	}
	httpresponse.OK(writer, request, saved)
}

func (handler DocumentSyncHTTP) authorizedRoot(writer http.ResponseWriter, request *http.Request, requestedWorkspaceID, requestedRootID string) (iam.Principal, documentsync.SourceRoot, bool) {
	principal, ok := iam.PrincipalFromContext(request.Context())
	workspaceID := strings.TrimSpace(requestedWorkspaceID)
	if !ok || !principal.CanManageWorkspace(workspaceID) {
		writeDocumentSyncError(writer, request, documentsync.ErrAuthorization)
		return iam.Principal{}, documentsync.SourceRoot{}, false
	}
	root, err := handler.Repository.GetRoot(request.Context(), strings.TrimSpace(requestedRootID))
	if err != nil || root.WorkspaceID != workspaceID {
		writeDocumentSyncError(writer, request, documentsync.ErrNotFound)
		return iam.Principal{}, documentsync.SourceRoot{}, false
	}
	if err = handler.Validator.ValidateRoot(request.Context(), root, principal.SubjectID); err != nil {
		writeDocumentSyncError(writer, request, err)
		return iam.Principal{}, documentsync.SourceRoot{}, false
	}
	return principal, root, true
}

func writeDocumentSyncError(writer http.ResponseWriter, request *http.Request, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, documentsync.ErrInvalid):
		status = http.StatusBadRequest
	case errors.Is(err, documentsync.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, documentsync.ErrAuthorization):
		status = http.StatusForbidden
	case errors.Is(err, documentsync.ErrRevision), errors.Is(err, documentsync.ErrLeaseHeld):
		status = http.StatusConflict
	}
	httpresponse.Failure(writer, request, httpresponse.Fault{Status: status, Code: "lark_document_sync_failed", Info: http.StatusText(status)})
}

func writeRetiredDocumentSync(w http.ResponseWriter, r *http.Request) {
	httpresponse.Failure(w, r, httpresponse.Fault{Status: http.StatusGone, Code: "knowledge_sync.legacy_endpoint", Info: "请通过知识库中的同步任务配置来源、目标和运行策略。"})
}

func decodeDocumentSyncJSON(w http.ResponseWriter, r *http.Request, target any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}
