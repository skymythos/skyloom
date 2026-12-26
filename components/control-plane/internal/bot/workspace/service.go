// Package conversationworkspace owns the user Development Environment boundary
// for one Workspace Agent conversation. It deliberately exposes only the three
// product roots; runtime metadata remains private to the Development Environment.
package conversationworkspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/gitproxy"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	conversationapi "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	clonebudget "github.com/SkyMythos-ai/fusion-harness/contracts/repositoryclone/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

var (
	ErrConflict                    = errors.New("conversation file changed or destination exists")
	ErrInvalid                     = errors.New("invalid conversation workspace request")
	ErrForbidden                   = errors.New("conversation workspace access is forbidden")
	ErrNotFound                    = errors.New("conversation workspace not found")
	ErrUnavailable                 = errors.New("conversation workspace runtime is unavailable")
	ErrCloneExisting               = errors.New("conversation repository already exists")
	ErrCloneAuthentication         = errors.New("conversation repository authentication failed")
	ErrCloneHostKey                = errors.New("conversation repository host key verification failed")
	ErrCloneNetwork                = errors.New("conversation repository network failed")
	ErrCloneTimeout                = errors.New("conversation repository clone timed out")
	ErrCloneRuntimeUpgradeRequired = errors.New("conversation clone requires a runtime update")
	ErrCloneFailed                 = errors.New("conversation repository clone failed")
	ErrSidecarCapacity             = errors.New("agent session sidecar capacity exhausted")
	ErrSidecarStart                = errors.New("agent session sidecar could not start")
	ErrSidecarReadOnlyUnsupported  = errors.New("agent session sidecar read-only mode is unsupported")
)

type Scope string

const (
	ScopeProject      Scope = "project"
	ScopeInputs       Scope = "inputs"
	ScopeRepositories Scope = "repositories"
	ScopeArtifacts    Scope = "artifacts"
	FileKindDirectory       = "directory"
	FileKindFile            = "file"
	MaxReadChunk            = 256 << 10
)

type RuntimeEndpoint struct {
	BaseURL     string
	Generation  uint64
	GroupID     string
	BearerToken string
}

type RuntimeAccess struct {
	RuntimeEndpoint
	Close func()
}

// ConversationRuntimeResolver returns matched=true for every known group route,
// including failures, so a revoked group cannot fall back to a personal runtime.
type ConversationRuntimeResolver func(context.Context, iam.Principal, conversationapi.Request) (RuntimeAccess, bool, error)

type RuntimeResolver func(context.Context, iam.Principal) (RuntimeAccess, error)

// AgentGitCredentialResolver resolves the current user's authorized connectors
// for one turn. Values are transient and never accepted from a browser request.
type AgentGitCredentialResolver func(context.Context, iam.Principal) ([]agentbotv1.GitCredential, error)

type AgentSessionModelConfiguration interface {
	Open(context.Context, string, string, string, agentbotv1.Model) (agentbotv1.Model, func(), error)
}

type Config struct {
	ResolveRuntime      RuntimeResolver
	HTTPClient          *http.Client
	CloneHTTPClient     *http.Client
	AgentSessionModels  AgentSessionModelConfiguration
	AgentGitCredentials AgentGitCredentialResolver
	GitProxy            *gitproxy.Proxy
}
type Service struct {
	routeMu             sync.RWMutex
	conversationRuntime ConversationRuntimeResolver
	guard               ResourceGuard
	resolveRuntime      RuntimeResolver
	client              *http.Client
	cloneClient         *http.Client
	cloneBudget         clonebudget.Budget
	agentSessionModels  AgentSessionModelConfiguration
	agentGitCredentials AgentGitCredentialResolver
	gitProxy            *gitproxy.Proxy
}

type Binding struct {
	WorkspaceID    string `json:"workspaceId"`
	ConversationID string `json:"conversationId"`
	Path           string `json:"path"`
	// EnvironmentGeneration is the immutable runtime generation that served
	// Prepare. Callers persist it as an execution fact instead of treating the
	// filesystem path as authority.
	EnvironmentGeneration uint64 `json:"environmentGeneration"`
}

