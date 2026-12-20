// Package knowledgehttp exposes Knowledge, Project and Personal Memory as
// explicit HTTP Query/Command operations. It never imports the legacy RPC
// transport; authorization is supplied by IAM middleware and enforced again by
// the domain services.
package knowledgehttp

import (
	"context"
	"net/http"
	"sort"
	"strings"

	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	project "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/project"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

const (
	prefix                  = "/api/v1/"
	maxKnowledgeUploadBytes = 50 << 20
)

// KnowledgeService is the narrow Knowledge application port used by this
// transport. It describes domain operations, not JSON-RPC method dispatch.
type KnowledgeService interface {
	GetGraph(context.Context, knowledge.Principal, knowledge.GraphRequest) (knowledge.Graph, error)
	CreateKnowledgeBase(context.Context, knowledge.Principal, knowledge.CreateKnowledgeBaseRequest) (knowledge.KnowledgeBase, error)
	ListWorkspace(context.Context, knowledge.Principal, string) ([]knowledge.KnowledgeBase, error)
	GetDetail(context.Context, knowledge.Principal, string) (knowledge.Detail, error)
	GetMetadata(context.Context, knowledge.Principal, string) (knowledge.Detail, error)
	ListAccessible(context.Context, knowledge.Principal) ([]knowledge.KnowledgeBase, error)
	ListAccessibleInWorkspace(context.Context, knowledge.Principal, string) ([]knowledge.KnowledgeBase, error)
	Search(context.Context, knowledge.Principal, string, int) ([]knowledge.SearchHit, error)
	Archive(context.Context, knowledge.Principal, string) (knowledge.KnowledgeBase, error)
	Purge(context.Context, knowledge.Principal, string) (knowledge.Tombstone, error)
	ListFolders(context.Context, knowledge.Principal, string) ([]knowledge.Folder, error)
	CreateFolder(context.Context, knowledge.Principal, knowledge.CreateFolderInput) (knowledge.Folder, error)
	MoveFolder(context.Context, knowledge.Principal, knowledge.MoveFolderInput) (knowledge.Folder, error)
	ArchiveFolder(context.Context, knowledge.Principal, knowledge.ArchiveFolderInput) error
	ListWorkspaceDocuments(context.Context, knowledge.Principal, string) ([]knowledge.DocumentSummary, error)
	ListWorkspaceDocumentsPage(context.Context, knowledge.Principal, string, int, int) ([]knowledge.DocumentSummary, int, error)
	GetWorkspaceDocument(context.Context, knowledge.Principal, string, string) (knowledge.DocumentDetail, error)
	ListDocumentHistory(context.Context, knowledge.Principal, string, string) ([]knowledge.DocumentRevision, error)
	GetDocumentRevision(context.Context, knowledge.Principal, string, string, string) (knowledge.DocumentRevisionDetail, error)
	SaveDocumentDraft(context.Context, knowledge.Principal, knowledge.SaveDocumentDraftInput) (knowledge.DocumentDetail, error)
	MoveWorkspaceDocument(context.Context, knowledge.Principal, knowledge.MoveDocumentInput) (knowledge.DocumentDetail, error)
	ArchiveWorkspaceDocument(context.Context, knowledge.Principal, knowledge.ArchiveDocumentInput) error
	PublishWorkspaceDocument(context.Context, knowledge.Principal, knowledge.PublishDocumentInput) (knowledge.DocumentRevision, error)
	RestoreDocumentRevision(context.Context, knowledge.Principal, knowledge.RestoreDocumentInput) (knowledge.DocumentDetail, error)
	CreateManualDocument(context.Context, knowledge.Principal, knowledge.CreateManualDocumentInput) (knowledge.BackendDocument, error)
	GetManualDocument(context.Context, knowledge.Principal, string, string) (knowledge.ManualDocument, error)
	UpdateManualDocument(context.Context, knowledge.Principal, knowledge.UpdateManualDocumentInput) (knowledge.BackendDocument, error)
	UploadDocument(context.Context, knowledge.Principal, knowledge.UploadDocumentInput) (knowledge.BackendDocument, error)
	GetAssetContent(context.Context, knowledge.Principal, string, string, string) (knowledge.AssetContent, error)
	SaveGrant(context.Context, knowledge.Principal, knowledge.SaveGrantRequest) (knowledge.Grant, error)
	RevokeGrant(context.Context, knowledge.Principal, string, string) error
}

type documentIndexRetryService interface {
	RetryWorkspaceDocumentIndex(context.Context, knowledge.Principal, knowledge.RetryDocumentIndexInput) (knowledge.DocumentRevision, error)
}

type Config struct {
	Knowledge KnowledgeService
	Projects  project.Service
	Memory    personalmemory.Service
}

type Handler struct {
	config Config
	routes map[string]http.HandlerFunc
}

func New(config Config) *Handler {
	h := &Handler{config: config}
	h.routes = h.buildRoutes()
	return h
}

func (h *Handler) buildRoutes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		http.MethodPost + " " + prefix + "knowledge-base/graph":             h.knowledgeBaseGraph,
		http.MethodGet + " " + prefix + "knowledge-base/list-workspace":     h.knowledgeBaseListWorkspace,
		http.MethodGet + " " + prefix + "knowledge-base/get":                h.knowledgeBaseGet,
		http.MethodGet + " " + prefix + "knowledge-base/list-accessible":    h.knowledgeBaseListAccessible,
		http.MethodPost + " " + prefix + "knowledge-base/search":            h.knowledgeBaseSearch,
		http.MethodPost + " " + prefix + "knowledge-base/create":            h.knowledgeBaseCreate,
		http.MethodPost + " " + prefix + "knowledge-base/archive":           h.knowledgeBaseArchive,
		http.MethodPost + " " + prefix + "knowledge-base/purge":             h.knowledgeBasePurge,
		http.MethodGet + " " + prefix + "knowledge-folder/list":             h.folderList,
		http.MethodPost + " " + prefix + "knowledge-folder/create":          h.folderCreate,
		http.MethodPost + " " + prefix + "knowledge-folder/move":            h.folderMove,
		http.MethodPost + " " + prefix + "knowledge-folder/archive":         h.folderArchive,
		http.MethodGet + " " + prefix + "knowledge-document/list":           h.documentList,
		http.MethodGet + " " + prefix + "knowledge-document/get":            h.documentGet,
		http.MethodGet + " " + prefix + "knowledge-document/history":        h.documentHistory,
		http.MethodGet + " " + prefix + "knowledge-document/get-revision":   h.documentGetRevision,
		http.MethodPost + " " + prefix + "knowledge-document/save":          h.documentSaveDraft,
		http.MethodPost + " " + prefix + "knowledge-document/save-draft":    h.documentSaveDraft,
		http.MethodPost + " " + prefix + "knowledge-document/move":          h.documentMove,
		http.MethodPost + " " + prefix + "knowledge-document/archive":       h.documentArchive,
		http.MethodPost + " " + prefix + "knowledge-document/publish":       h.documentPublish,
		http.MethodPost + " " + prefix + "knowledge-document/retry-index":   h.documentRetryIndex,
		http.MethodPost + " " + prefix + "knowledge-document/restore":       h.documentRestore,
		http.MethodPost + " " + prefix + "knowledge-document/create-manual": h.documentCreateManual,
		http.MethodGet + " " + prefix + "knowledge-document/get-manual":     h.documentGetManual,
		http.MethodPost + " " + prefix + "knowledge-document/update-manual": h.documentUpdateManual,
		http.MethodPost + " " + prefix + "knowledge-document/upload":        h.documentUpload,
		http.MethodGet + " " + prefix + "knowledge-document/content":        h.documentContent,
		http.MethodPost + " " + prefix + "knowledge-grant/save":             h.grantSave,
		http.MethodPost + " " + prefix + "knowledge-grant/revoke":           h.grantRevoke,
		http.MethodGet + " " + prefix + "project/get":                       h.projectGet,
		http.MethodGet + " " + prefix + "project/list":                      h.projectList,
		http.MethodPost + " " + prefix + "project/create":                   h.projectCreate,
		http.MethodGet + " " + prefix + "personal-memory/get":               h.memoryGet,
		http.MethodGet + " " + prefix + "personal-memory/list":              h.memoryList,
		http.MethodGet + " " + prefix + "personal-memory/overview":          h.memoryOverview,
		http.MethodPost + " " + prefix + "personal-memory/save":             h.memorySave,
		http.MethodPost + " " + prefix + "personal-memory/set-state":        h.memorySetState,
		http.MethodPost + " " + prefix + "personal-memory/delete":           h.memoryDelete,
		http.MethodGet + " " + prefix + "personal-memory/history":           h.memoryHistory,
		http.MethodPost + " " + prefix + "personal-memory/restore":          h.memoryRestore,
		http.MethodPost + " " + prefix + "personal-memory/settings-save":    h.memorySettingsSave,
		http.MethodPost + " " + prefix + "personal-memory/profile-save":     h.memoryProfileSave,
		http.MethodGet + " " + prefix + "personal-memory/snapshot-get":      h.memorySnapshotGet,
		http.MethodPost + " " + prefix + "personal-memory/recall":           h.memoryRecall,
		http.MethodGet + " " + prefix + "personal-memory/recalls-list":      h.memoryRecallsList,
	}
}

