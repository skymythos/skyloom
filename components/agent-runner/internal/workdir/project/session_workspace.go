package project

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/safefs"
)

const (
	maxSessionFileChunk        = 256 << 10
	maxSessionFileUpload       = 8 << 20
	maxSessionFileUploadBase64 = ((maxSessionFileUpload + 2) / 3) * 4
	maxSessionFileEditBody     = maxSessionFileUploadBase64 + (16 << 10)
)

var sessionScopes = map[string]struct{}{"inputs": {}, "repositories": {}, "artifacts": {}, "project": {}}

type sessionWorkspaceHandler struct {
	root               string
	ownerID            string
	activity           interface{ Begin() func() }
	projectDirectories ProjectDirectoryResolver
	cloneProgress      cloneProgressRegistry
	cloneTimeout       time.Duration
	cloneLogger        *slog.Logger

	editor           *WorkspaceEditor
	threads          ThreadStore
	threadWorkspaces *ThreadWorkspace
}

// ProjectDirectoryResolver 从权威存储解析项目目录；空 conversationID 表示直接访问项目，
// 非空 conversationID 必须与已有绑定一致。客户端不能直接指定宿主机路径。
// ProjectDirectoryResolver 将会话或项目绑定解析成经过范围校验的实际目录。
type ProjectDirectoryResolver func(ctx context.Context, workspaceID, conversationID, requestedProjectID string) (string, error)

type sessionWorkspaceRoots struct {
	content  string
	metadata string
	project  bool
}

type sessionWorkspaceRequest struct {
	WorkspaceID          string `json:"workspaceId"`
	ConversationID       string `json:"conversationId"`
	SourceConversationID string `json:"sourceConversationId,omitempty"`
	ProjectID            string `json:"projectId,omitempty"`
}

type sessionMetadata struct {
	SchemaVersion  int    `json:"schemaVersion"`
	WorkspaceID    string `json:"workspaceId"`
	ConversationID string `json:"conversationId"`
	// Path is returned by Prepare for the Control Plane binding. It is omitted
	// from .fusion/session.json so host absolute paths do not become metadata.
	Path string `json:"path,omitempty"`
}

type sessionFile struct {
	Revision   string    `json:"revision,omitempty"`
	Path       string    `json:"path"`
	Name       string    `json:"name"`
	Kind       string    `json:"kind"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modifiedAt"`
	MediaType  string    `json:"mediaType,omitempty"`
	Text       bool      `json:"text"`
}

type sessionFileListResponse struct {
	Files []sessionFile `json:"files"`
}

type sessionFileReadResponse struct {
	Revision      string      `json:"revision,omitempty"`
	File          sessionFile `json:"file"`
	ContentBase64 string      `json:"contentBase64"`
	NextOffset    int64       `json:"nextOffset"`
	EOF           bool        `json:"eof"`
}

func newSessionWorkspaceHandler(root, ownerID string, activity ...interface{ Begin() func() }) http.Handler {
	return NewProjectSessionWorkspaceHandler(root, ownerID, nil, activity...)
}

// NewProjectSessionWorkspaceHandler 为项目目录提供文件、仓库和克隆操作。
func NewProjectSessionWorkspaceHandler(root, ownerID string, resolver ProjectDirectoryResolver, activity ...interface{ Begin() func() }) http.Handler {
	handler := &sessionWorkspaceHandler{root: filepath.Clean(root), ownerID: strings.TrimSpace(ownerID), projectDirectories: resolver}
	if len(activity) > 0 {
		handler.activity = activity[0]
	}
	return handler
}