type File struct {
	Revision   string    `json:"revision,omitempty"`
	Path       string    `json:"path"`
	Name       string    `json:"name"`
	Kind       string    `json:"kind"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modifiedAt"`
	MediaType  string    `json:"mediaType,omitempty"`
	Text       bool      `json:"text"`
}

type FileList struct {
	Files []File `json:"files"`
}

type FileChunk struct {
	Revision      string `json:"revision,omitempty"`
	File          File   `json:"file"`
	ContentBase64 string `json:"contentBase64"`
	NextOffset    int64  `json:"nextOffset"`
	EOF           bool   `json:"eof"`
}

type RepositoryCloneRequest struct {
	// ProgressID 由任务队列提供，只用于关联运行中进度，不接受外部请求赋值。
	ProgressID string `json:"-"`
	// BudgetTotal 是队列冻结的总预算，不接受外部请求赋值。
	BudgetTotal    string `json:"-"`
	WorkspaceID    string `json:"workspaceId"`
	ConversationID string `json:"conversationId"`
	ProjectID      string `json:"projectId,omitempty"`
	URL            string `json:"url"`
	Branch         string `json:"branch,omitempty"`
	Directory      string `json:"directory,omitempty"`
	ConnectorID    string `json:"connectorId,omitempty"`
}

type RepositoryCloneCredential struct {
	Username string
	Token    string
}

type RepositoryCloneResult struct {
	Path string `json:"path"`
}

// Repository 表示会话或项目的 repositories 根目录下的 Git checkout；Path 不暴露宿主机路径。
type Repository struct {
	Path   string `json:"path"`
	Name   string `json:"name"`
	Branch string `json:"branch"`
	Head   string `json:"head"`
}

// RepositoryCloneProgressLine 是单个 Git 阶段清洗重构后的规范化进度行。
type RepositoryCloneProgressLine struct {
	Stage     string `json:"stage"`
	Text      string `json:"text"`
	Percent   *int   `json:"percent,omitempty"`
	Done      bool   `json:"done,omitempty"`
	UpdatedAt string `json:"updatedAt"`
}

// RepositoryCloneProgress 是 Git 当前阶段的实测进度；Percent 为空时不推算百分比。
type RepositoryCloneProgress struct {
	ID      string                        `json:"id"`
	Path    string                        `json:"path"`
	Stage   string                        `json:"stage"`
	Percent *int                          `json:"percent,omitempty"`
	Lines   []RepositoryCloneProgressLine `json:"lines,omitempty"`
}

type RepositoryList struct {
	DetachedRepositories []string                  `json:"detachedRepositories,omitempty"`
	CloneProgress        []RepositoryCloneProgress `json:"cloneProgress,omitempty"`
	Repositories         []Repository              `json:"repositories"`
	Truncated            bool                      `json:"truncated"`
}

type RepositoryFileChange struct {
	Path    string `json:"path"`
	OldPath string `json:"oldPath,omitempty"`
	Status  string `json:"status"`
}

type RepositoryChanges struct {
	Repository Repository             `json:"repository"`
	Files      []RepositoryFileChange `json:"files"`
	Truncated  bool                   `json:"truncated"`
}

type RepositoryDiff struct {
	Path      string `json:"path"`
	OldPath   string `json:"oldPath,omitempty"`
	Status    string `json:"status"`
	Original  string `json:"original"`
	Modified  string `json:"modified"`
	Binary    bool   `json:"binary"`
	Truncated bool   `json:"truncated"`
}