// Paths is the single route inventory for both the application's top-level
// mux and this handler's method gate.
func (h *Handler) Paths() []string {
	paths := make([]string, 0, len(knownMethods))
	for routePath := range knownMethods {
		paths = append(paths, routePath)
	}
	sort.Strings(paths)
	return paths
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if _, isMachine := openapikey.CallerFromContext(r.Context()); isMachine && !isExposedMachineRoute(r.Method, r.URL.Path) {
		response.Failure(w, r, response.Fault{Status: http.StatusForbidden, Code: "openapikey.endpoint_not_exposed", Info: "This endpoint does not accept OpenAPI keys."})
		return
	}
	if strings.HasPrefix(r.URL.Path, prefix+"platform-knowledge/") {
		h.platformKnowledge(w, r)
		return
	}
	routes := h.routes
	if routes == nil {
		routes = h.buildRoutes()
	}
	if handler, ok := routes[r.Method+" "+r.URL.Path]; ok {
		handler(w, r)
		return
	}
	if method, known := knownMethods[r.URL.Path]; known {
		w.Header().Set("Allow", method)
		response.Failure(w, r, response.Fault{Status: http.StatusMethodNotAllowed, Code: "request.method_not_allowed", Info: "This operation does not support that HTTP method."})
		return
	}
	response.Failure(w, r, response.Fault{Status: http.StatusNotFound, Code: "request.not_found", Info: "The requested operation was not found."})
}

