package agentsservice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// WorkerEndpoint 是一个 Run Sandbox 中 Worker 的地址和 Bearer 令牌。
type WorkerEndpoint struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

// RemoteWorker 用 HTTP 调用 Worker。SandboxWorker 为每次调用构造它，Endpoints 只有 Run 当前 Sandbox 的地址。
type RemoteWorker struct {
	Endpoints map[string]WorkerEndpoint
	Client    *http.Client
}

func (r *RemoteWorker) call(ctx context.Context, workspace, method, path string, body any) (automation.Run, error) {
	return callJSON[automation.Run](ctx, r, workspace, method, path, body)
}

// callJSON 以 Bearer 令牌调用工作区的 Worker，并把 2xx 响应解码为 T。
func callJSON[T any](ctx context.Context, r *RemoteWorker, workspace, method, path string, body any) (T, error) {
	var zero T
	endpoint, ok := r.Endpoints[workspace]
	if !ok {
		return zero, ErrUnavailable
	}
	var content io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return zero, ErrInvalid
		}
		content = bytes.NewReader(raw)
	}
	request, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(endpoint.URL, "/")+path, content)
	if err != nil {
		return zero, ErrInvalid
	}
	request.Header.Set("Authorization", "Bearer "+endpoint.Token)
	request.Header.Set("Content-Type", "application/json")
	response, err := r.Client.Do(request)
	if err != nil {
		return zero, ErrUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return zero, workerRejection(workerStatusError(response.StatusCode), response.Body)
	}
	var value T
	if err = json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(&value); err != nil {
		return zero, ErrUnavailable
	}
	return value, nil
}

// workerStatusError 把 Worker 的非 2xx 状态码映射为服务错误。
func workerStatusError(status int) error {
	switch status {
	case 400:
		return ErrInvalid
	case 401, 403:
		return ErrForbidden
	case 404:
		return ErrNotFound
	case 409:
		return ErrConflict
	}
	return ErrUnavailable
}

// workerRejected 带有 Worker 拒绝时返回的说明。Worker 只返回错误的 Message，不含原因链和凭据。
type workerRejected struct {
	kind   error
	detail string
}

func (e *workerRejected) Error() string { return e.kind.Error() + ": " + e.detail }
func (e *workerRejected) Unwrap() error { return e.kind }

// workerRejection 读取 Worker 响应正文的第一行（最多 200 字节）作为说明。没有说明时返回 kind。
func workerRejection(kind error, body io.Reader) error {
	raw, _ := io.ReadAll(io.LimitReader(body, 200))
	detail, _, _ := strings.Cut(strings.TrimSpace(string(raw)), "\n")
	if detail == "" || errors.Is(kind, ErrUnavailable) {
		return kind
	}
	return &workerRejected{kind: kind, detail: detail}
}

func (r *RemoteWorker) Start(ctx context.Context, request automation.ExecuteRequest) (automation.Run, error) {
	return r.call(ctx, request.Revision.Definition.WorkspaceID, "POST", "/automation/runs", request)
}
func (r *RemoteWorker) Get(ctx context.Context, workspace, id string) (automation.Run, error) {
	return r.call(ctx, workspace, "GET", "/automation/runs/"+url.PathEscape(id)+"?workspaceId="+url.QueryEscape(workspace), nil)
}
func (r *RemoteWorker) Cancel(ctx context.Context, workspace, id string) (automation.Run, error) {
	return r.call(ctx, workspace, "DELETE", "/automation/runs/"+url.PathEscape(id)+"?workspaceId="+url.QueryEscape(workspace), nil)
}

func (r *RemoteWorker) Recover(ctx context.Context, request automation.ExecuteRequest) (automation.Run, error) {
	return r.call(ctx, request.Revision.Definition.WorkspaceID, "POST", "/automation/runs/"+url.PathEscape(request.RunID)+"/recover", request)
}

// ExportJournal 读取 Worker 中 waiting 或终态 Run 的完整 journal。
func (r *RemoteWorker) ExportJournal(ctx context.Context, workspace, id string) (automation.RunJournal, error) {
	return callJSON[automation.RunJournal](ctx, r, workspace, http.MethodGet, automation.RunJournalPath(url.PathEscape(id))+"?workspaceId="+url.QueryEscape(workspace), nil)
}

// ImportJournal 把 journal 写入它所属工作区的 Worker，返回导入后的 Run。
func (r *RemoteWorker) ImportJournal(ctx context.Context, journal automation.RunJournal) (automation.Run, error) {
	workspace := journal.Run.WorkspaceID
	return r.call(ctx, workspace, http.MethodPut, automation.RunJournalPath(url.PathEscape(journal.Run.RunID))+"?workspaceId="+url.QueryEscape(workspace), journal)
}

// Info 读取工作区 Worker 的执行信息，发布时用它检查 CLI 包的平台。
func (r *RemoteWorker) Info(ctx context.Context, workspace string) (automation.WorkerInfo, error) {
	return callJSON[automation.WorkerInfo](ctx, r, workspace, "GET", automation.WorkerInfoPath, nil)
}

// WorkerModel 是工作区可以使用的一个模型。Key 是节点 Model 字段的合法值。
type WorkerModel struct {
	Key          string `json:"key"`
	ModelID      string `json:"modelId"`
	PricingKnown bool   `json:"pricingKnown"`
}

// ModelCatalog 列出工作区可以使用的模型：平台 LLM 网关中有这个工作区的密钥或平台密钥的模型。
// 它不检查调用方权限。
type ModelCatalog interface {
	ListWorkspaceModels(ctx context.Context, workspace string) ([]WorkerModel, error)
}

// WorkerModels 列出工作区可以使用的模型，调用方需要读权限。它不调用 Worker，
// 所以没有 Worker 时也能列出模型。结果在进程内缓存 60 秒，失败不缓存。
// 没有配置模型目录时返回 ErrUnavailable。
func (s *Service) WorkerModels(ctx context.Context, p iam.Principal, workspace string) ([]WorkerModel, error) {
	if !allowed(p, workspace, false) {
		return nil, ErrForbidden
	}
	if s.ModelCatalog == nil {
		return nil, ErrUnavailable
	}
	return s.modelCache().get(ctx, workspace, func(ctx context.Context) ([]WorkerModel, error) {
		return s.ModelCatalog.ListWorkspaceModels(ctx, workspace)
	})
}

// validWorkerURL 只接受不带凭据、查询、片段和路径的源地址；明文 HTTP 只用于可信主机。
func validWorkerURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return false
	}
	return u.Scheme == "https" || (u.Scheme == "http" && trustedPlaintextHost(u.Hostname()))
}

// trustedPlaintextHost reports whether the Worker Bearer token may travel to
// this host without TLS. Loopback is one process boundary; a Kubernetes
// Service DNS name never leaves the Pod network, which is the same trust
// boundary the Control Plane already uses for the Sandbox Gateway relay and
// its own internal base URL. Everything else must use TLS.
func trustedPlaintextHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "127.0.0.1" || host == "localhost" || host == "::1" {
		return true
	}
	return strings.HasSuffix(host, ".svc") || strings.HasSuffix(host, ".svc.cluster.local")
}
