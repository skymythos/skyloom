package knowledgesync

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	httpdecode "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	httpresponse "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type SyncHTTP struct {
	Service *SyncService
}

func (handler SyncHTTP) Catalog(writer http.ResponseWriter, request *http.Request) {
	principal, query, ok := decodeKnowledgeSyncGET(writer, request, []string{"workspaceId"}, nil)
	if !ok {
		return
	}
	result, err := handler.Service.Catalog(request.Context(), principal, query.String("workspaceId"))
	writeKnowledgeSyncResult(writer, request, result, err)
}

func (handler SyncHTTP) List(writer http.ResponseWriter, request *http.Request) {
	principal, query, ok := decodeKnowledgeSyncGET(writer, request, []string{"workspaceId"}, nil)
	if !ok {
		return
	}
	result, err := handler.Service.List(request.Context(), principal, query.String("workspaceId"))
	if result == nil {
		result = []knowledgeSyncTask{}
	}
	writeKnowledgeSyncResult(writer, request, result, err)
}

func (handler SyncHTTP) Get(writer http.ResponseWriter, request *http.Request) {
	principal, query, ok := decodeKnowledgeSyncGET(writer, request, []string{"workspaceId", "taskId"}, nil)
	if !ok {
		return
	}
	result, err := handler.Service.Get(request.Context(), principal, query.String("workspaceId"), query.String("taskId"))
	writeKnowledgeSyncResult(writer, request, result, err)
}

func (handler SyncHTTP) Runs(writer http.ResponseWriter, request *http.Request) {
	principal, query, ok := decodeKnowledgeSyncGET(writer, request, []string{"workspaceId", "taskId"}, nil)
	if !ok {
		return
	}
	result, err := handler.Service.Runs(request.Context(), principal, query.String("workspaceId"), query.String("taskId"))
	if result == nil {
		result = []documentsync.SyncRun{}
	}
	writeKnowledgeSyncResult(writer, request, result, err)
}

func (handler SyncHTTP) Sources(writer http.ResponseWriter, request *http.Request) {
	principal, query, ok := decodeKnowledgeSyncGET(writer, request, []string{"workspaceId", "connectorId"}, []string{"authorizationId", "repository", "parentId", "cursor"})
	if !ok {
		return
	}
	input := knowledgeSyncSourcesRequest{WorkspaceID: query.String("workspaceId"), ConnectorID: query.String("connectorId"), AuthorizationID: query.String("authorizationId"), Repository: query.String("repository"), ParentID: query.String("parentId"), Cursor: query.String("cursor")}
	result, err := handler.Service.Sources(request.Context(), principal, input)
	if result.Nodes == nil {
		result.Nodes = []enterpriseconnector.DocumentSourceNode{}
	}
	writeKnowledgeSyncResult(writer, request, result, err)
}

func (handler SyncHTTP) Resolve(writer http.ResponseWriter, request *http.Request) {
	knowledgeSyncWrite(writer, request, handler.Service.Resolve, knowledgeSyncJSONLimit, "workspaceId", "connectorId", "url")
}

func (handler SyncHTTP) Save(writer http.ResponseWriter, request *http.Request) {
	knowledgeSyncWrite(writer, request, handler.Service.Save, knowledgeSyncJSONLimit, "workspaceId", "name", "sourceType", "connectorId", "knowledgeBaseId", "folderPath", "selection", "frequency", "expectedRevision")
}

func (handler SyncHTTP) Control(writer http.ResponseWriter, request *http.Request) {
	knowledgeSyncWrite(writer, request, handler.Service.Control, knowledgeSyncJSONLimit, "workspaceId", "taskId", "expectedRevision", "action")
}

func (handler SyncHTTP) Delete(writer http.ResponseWriter, request *http.Request) {
	knowledgeSyncWrite(writer, request, handler.Service.Delete, knowledgeSyncJSONLimit, "workspaceId", "taskId", "expectedRevision")
}

func (handler SyncHTTP) Run(writer http.ResponseWriter, request *http.Request) {
	knowledgeSyncWrite(writer, request, handler.Service.Run, knowledgeSyncJSONLimit, "workspaceId", "taskId", "expectedRevision")
}