func (handler *sessionWorkspaceHandler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	generation, generationErr := strconv.ParseUint(strings.TrimSpace(request.Header.Get("X-Fusion-Runtime-Generation")), 10, 64)
	if strings.TrimSpace(request.Header.Get("X-Forwarded-User")) != handler.ownerID || handler.ownerID == "" || generationErr != nil || generation == 0 || handler.editor != nil && generation != handler.editor.generation {
		http.Error(writer, "forbidden", http.StatusForbidden)
		return
	}
	release, writable := handler.threadWriteLease(writer, request)
	if !writable {
		return
	}
	defer release()
	if handler.serveThreadRepository(writer, request) {
		return
	}
	if handler.editRoute(writer, request) {
		return
	}
	switch request.URL.Path {
	case "/internal/v1/session-workspaces/prepare":
		if request.Method != http.MethodPost {
			methodNotAllowed(writer, http.MethodPost)
			return
		}
		handler.prepare(writer, request)
	case "/internal/v1/session-workspaces/files":
		if request.Method != http.MethodGet {
			methodNotAllowed(writer, http.MethodGet)
			return
		}
		handler.list(writer, request)
	case "/internal/v1/session-workspaces/clone":
		if request.Method == http.MethodOptions {
			writer.Header().Set("X-Fusion-Runtime-Capabilities", "session-clone-egress-v1")
			writer.Header().Set("Allow", "POST, OPTIONS")
			writer.WriteHeader(http.StatusNoContent)
			return
		}
		if request.Method != http.MethodPost {
			methodNotAllowed(writer, http.MethodPost)
			return
		}
		handler.clone(writer, request)
	case "/internal/v1/session-workspaces/repository-sync":
		if request.Method != http.MethodPost {
			methodNotAllowed(writer, http.MethodPost)
			return
		}
		handler.syncRepository(writer, request)
	case "/internal/v1/session-workspaces/material-import":
		if request.Method != http.MethodPost {
			methodNotAllowed(writer, http.MethodPost)
			return
		}
		handler.importMaterial(writer, request)
	case "/internal/v1/session-workspaces/file-edit":
		if request.Method != http.MethodPost {
			methodNotAllowed(writer, http.MethodPost)
			return
		}
		handler.edit(writer, request)
	case "/internal/v1/session-workspaces/file":
		if request.Method != http.MethodGet {
			methodNotAllowed(writer, http.MethodGet)
			return
		}
		handler.read(writer, request)
	case "/internal/v1/session-workspaces/repositories":
		if request.Method != http.MethodGet {
			methodNotAllowed(writer, http.MethodGet)
			return
		}
		handler.listRepositories(writer, request)
	case "/internal/v1/session-workspaces/repository-changes":
		if request.Method != http.MethodGet {
			methodNotAllowed(writer, http.MethodGet)
			return
		}
		handler.repositoryChanges(writer, request)
	case "/internal/v1/session-workspaces/repository-diff":
		if request.Method != http.MethodGet {
			methodNotAllowed(writer, http.MethodGet)
			return
		}
		handler.repositoryDiff(writer, request)
	default:
		http.NotFound(writer, request)
	}
}

