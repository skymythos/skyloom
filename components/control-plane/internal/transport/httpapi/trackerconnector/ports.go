// Package trackerconnectorhttp 暴露 tracker Connector（Linear）的成员目录、
// 个人凭据与管理员定义 HTTP API。它依赖域端口，不直接访问存储；认证由
// bootstrap 挂载的中间件完成，principal 只来自该中间件。
package trackerconnectorhttp

import (
	"context"

	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
)

// TrackerConnector 是 tracker Connector 域的 HTTP 端口。bootstrap 传入
// *trackerconnector.Registry；测试传入内存实现。非 nil 依赖缺失时 handler
// 对每个操作返回 503，而不是 panic。
type TrackerConnector interface {
	ListAvailable(context.Context) ([]trackerconnector.AvailableConnector, error)
	StatusCurrent(context.Context, string) ([]trackerconnector.CredentialStatus, error)
	SetCurrent(context.Context, trackerconnector.SetCredentialRequest) (trackerconnector.CredentialStatus, error)
	DeleteCurrent(context.Context, trackerconnector.DeleteCredentialRequest) (trackerconnector.CredentialStatus, error)
	GetRemoteIssue(context.Context, string, string) (trackerconnector.RemoteIssue, error)
	// GetRemoteIssueForWorkspace 是 Jira OAuth 与 Linear API key 共用的读取入口：
	// workspaceID 决定 Jira 授权归属，Linear 忽略该参数。
	GetRemoteIssueForWorkspace(context.Context, string, string, string) (trackerconnector.RemoteIssue, error)
	ListAdmin(context.Context) ([]trackerconnector.Connector, error)
	Save(context.Context, trackerconnector.SaveRequest) (trackerconnector.Connector, error)

	// Jira OAuth 2.0 (3LO)：部署级 app 配置、成员授权与公共 callback。
	SaveOAuthConfig(context.Context, trackerconnector.SaveOAuthConfigRequest) (trackerconnector.OAuthConfigStatus, error)
	OAuthConfigStatus(context.Context, string) (trackerconnector.OAuthConfigStatus, error)
	BeginAuthorization(context.Context, string, string, string) (trackerconnector.AuthorizationBegin, error)
	FinishAuthorizationCallback(context.Context, string, string) (trackerconnector.OAuthCallbackResult, error)
	GrantStatus(context.Context, string, string) (trackerconnector.OAuthGrantStatus, error)
	RefreshGrant(context.Context, string, string) (trackerconnector.OAuthGrantStatus, error)
	RevokeGrant(context.Context, string, string, uint64) error
}

// remoteIssueView 是 issue 查询的响应投影：只暴露任务创建需要的只读元数据，
// 不含 description（需求快照由后续 resolver 在服务端读取）与任何凭据。
type remoteIssueView struct {
	ConnectorID string                    `json:"connectorId"`
	Provider    trackerconnector.Provider `json:"provider"`
	Repository  string                    `json:"repository"`
	Key         string                    `json:"key"`
	Title       string                    `json:"title"`
	WebURL      string                    `json:"webUrl"`
	State       string                    `json:"state"`
}

// issueView 把域对象裁剪为固定字段；Description 不越出 transport 层。
func issueView(issue trackerconnector.RemoteIssue) remoteIssueView {
	return remoteIssueView{
		ConnectorID: issue.ConnectorID,
		Provider:    issue.Provider,
		Repository:  issue.Repository,
		Key:         issue.Key,
		Title:       issue.Title,
		WebURL:      issue.WebURL,
		State:       issue.State,
	}
}