func (handler SyncHTTP) Import(writer http.ResponseWriter, request *http.Request) {
	knowledgeSyncWrite(writer, request, handler.Service.Import, 10<<20, "workspaceId", "taskId", "externalDocumentId", "title", "content")
}

func (handler SyncHTTP) SetCapability(writer http.ResponseWriter, request *http.Request) {
	knowledgeSyncWrite(writer, request, handler.Service.SetCapability, knowledgeSyncJSONLimit, "workspaceId", "connectorId", "documentSyncEnabled", "expectedRevision")
}

const knowledgeSyncJSONLimit = 1 << 20

func decodeKnowledgeSyncGET(writer http.ResponseWriter, request *http.Request, required, optional []string) (iam.Principal, httpdecode.Values, bool) {
	principal, ok := knowledgeSyncPrincipal(writer, request)
	if !ok {
		return principal, httpdecode.Values{}, false
	}
	if request.Method != http.MethodGet {
		writeKnowledgeSyncFault(writer, request, http.StatusMethodNotAllowed, "method_not_allowed")
		return principal, httpdecode.Values{}, false
	}
	fields := make([]httpdecode.Field, 0, len(required)+len(optional))
	for _, name := range required {
		fields = append(fields, httpdecode.Field{Name: name, Required: true})
	}
	for _, name := range optional {
		fields = append(fields, httpdecode.Field{Name: name})
	}
	query, err := httpdecode.Query(request, httpdecode.Spec{Fields: fields})
	if err != nil {
		writeKnowledgeSyncError(writer, request, documentsync.ErrInvalid)
		return principal, httpdecode.Values{}, false
	}
	return principal, query, true
}

func knowledgeSyncPrincipal(writer http.ResponseWriter, request *http.Request) (iam.Principal, bool) {
	principal, ok := iam.PrincipalFromContext(request.Context())
	if !ok || strings.TrimSpace(principal.SubjectID) == "" {
		writeKnowledgeSyncFault(writer, request, http.StatusUnauthorized, "unauthenticated")
		return iam.Principal{}, false
	}
	return principal, true
}

func knowledgeSyncWrite[Input, Output any](writer http.ResponseWriter, request *http.Request, execute func(context.Context, iam.Principal, Input) (Output, error), limit int64, required ...string) {
	principal, ok := knowledgeSyncPrincipal(writer, request)
	if !ok {
		return
	}
	if request.Method != http.MethodPost {
		writeKnowledgeSyncFault(writer, request, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	var input Input
	if request.URL.RawQuery != "" {
		writeKnowledgeSyncError(writer, request, documentsync.ErrInvalid)
		return
	}
	if err := decodeKnowledgeSyncJSON(request, &input, limit, required); err != nil {
		writeKnowledgeSyncError(writer, request, err)
		return
	}
	result, err := execute(request.Context(), principal, input)
	writeKnowledgeSyncResult(writer, request, result, err)
}

// decodeKnowledgeSyncJSON 同时校验单对象、必填字段与未知字段，保留显式 false/0 的合法含义。
func decodeKnowledgeSyncJSON(request *http.Request, target any, limit int64, required []string) error {
	var raw json.RawMessage
	if err := httpdecode.JSONBody(request, &raw, limit); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return documentsync.ErrInvalid
	}
	for _, key := range required {
		value, exists := fields[key]
		if !exists || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return documentsync.ErrInvalid
		}
	}
	strict := json.NewDecoder(bytes.NewReader(raw))
	strict.DisallowUnknownFields()
	if strict.Decode(target) != nil {
		return documentsync.ErrInvalid
	}
	return nil
}

func writeKnowledgeSyncResult(writer http.ResponseWriter, request *http.Request, result any, err error) {
	if err != nil {
		writeKnowledgeSyncError(writer, request, err)
		return
	}
	httpresponse.OK(writer, request, knowledgeSyncJSONResult(result))
}