var knownMethods = map[string]string{
	prefix + "platform-knowledge/overview":        http.MethodGet,
	prefix + "platform-knowledge/bases":           http.MethodGet,
	prefix + "platform-knowledge/base":            http.MethodGet,
	prefix + "platform-knowledge/articles":        http.MethodGet,
	prefix + "platform-knowledge/article":         http.MethodGet,
	prefix + "platform-knowledge/article-content": http.MethodGet,
	prefix + "platform-knowledge/embedding":       http.MethodGet,
	prefix + "platform-knowledge/embedding-save":  http.MethodPost,
	prefix + "knowledge-base/graph":               http.MethodPost, prefix + "knowledge-base/list-workspace": http.MethodGet, prefix + "knowledge-base/get": http.MethodGet, prefix + "knowledge-base/list-accessible": http.MethodGet, prefix + "knowledge-base/search": http.MethodPost, prefix + "knowledge-base/create": http.MethodPost, prefix + "knowledge-base/archive": http.MethodPost, prefix + "knowledge-base/purge": http.MethodPost,
	prefix + "knowledge-folder/list": http.MethodGet, prefix + "knowledge-folder/create": http.MethodPost, prefix + "knowledge-folder/move": http.MethodPost, prefix + "knowledge-folder/archive": http.MethodPost,
	prefix + "knowledge-document/list": http.MethodGet, prefix + "knowledge-document/get": http.MethodGet, prefix + "knowledge-document/history": http.MethodGet, prefix + "knowledge-document/get-revision": http.MethodGet, prefix + "knowledge-document/save-draft": http.MethodPost, prefix + "knowledge-document/save": http.MethodPost, prefix + "knowledge-document/move": http.MethodPost, prefix + "knowledge-document/archive": http.MethodPost, prefix + "knowledge-document/publish": http.MethodPost, prefix + "knowledge-document/retry-index": http.MethodPost, prefix + "knowledge-document/restore": http.MethodPost, prefix + "knowledge-document/create-manual": http.MethodPost, prefix + "knowledge-document/get-manual": http.MethodGet, prefix + "knowledge-document/update-manual": http.MethodPost, prefix + "knowledge-document/upload": http.MethodPost, prefix + "knowledge-document/content": http.MethodGet,
	prefix + "knowledge-grant/save": http.MethodPost, prefix + "knowledge-grant/revoke": http.MethodPost,
	prefix + "project/get": http.MethodGet, prefix + "project/list": http.MethodGet, prefix + "project/create": http.MethodPost,
	prefix + "personal-memory/get": http.MethodGet, prefix + "personal-memory/list": http.MethodGet, prefix + "personal-memory/overview": http.MethodGet, prefix + "personal-memory/save": http.MethodPost, prefix + "personal-memory/set-state": http.MethodPost, prefix + "personal-memory/delete": http.MethodPost, prefix + "personal-memory/history": http.MethodGet, prefix + "personal-memory/restore": http.MethodPost, prefix + "personal-memory/settings-save": http.MethodPost, prefix + "personal-memory/profile-save": http.MethodPost, prefix + "personal-memory/snapshot-get": http.MethodGet, prefix + "personal-memory/recall": http.MethodPost, prefix + "personal-memory/recalls-list": http.MethodGet,
}