func (handler *sessionWorkspaceHandler) prepare(writer http.ResponseWriter, request *http.Request) {
	var value sessionWorkspaceRequest
	decoder := json.NewDecoder(io.LimitReader(request.Body, 8<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&value); err != nil || !validSessionIdentifier(value.WorkspaceID) || !validSessionIdentifier(value.ConversationID) || (value.SourceConversationID != "" && !validSessionIdentifier(value.SourceConversationID)) {
		http.Error(writer, "invalid session workspace", http.StatusBadRequest)
		return
	}
	roots, err := handler.roots(request.Context(), value.WorkspaceID, value.ConversationID, value.ProjectID)
	if err == nil {
		err = writeWorkspacePreparation(roots, value)
	}
	if err == nil && !roots.project && value.SourceConversationID != "" && value.SourceConversationID != value.ConversationID {
		err = copyForkedSessionFiles(request.Context(), handler.root, value.WorkspaceID, value.SourceConversationID, roots.content)
	}
	if err != nil {
		writeEditError(writer, err)
		return
	}

	writeSessionJSON(writer, http.StatusOK, sessionMetadata{SchemaVersion: 1, WorkspaceID: value.WorkspaceID, ConversationID: value.ConversationID, Path: roots.content})
}

func writeWorkspacePreparation(roots sessionWorkspaceRoots, value sessionWorkspaceRequest) error {
	if !prepareWorkspaceDirectory(roots.content, roots.metadata, !roots.project) {
		return errors.New("workspace preparation failed")
	}
	metadataRoot, err := os.OpenRoot(roots.metadata)
	if err != nil {
		return err
	}
	defer metadataRoot.Close()
	metadata, _ := json.Marshal(sessionMetadata{SchemaVersion: 1, WorkspaceID: value.WorkspaceID, ConversationID: value.ConversationID})
	return metadataRoot.WriteFile(path.Join(".fusion", "session.json"), append(metadata, '\n'), 0o600)
}

func prepareWorkspaceDirectory(content, metadata string, createContent bool) bool {
	prepare := func(directory string, paths []string, create bool) bool {
		if create {
			if err := os.MkdirAll(directory, 0o750); err != nil {
				return false
			}
		}
		root, err := os.OpenRoot(directory)
		if err != nil {
			return false
		}
		for _, relative := range paths {
			if err = root.MkdirAll(relative, 0o750); err != nil {
				_ = root.Close()
				return false
			}
		}
		if err = root.Close(); err != nil {
			return false
		}
		return true
	}
	return prepare(content, []string{"inputs", "repositories", "artifacts"}, createContent) && prepare(metadata, []string{".fusion"}, true)
}

func (handler *sessionWorkspaceHandler) roots(ctx context.Context, workspaceID, conversationID, requestedProjectID string) (sessionWorkspaceRoots, error) {
	metadata := filepath.Join(handler.root, sessionBase(workspaceID, conversationID))
	if handler.projectDirectories == nil {
		return sessionWorkspaceRoots{content: metadata, metadata: metadata}, nil
	}
	content, err := handler.projectDirectories(ctx, workspaceID, conversationID, requestedProjectID)
	if err != nil {
		return sessionWorkspaceRoots{}, err
	}
	if content == "" {
		return sessionWorkspaceRoots{content: metadata, metadata: metadata}, nil
	}
	return sessionWorkspaceRoots{content: filepath.Clean(content), metadata: metadata, project: true}, nil
}

func (handler *sessionWorkspaceHandler) list(writer http.ResponseWriter, request *http.Request) {
	workspaceID, conversationID, scope, ok := sessionQuery(request)
	if !ok {
		http.Error(writer, "invalid session workspace", http.StatusBadRequest)
		return
	}
	root, err := handler.openScope(request.Context(), workspaceID, conversationID, scope)
	if err != nil {
		http.Error(writer, "session workspace not found", http.StatusNotFound)
		return
	}
	defer root.Close()
	result, err := listWorkspaceFiles(root)
	if err != nil {
		writeEditError(writer, err)
		return
	}
	writeSessionJSON(writer, http.StatusOK, result)
}

func (handler *sessionWorkspaceHandler) read(writer http.ResponseWriter, request *http.Request) {
	workspaceID, conversationID, scope, ok := sessionQuery(request)
	filePath := request.URL.Query().Get("path")
	offset, offsetErr := strconv.ParseInt(request.URL.Query().Get("offset"), 10, 64)
	limit, limitErr := strconv.Atoi(request.URL.Query().Get("limit"))
	if !ok || !validSessionFilePath(filePath) || offsetErr != nil || offset < 0 || limitErr != nil || limit < 1 || limit > maxSessionFileChunk {
		http.Error(writer, "invalid session file", http.StatusBadRequest)
		return
	}
	root, err := handler.openScope(request.Context(), workspaceID, conversationID, scope)
	if err != nil {
		http.Error(writer, "session workspace not found", http.StatusNotFound)
		return
	}
	defer root.Close()
	result, err := readWorkspaceFile(root, filePath, offset, limit)
	if err != nil {
		writeEditError(writer, err)
		return
	}
	writeSessionJSON(writer, http.StatusOK, result)
}

func sessionQuery(request *http.Request) (string, string, string, bool) {
	workspaceID := request.URL.Query().Get("workspaceId")
	conversationID := request.URL.Query().Get("conversationId")
	scope := request.URL.Query().Get("scope")
	_, validScope := sessionScopes[scope]
	return workspaceID, conversationID, scope, validSessionIdentifier(workspaceID) && validSessionIdentifier(conversationID) && validScope
}

func validSessionIdentifier(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 128 || value == "." || value == ".." {
		return false
	}
	for _, character := range value {
		if character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' || character >= '0' && character <= '9' || strings.ContainsRune("._:-", character) {
			continue
		}
		return false
	}
	return true
}