func knowledgeSyncJSONResult(result any) any {
	switch value := result.(type) {
	case documentsync.SyncRun:
		if value.Items == nil {
			value.Items = []documentsync.SyncItem{}
		}
		return value
	case []documentsync.SyncRun:
		for index := range value {
			if value[index].Items == nil {
				value[index].Items = []documentsync.SyncItem{}
			}
		}
		return value
	default:
		return result
	}
}

func writeKnowledgeSyncError(writer http.ResponseWriter, request *http.Request, err error) {
	switch {
	case errors.Is(err, openapikey.ErrInvalidToken):
		httpresponse.Failure(writer, request, httpresponse.Fault{Status: http.StatusUnauthorized, Code: "auth.unauthenticated", Info: "Authentication is required."})
	case errors.Is(err, openapikey.ErrOwnerInactive):
		httpresponse.Failure(writer, request, httpresponse.Fault{Status: http.StatusForbidden, Code: "openapikey.owner_inactive", Info: "OpenAPI key owner is no longer a workspace administrator."})
	case errors.Is(err, openapikey.ErrInsufficientScope):
		httpresponse.Failure(writer, request, httpresponse.Fault{Status: http.StatusForbidden, Code: "openapikey.insufficient_scope", Info: "OpenAPI key lacks required scope."})
	case errors.Is(err, openapikey.ErrResourceForbidden):
		httpresponse.Failure(writer, request, httpresponse.Fault{Status: http.StatusForbidden, Code: "openapikey.resource_not_granted", Info: "OpenAPI key is not authorized for this resource."})
	default:
		status, code := classifyKnowledgeSyncError(err)
		writeKnowledgeSyncFault(writer, request, status, code)
	}
}

func classifyKnowledgeSyncError(err error) (int, string) {
	if errors.Is(err, httpdecode.ErrBodyTooLarge) {
		return http.StatusRequestEntityTooLarge, "payload_too_large"
	}
	if errors.Is(err, httpdecode.ErrUnsupportedContentType) {
		return http.StatusUnsupportedMediaType, "unsupported_content_type"
	}
	classes := []struct {
		status int
		code   string
		errors []error
	}{
		{http.StatusBadRequest, "invalid", []error{documentsync.ErrInvalid, knowledge.ErrInvalid, gitconnector.ErrInvalid, enterpriseconnector.ErrInvalid, httpdecode.ErrInvalidJSON}},
		{http.StatusNotFound, "not_found", []error{documentsync.ErrNotFound, knowledge.ErrNotFound, gitconnector.ErrNotFound, enterpriseconnector.ErrNotFound}},
		{http.StatusConflict, "source_unavailable", []error{errKnowledgeSyncSourceUnavailable}},
		{http.StatusConflict, "busy", []error{documentsync.ErrLeaseHeld, documentsync.ErrLeaseLost}},
		{http.StatusConflict, "revision_conflict", []error{documentsync.ErrRevision, knowledge.ErrRevisionConflict, gitconnector.ErrRevisionConflict, enterpriseconnector.ErrRevisionConflict}},
		{http.StatusForbidden, "forbidden", []error{documentsync.ErrAuthorization, knowledge.ErrForbidden, gitconnector.ErrForbidden, gitconnector.ErrSecretUnavailable, gitconnector.ErrRemoteUnauthorized, enterpriseconnector.ErrForbidden, enterpriseconnector.ErrAuthorization, enterpriseconnector.ErrSecretUnavailable, enterpriseconnector.ErrConnectionRevoked}},
		{http.StatusBadGateway, "source_unavailable", []error{enterpriseconnector.ErrProviderUnavailable, gitconnector.ErrRemoteUnavailable, knowledge.ErrBackendUnavailable}},
	}
	for _, class := range classes {
		if knowledgeSyncErrorMatches(err, class.errors) {
			return class.status, class.code
		}
	}
	return http.StatusInternalServerError, "internal"
}

func knowledgeSyncErrorMatches(err error, targets []error) bool {
	for _, target := range targets {
		if errors.Is(err, target) {
			return true
		}
	}
	return false
}

func writeKnowledgeSyncFault(writer http.ResponseWriter, request *http.Request, status int, code string) {
	httpresponse.Failure(writer, request, httpresponse.Fault{Status: status, Code: "knowledge_sync." + code, Info: http.StatusText(status)})
}