func New(config Config) (*Service, error) {
	if config.ResolveRuntime == nil {
		return nil, ErrInvalid
	}
	client := config.HTTPClient
	if client == nil {
		client = safehttp.New(10 * time.Second)
	}
	budget, err := clonebudget.LoadBudget()
	if err != nil {
		return nil, err
	}
	cloneClient := safehttp.CloneWithTimeout(config.CloneHTTPClient, budget.RequestTimeout(), true)
	return &Service{resolveRuntime: config.ResolveRuntime, client: client, cloneClient: cloneClient, cloneBudget: budget, agentSessionModels: config.AgentSessionModels, agentGitCredentials: config.AgentGitCredentials, gitProxy: config.GitProxy}, nil
}
func (service *Service) CloneRepository(ctx context.Context, principal iam.Principal, request RepositoryCloneRequest, credential RepositoryCloneCredential) (RepositoryCloneResult, error) {
	if err := authorizeRepositoryTarget(principal, request.WorkspaceID, request.ConversationID, request.ProjectID); err != nil {
		return RepositoryCloneResult{}, err
	}
	if _, err := RepositoryCloneDirectory(request); err != nil {
		return RepositoryCloneResult{}, ErrInvalid
	}
	payload, revoke, err := prepareProxiedClonePayload(service.gitProxy, request, credential)
	if err != nil {
		return RepositoryCloneResult{}, ErrInvalid
	}
	defer revoke()
	var result RepositoryCloneResult
	if err = service.cloneRequest(ctx, principal, bytes.NewReader(payload), &result, request); err != nil {
		return RepositoryCloneResult{}, err
	}
	if !validCloneResultPath(result.Path) {
		return RepositoryCloneResult{}, ErrUnavailable
	}
	return result, nil
}

// ListProjectRepositories 从已授权项目共享目录读取当前 Git checkout；空目录返回空列表。
func (service *Service) ListProjectRepositories(ctx context.Context, principal iam.Principal, workspaceID, projectID string) (RepositoryList, error) {
	if err := authorizeRepositoryTarget(principal, workspaceID, "", projectID); err != nil {
		return RepositoryList{}, err
	}
	query := url.Values{"workspaceId": {workspaceID}, "projectId": {projectID}}
	var result RepositoryList
	if _, err := service.request(ctx, principal, http.MethodGet, "/internal/v1/session-workspaces/repositories", query, nil, &result); err != nil {
		return RepositoryList{}, err
	}
	if result.Repositories == nil {
		result.Repositories = []Repository{}
	}
	result.CloneProgress = validCloneProgress(result.CloneProgress)
	return result, nil
}

func authorizeRepositoryTarget(principal iam.Principal, workspaceID, conversationID, projectID string) error {
	if (conversationID == "") == (projectID == "") {
		return ErrInvalid
	}
	if projectID != "" {
		return authorize(principal, workspaceID, projectID)
	}
	return authorize(principal, workspaceID, conversationID)
}

func (service *Service) Prepare(ctx context.Context, principal iam.Principal, workspaceID, conversationID string) (Binding, error) {
	return service.PrepareProject(ctx, principal, workspaceID, conversationID, "")
}

// PrepareProject 以项目权威绑定准备共享目录；空 projectID 保留旧会话目录。
func (service *Service) PrepareProject(ctx context.Context, principal iam.Principal, workspaceID, conversationID, projectID string) (Binding, error) {
	if err := authorize(principal, workspaceID, conversationID); err != nil {
		return Binding{}, err
	}
	if projectID != "" && !validIdentifier(projectID) {
		return Binding{}, ErrInvalid
	}
	payload, _ := json.Marshal(map[string]string{"workspaceId": workspaceID, "conversationId": conversationID, "projectId": projectID})
	var value struct {
		SchemaVersion int    `json:"schemaVersion"`
		Path          string `json:"path"`
	}
	generation, err := service.request(ctx, principal, http.MethodPost, "/internal/v1/session-workspaces/prepare", nil, bytes.NewReader(payload), &value)
	if err != nil {
		return Binding{}, err
	}
	if value.SchemaVersion != 1 {
		return Binding{}, ErrUnavailable
	}
	if value.Path == "" {
		if projectID != "" {
			return Binding{}, ErrUnavailable
		}
		value.Path = path.Join("/workspace/sessions", workspaceID, conversationID)
	}
	return Binding{WorkspaceID: workspaceID, ConversationID: conversationID, Path: value.Path, EnvironmentGeneration: generation}, nil
}