func validSessionFilePath(value string) bool {
	if internalEditPath(value) || !safefs.ValidPath(value) {
		return false
	}
	cleaned := path.Clean(value)
	return value != "" && value == cleaned && cleaned != "." && cleaned != ".." && !strings.HasPrefix(cleaned, "../") && !strings.HasPrefix(cleaned, "/") && !strings.ContainsRune(value, '\x00')
}

func internalEditPath(name string) bool {
	for part := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(part, ".fusion-edit-") || strings.HasPrefix(part, ".fusion-upload-") {
			return true
		}
	}
	return false
}

func sessionBase(workspaceID, conversationID string) string {
	return path.Join("sessions", workspaceID, conversationID)
}

func (handler *sessionWorkspaceHandler) openScope(ctx context.Context, workspaceID, conversationID, scope string) (*os.Root, error) {
	roots, err := handler.roots(ctx, workspaceID, conversationID, "")
	if err != nil {
		return nil, err
	}
	root, archived, err := handler.openThreadArchiveFiles(ctx, workspaceID, conversationID, roots.content)
	if err != nil {
		return nil, err
	}
	if !archived {
		_, root, err = openWorkspaceRoot(roots.content)
		if err != nil {
			return nil, err
		}
	}
	if scope == "project" {
		if roots.content == roots.metadata {
			_ = root.Close()
			return nil, errors.New("project scope requires a bound project")
		}
		return root, nil
	}
	scoped, err := safefs.ScopeRoot(root, scope)
	closeErr := root.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		_ = scoped.Close()
		return nil, closeErr
	}
	return scoped, nil
}

// openProjectRepositories 直接解析当前项目的仓库目录，不创建会话绑定。
func (handler *sessionWorkspaceHandler) openProjectRepositories(ctx context.Context, workspaceID, projectID string) (*os.Root, error) {
	if handler.projectDirectories == nil || !validSessionIdentifier(workspaceID) || !validSessionIdentifier(projectID) {
		return nil, errors.New("invalid project repository scope")
	}
	directory, err := handler.projectDirectories(ctx, workspaceID, "", projectID)
	if err != nil {
		return nil, err
	}
	_, root, err := openWorkspaceRoot(directory)
	if err != nil {
		return nil, err
	}
	if err = root.MkdirAll("repositories", 0o750); err != nil {
		_ = root.Close()
		return nil, err
	}
	repositories, err := safefs.ScopeRoot(root, "repositories")
	_ = root.Close()
	return repositories, err
}

func describeSessionFile(name string, info fs.FileInfo) sessionFile {
	kind := "file"
	if info.IsDir() {
		kind = "directory"
	}
	mediaType := ""
	if kind == "file" {
		mediaType = mime.TypeByExtension(strings.ToLower(path.Ext(name)))
		if mediaType == "" {
			mediaType = "application/octet-stream"
		}
	}
	revision := ""
	if info.IsDir() {
		revision = directoryRevision(info)
	}
	return sessionFile{Revision: revision, Path: filepath.ToSlash(name), Name: path.Base(name), Kind: kind, Size: info.Size(), ModifiedAt: info.ModTime().UTC(), MediaType: mediaType, Text: kind == "file" && likelySessionText(name, mediaType)}
}

func likelySessionText(name, mediaType string) bool {
	if strings.HasPrefix(mediaType, "text/") || strings.Contains(mediaType, "json") || strings.Contains(mediaType, "yaml") || strings.Contains(mediaType, "xml") {
		return true
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".md", ".go", ".ts", ".tsx", ".js", ".jsx", ".py", ".rs", ".java", ".sh", ".toml", ".ini", ".env":
		return true
	}
	return false
}

func writeSessionJSON(writer http.ResponseWriter, status int, value any) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(value)
}

func methodNotAllowed(writer http.ResponseWriter, method string) {
	writer.Header().Set("Allow", method)
	http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
}
