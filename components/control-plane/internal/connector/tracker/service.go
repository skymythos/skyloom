package trackerconnector

import (
	"context"
	"errors"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

// Registry 是 tracker connector 的应用服务：管理员维护部署级定义，登录用户
// 维护自己的加密凭据，读取 Issue 时组合当前用户凭据与 provider 适配器。
// 它不持有请求级状态，可被多个 HTTP handler 并发调用；持久化 CAS 与
// KeyProvider 负责跨进程一致性。
type Registry struct {
	repository Repository
	keys       llmgateway.KeyProvider
	client     HTTPClient
	oauth      OAuthSettings
	providers  map[Provider]ProviderAdapter
	now        func() time.Time
}

// ServiceOption 调整 Registry 的可替换依赖；仅用于装配与测试。
type ServiceOption func(*Registry)

// WithHTTPClient 替换所有 provider 适配器使用的 HTTP 客户端。传 nil 时保持
// 默认客户端，避免把“未配置”解释为无超时客户端。
//
// 输入：带超时的生产客户端或 httptest.Server.Client()。
// 输出：后续 GetRemoteIssue 请求使用该客户端；不改变已持久化的定义/凭据。
func WithHTTPClient(client HTTPClient) ServiceOption {
	return func(registry *Registry) {
		if client == nil {
			return
		}
		registry.client = client
		registry.rebuildProviders()
	}
}

// NewService 装配 tracker connector 服务。keys 用于包裹凭据 DEK：只做启动
// seed 或目录读取时可以传 nil，凭据读写路径在 keys 缺失时返回
// ErrSecretUnavailable，而不是 panic。
//
// 输入：repository 必填；options 可替换 HTTP 客户端。
// 输出：可并发使用的 Registry；providers 由默认适配器（当前只有 Linear）装配。
func NewService(repository Repository, keys llmgateway.KeyProvider, options ...ServiceOption) *Registry {
	registry := &Registry{
		repository: repository,
		keys:       keys,
		client:     defaultHTTPClient(),
		oauth:      defaultOAuthSettings(),
		now:        time.Now,
	}
	registry.rebuildProviders()
	for _, option := range options {
		option(registry)
	}
	return registry
}

// Bootstrap 确保部署级 connector 存在，且不覆盖管理员已保存的定义。
//
// 输入：connector 为期望的 seed 定义；若同 ID 已存在（任意 revision）则直接
// 返回 nil。输出：不存在时创建 revision=1 的定义；并发创建冲突时视为成功
// （另一方已写入），其余错误原样返回。
func (r *Registry) Bootstrap(ctx context.Context, connector Connector) error {
	if _, err := r.repository.GetConnector(ctx, connector.ID); err == nil {
		return nil
	} else if !errors.Is(err, ErrNotFound) {
		return err
	}
	canonical, err := r.canonicalConnector(connector)
	if err != nil {
		return err
	}
	_, err = r.repository.SaveConnector(ctx, canonical, 0)
	if errors.Is(err, ErrRevisionConflict) {
		return nil
	}
	return err
}

// BootstrapDefaults 写入默认禁用的内置 tracker 定义（linear），create-only 且幂等；
// 重复启动不会覆盖管理员改过的名称、地址、启用状态或 revision。
func (r *Registry) BootstrapDefaults(ctx context.Context) error {
	return r.Bootstrap(ctx, Connector{
		ID:         "linear",
		Name:       "Linear",
		Provider:   ProviderLinear,
		BaseURL:    linearDefaultBaseURL,
		APIBaseURL: linearDefaultAPIBaseURL,
		Enabled:    false,
	})
}

// Save 保存管理员提交的部署级定义；只有 system admin 可以调用。
//
// 输入：request.ExpectedRevision=0 表示新建，否则必须等于当前 revision。
// 输出：规范化后的新定义（revision 递增）；权限不足返回 ErrForbidden，
// 字段非法返回 ErrInvalid，revision 过期返回 ErrRevisionConflict。
func (r *Registry) Save(ctx context.Context, request SaveRequest) (Connector, error) {
	if err := requireAdmin(ctx); err != nil {
		return Connector{}, err
	}
	connector, err := r.canonicalConnector(request.Connector)
	if err != nil {
		return Connector{}, err
	}
	return r.repository.SaveConnector(ctx, connector, request.ExpectedRevision)
}

// ListAdmin 返回全部部署级定义（含 disabled），只有 system admin 可以调用。
func (r *Registry) ListAdmin(ctx context.Context) ([]Connector, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	return r.repository.ListConnectors(ctx)
}

// ListAvailable 返回登录用户可见的 connector 目录，只包含 enabled 的站点；
// 未认证调用返回 ErrForbidden。
func (r *Registry) ListAvailable(ctx context.Context) ([]AvailableConnector, error) {
	if _, err := currentUser(ctx); err != nil {
		return nil, err
	}
	connectors, err := r.repository.ListConnectors(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]AvailableConnector, 0, len(connectors))
	for _, connector := range connectors {
		if connector.Enabled {
			out = append(out, AvailableConnector(connector))
		}
	}
	return out, nil
}

// currentUser 返回已认证用户的 ID；身份由 transport 中间件写入 context。
func currentUser(ctx context.Context) (string, error) {
	principal, ok := identity.PrincipalFromContext(ctx)
	if !ok || principal.SubjectID == "" {
		return "", ErrForbidden
	}
	return principal.SubjectID, nil
}

// currentWorkspaceUser 返回已认证用户，并要求其能访问 workspaceID。P5b 的
// transport 也会用 authz.RequireWorkspace 校验；域层再校验一次，避免绕过 HTTP
// 直接调用 OAuth 方法时按任意 workspace 写入/读取授权。
func currentWorkspaceUser(ctx context.Context, workspaceID string) (string, error) {
	principal, ok := identity.PrincipalFromContext(ctx)
	if !ok || principal.SubjectID == "" || !principal.CanAccessWorkspace(workspaceID) {
		return "", ErrForbidden
	}
	return principal.SubjectID, nil
}

// requireAdmin 校验 system admin（platform admin/operations 由 HasRole 归一
// 视为具备 system admin 能力，与 git connector 的管理门槛一致）。
func requireAdmin(ctx context.Context) error {
	principal, ok := identity.PrincipalFromContext(ctx)
	if !ok || !principal.HasRole(identity.RoleSystemAdmin) {
		return ErrForbidden
	}
	return nil
}