func (service *Service) ListFiles(ctx context.Context, principal iam.Principal, workspaceID, conversationID string, scope Scope) (FileList, error) {
	if err := authorize(principal, workspaceID, conversationID); err != nil || !validScope(scope) {
		if err != nil {
			return FileList{}, err
		}
		return FileList{}, ErrInvalid
	}
	query := url.Values{"workspaceId": {workspaceID}, "conversationId": {conversationID}, "scope": {string(scope)}}
	var result FileList
	if _, err := service.request(ctx, principal, http.MethodGet, "/internal/v1/session-workspaces/files", query, nil, &result); err != nil {
		return FileList{}, err
	}
	if result.Files == nil {
		result.Files = []File{}
	}
	return result, nil
}

func (service *Service) ReadFile(ctx context.Context, principal iam.Principal, workspaceID, conversationID string, scope Scope, filePath string, offset int64, limit int) (FileChunk, error) {
	if err := authorize(principal, workspaceID, conversationID); err != nil {
		return FileChunk{}, err
	}
	if !validScope(scope) || !validFilePath(filePath) || offset < 0 || limit < 1 || limit > MaxReadChunk {
		return FileChunk{}, ErrInvalid
	}
	query := url.Values{"workspaceId": {workspaceID}, "conversationId": {conversationID}, "scope": {string(scope)}, "path": {filePath}, "offset": {strconv.FormatInt(offset, 10)}, "limit": {strconv.Itoa(limit)}}
	var result FileChunk
	if _, err := service.request(ctx, principal, http.MethodGet, "/internal/v1/session-workspaces/file", query, nil, &result); err != nil {
		return FileChunk{}, err
	}
	return result, nil
}

func (service *Service) ListRepositories(ctx context.Context, principal iam.Principal, workspaceID, conversationID string) (RepositoryList, error) {
	if err := authorize(principal, workspaceID, conversationID); err != nil {
		return RepositoryList{}, err
	}
	query := url.Values{"workspaceId": {workspaceID}, "conversationId": {conversationID}}
	var result RepositoryList
	if _, err := service.request(ctx, principal, http.MethodGet, "/internal/v1/session-workspaces/repositories", query, nil, &result); err != nil {
		return RepositoryList{}, err
	}
	if result.Repositories == nil {
		result.Repositories = []Repository{}
	}
	result.CloneProgress = validCloneProgress(result.CloneProgress)
	return result, nil
}

func (service *Service) RepositoryChanges(ctx context.Context, principal iam.Principal, workspaceID, conversationID, repository string) (RepositoryChanges, error) {
	if err := authorize(principal, workspaceID, conversationID); err != nil {
		return RepositoryChanges{}, err
	}
	if !validRepositoryPath(repository) {
		return RepositoryChanges{}, ErrInvalid
	}
	query := url.Values{"workspaceId": {workspaceID}, "conversationId": {conversationID}, "repository": {repository}}
	var result RepositoryChanges
	if _, err := service.request(ctx, principal, http.MethodGet, "/internal/v1/session-workspaces/repository-changes", query, nil, &result); err != nil {
		return RepositoryChanges{}, err
	}
	if result.Files == nil {
		result.Files = []RepositoryFileChange{}
	}
	return result, nil
}

func (service *Service) RepositoryDiff(ctx context.Context, principal iam.Principal, workspaceID, conversationID, repository, filePath string) (RepositoryDiff, error) {
	if err := authorize(principal, workspaceID, conversationID); err != nil {
		return RepositoryDiff{}, err
	}
	if !validRepositoryPath(repository) || !validFilePath(filePath) {
		return RepositoryDiff{}, ErrInvalid
	}
	query := url.Values{"workspaceId": {workspaceID}, "conversationId": {conversationID}, "repository": {repository}, "path": {filePath}}
	var result RepositoryDiff
	// Each side may contain 1 MiB of text. JSON escaping can expand control
	// bytes sixfold, so the normal 2 MiB file-response cap would turn a valid,
	// bounded diff into an unavailable runtime error.
	if _, err := service.requestWithLimit(ctx, principal, http.MethodGet, "/internal/v1/session-workspaces/repository-diff", query, nil, &result, 13<<20); err != nil {
		return RepositoryDiff{}, err
	}
	return result, nil
}

func (service *Service) request(ctx context.Context, principal iam.Principal, method, endpointPath string, query url.Values, body io.Reader, target any) (uint64, error) {
	return service.requestWithLimit(ctx, principal, method, endpointPath, query, body, target, 2<<20)
}

func (service *Service) requestWithLimit(ctx context.Context, principal iam.Principal, method, endpointPath string, query url.Values, body io.Reader, target any, responseLimit int64) (uint64, error) {
	if service.guard != nil {
		var payload []byte
		if body != nil {
			var e error
			payload, e = io.ReadAll(io.LimitReader(body, (12<<20)+1))
			if e != nil || len(payload) > 12<<20 {
				return 0, ErrInvalid
			}
			body = bytes.NewReader(payload)
		}
		if err := service.guard.ValidateWorkspace(ctx, principal, endpointPath, query, payload); err != nil {
			return 0, err
		}
	}
	access, err := service.workspaceRuntime(ctx, principal, query, &body)
	defer access.release()
	if err != nil {
		return 0, err
	}
	endpoint := access.RuntimeEndpoint
	base, err := url.Parse(strings.TrimSpace(endpoint.BaseURL))
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" || endpoint.Generation == 0 {
		return 0, ErrUnavailable
	}
	base.Path, base.RawQuery = endpointPath, query.Encode()
	request, err := http.NewRequestWithContext(ctx, method, base.String(), body)
	if err != nil {
		return 0, ErrInvalid
	}
	setEndpointHeaders(request, principal, endpoint)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := service.client.Do(request)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return decodeWorkspaceResponse(response, endpoint.Generation, target, responseLimit)
}

func decodeWorkspaceResponse(response *http.Response, generation uint64, target any, responseLimit int64) (uint64, error) {
	if response == nil || response.Body == nil {
		return 0, ErrUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		var failure struct {
			Code string `json:"code"`
		}
		_ = json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&failure)
		return 0, runtimeError(response.StatusCode, failure.Code)
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, responseLimit)).Decode(target); err != nil {
		return 0, ErrUnavailable
	}
	return generation, nil
}

func (service *Service) cloneRequestTransport(total string) (*http.Client, clonebudget.Budget, error) {
	if total == "" {
		return service.cloneClient, service.cloneBudget, nil
	}
	budget, err := clonebudget.ParseBudget(total)
	if err != nil {
		return nil, budget, ErrInvalid
	}
	client := *service.cloneClient
	client.Timeout = budget.RequestTimeout()
	return &client, budget, nil
}

func (service *Service) cloneRequest(ctx context.Context, principal iam.Principal, body io.Reader, target any, request RepositoryCloneRequest) error {
	return service.cloneRequestTo(ctx, principal, "/internal/v1/session-workspaces/clone", body, target, request)
}

func (service *Service) cloneRequestTo(ctx context.Context, principal iam.Principal, endpointPath string, body io.Reader, target any, request RepositoryCloneRequest) error {
	client, budget, err := service.cloneRequestTransport(request.BudgetTotal)
	if err != nil {
		return err
	}
	query := url.Values{}
	if request.ProgressID != "" {
		query.Set("cloneId", request.ProgressID)
	}
	body, err = service.cloneRequestBody(ctx, principal, endpointPath, query, body)
	if err != nil {
		return err
	}
	access, err := service.workspaceRuntime(ctx, principal, query, &body)
	defer access.release()
	if err != nil {
		return err
	}
	httpRequest, err := newCloneHTTPRequest(ctx, principal, access, endpointPath, query, body, budget)
	if err != nil {
		return err
	}
	response, err := client.Do(httpRequest)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return ErrCloneTimeout
		}
		return ErrCloneNetwork
	}
	return decodeCloneResponse(response, target)
}
func decodeCloneResponse(response *http.Response, target any) error {
	if response == nil || response.Body == nil {
		return ErrUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		var failure struct {
			Code string `json:"code"`
		}
		_ = json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&failure)
		switch failure.Code {
		case "invalid":
			return ErrInvalid
		case "existing":
			return ErrCloneExisting
		case "authentication":
			return ErrCloneAuthentication
		case "host_key":
			return ErrCloneHostKey
		case "network":
			return ErrCloneNetwork
		case "timeout":
			return ErrCloneTimeout
		case "failed":
			return ErrCloneFailed
		default:
			return ErrUnavailable
		}
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 2<<20)).Decode(target); err != nil {
		return ErrUnavailable
	}
	return nil
}

func authorize(principal iam.Principal, workspaceID, conversationID string) error {
	if strings.TrimSpace(principal.SubjectID) == "" || !principal.CanAccessWorkspace(workspaceID) {
		return ErrForbidden
	}
	if !validIdentifier(workspaceID) || !validIdentifier(conversationID) {
		return ErrInvalid
	}
	return nil
}

func validScope(scope Scope) bool {
	return scope == ScopeProject || scope == ScopeInputs || scope == ScopeRepositories || scope == ScopeArtifacts
}

func validRepositoryPath(value string) bool {
	return len(value) <= 4096 && validFilePath(value) && !strings.ContainsAny(value, "\r\n")
}

func validIdentifier(value string) bool {
	if value == "" || value != strings.TrimSpace(value) || len(value) > 128 || value == "." || value == ".." {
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

func validFilePath(value string) bool {
	cleaned := path.Clean(value)
	return value != "" && value == cleaned && cleaned != "." && cleaned != ".." && !strings.HasPrefix(cleaned, "../") && !strings.HasPrefix(cleaned, "/") && !strings.ContainsRune(value, '\x00')
}

func validCloneURL(value string) bool {
	if value == "" || value != strings.TrimSpace(value) || len(value) > 4096 || strings.ContainsAny(value, "\x00\r\n\\") {
		return false
	}
	if strings.Contains(value, "://") {
		parsed, err := url.Parse(value)
		if err != nil || parsed.Host == "" || parsed.Path == "" || parsed.Path == "/" || parsed.Fragment != "" || parsed.RawQuery != "" {
			return false
		}
		switch parsed.Scheme {
		case "http", "https":
			return parsed.User == nil
		case "ssh":
			if parsed.User == nil {
				return true
			}
			_, hasPassword := parsed.User.Password()
			return !hasPassword
		default:
			return false
		}
	}
	// Git's SCP-like SSH form: [user@]host:path. It intentionally excludes
	// local paths, Windows drive paths, and values carrying URL credentials.
	colon := strings.IndexByte(value, ':')
	if colon <= 0 || colon == len(value)-1 || strings.Contains(value[:colon], "/") || strings.HasPrefix(value[colon+1:], "/") || strings.Contains(value[colon+1:], "@") {
		return false
	}
	host := value[:colon]
	if strings.ContainsAny(host, " \t") {
		return false
	}
	if at := strings.LastIndexByte(host, '@'); at >= 0 {
		return at > 0 && at < len(host)-1 && !strings.Contains(host[:at], ":")
	}
	return host != "." && host != ".."
}

func validCloneResultPath(value string) bool {
	return strings.HasPrefix(value, "repositories/") && strings.TrimPrefix(value, "repositories/") != "" && validFilePath(value)
}
