// Package larkcli 仅绑定当前用户执行与官方 CLI 的临时授权代理。
package larkcli

import (
	"context"
	"errors"
	"net/http"
	"time"

	enterprise "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/clibroker"
	cliapi "github.com/SkyMythos-ai/fusion-harness/libraries/im/larkcli"
)

type CredentialService interface {
	ListLarkCLIConnections(context.Context, enterprise.Principal, string) ([]enterprise.LarkCLIConnection, error)
	WithLarkCLICredential(context.Context, enterprise.Principal, enterprise.LarkCLIRequest, func(enterprise.LarkCLIAccess) error) error
}

// RequestClient 由组合根注入固定域名的供应商代理；领域不构造具体插件。
type RequestClient interface {
	Do(context.Context, cliapi.Access, *http.Request) (cliapi.Response, error)
}

type Scope struct {
	WorkspaceID, ExecutionID, GroupChatID, ProviderID, ExternalTenantID string
	// ConnectionID 非空时只签发明确选择的本人连接，不回退到其他授权。
	ConnectionID            string
	Shared                  bool
	OnAuthorizationRequired func(context.Context, clibroker.AuthorizationRequired) error
}

// SameAudience 复验全部执行与受众身份；恢复通知回调不参与授权身份比较。
func (s Scope) SameAudience(other Scope) bool {
	return s.WorkspaceID == other.WorkspaceID && s.ExecutionID == other.ExecutionID &&
		s.GroupChatID == other.GroupChatID && s.ProviderID == other.ProviderID &&
		s.ExternalTenantID == other.ExternalTenantID && s.ConnectionID == other.ConnectionID && s.Shared == other.Shared
}

type Resolver struct {
	Connector CredentialService
	Registry  *clibroker.Registry
	Client    RequestClient
}

// Open 只为本人、已核验执行签发租约；每次 HTTP 请求重新 authorize 和取当前 UAT。
// 无可用授权返回空集合，close 始终可调用；租约不持久化，结束后不能用于下一 Turn。
func (r *Resolver) Open(ctx context.Context, p iam.Principal, scope Scope, authorize func(context.Context) error) ([]agentbotv1.LarkCLIConnection, func(), error) {
	noop := func() {}
	if !r.validOpen(ctx, p, scope, authorize) {
		return nil, noop, enterprise.ErrForbidden
	}

	if err := authorize(ctx); err != nil {
		return nil, noop, err
	}
	principal := actor(p, scope.WorkspaceID)
	rows, err := r.Connector.ListLarkCLIConnections(ctx, principal, scope.WorkspaceID)
	if err != nil {
		return nil, noop, err
	}
	connections := projectConnections(rows, scope)
	if len(connections) == 0 {
		if scope.ConnectionID != "" {
			return nil, noop, enterprise.ErrForbidden
		}
		return nil, noop, nil
	}
	return r.Registry.Open(ctx, connections, r.handler(principal, scope, authorize))
}

// OpenExecution 为异步执行保留有界租约；每次请求实时鉴权，终态轮询回收注册记录。
func (r *Resolver) OpenExecution(ctx context.Context, p iam.Principal, scope Scope, timeout time.Duration, authorize func(context.Context) error) ([]agentbotv1.LarkCLIConnection, func(), error) {
	if ctx == nil || timeout <= 0 || timeout > 24*time.Hour {
		return nil, func() {}, enterprise.ErrForbidden
	}
	leaseCtx, cancel := context.WithTimeout(ctx, timeout)
	connections, closeLease, err := r.Open(leaseCtx, p, scope, authorize)
	if err != nil || len(connections) == 0 {
		if closeLease != nil {
			closeLease()
		}
		cancel()
		return connections, func() {}, err
	}
	go watchExecution(leaseCtx, cancel, closeLease, authorize)
	return connections, func() { cancel(); closeLease() }, nil
}

func watchExecution(ctx context.Context, cancel context.CancelFunc, closeLease func(), authorize func(context.Context) error) {
	defer cancel()
	defer closeLease()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			checkCtx, checkCancel := context.WithTimeout(ctx, 3*time.Second)
			err := authorize(checkCtx)
			checkCancel()
			if err != nil {
				return
			}
		}
	}
}

func (r *Resolver) handler(p enterprise.Principal, scope Scope, authorize func(context.Context) error) clibroker.Handler {
	client := r.Client
	notifications := &authorizationNotifications{gate: make(chan struct{}, 1), delivered: make(map[string]bool)}

	return func(ctx context.Context, id string, w http.ResponseWriter, request *http.Request) {
		if request.URL.Path == clibroker.AuthorizationRequiredPath {
			r.authorizationRequired(ctx, p, scope, authorize, id, w, request, notifications)
			return
		}
		if err := authorize(ctx); err != nil {
			http.Error(w, "CLI execution is no longer authorized", http.StatusForbidden)
			return
		}
		var response cliapi.Response
		err := r.Connector.WithLarkCLICredential(ctx, p, enterprise.LarkCLIRequest{WorkspaceID: scope.WorkspaceID, ConnectionID: id}, func(access enterprise.LarkCLIAccess) error {
			if scope.Shared && (access.Provider != scope.ProviderID || access.ExternalTenantID != scope.ExternalTenantID) {
				return enterprise.ErrForbidden
			}
			var err error
			response, err = client.Do(ctx, cliapi.Access{Provider: access.Provider, Token: access.UserAccessToken, Shared: scope.Shared, GroupChatID: scope.GroupChatID}, request)
			return err
		})
		if err == nil {
			err = authorize(ctx)
		}
		if err != nil {
			if reportErr := r.reportCredentialAuthorization(ctx, p, scope, authorize, id, err, notifications); reportErr != nil {
				http.Error(w, "authorization recovery could not be recorded", http.StatusServiceUnavailable)
				return
			}
			writeError(w, err)
			return
		}
		writeResponse(w, response)
	}
}

func writeError(w http.ResponseWriter, err error) {
	status := http.StatusForbidden
	if errors.Is(err, cliapi.ErrUnavailable) {
		status = http.StatusBadGateway
	}
	http.Error(w, "Lark CLI request rejected; check current authorization and execution scope", status)
}

func actor(p iam.Principal, workspace string) enterprise.Principal {
	out := enterprise.Principal{SubjectID: p.SubjectID, WorkspaceIDs: []string{workspace}, WorkspaceOrganizations: map[string]string{}}
	for _, m := range p.Memberships {
		if m.WorkspaceID == workspace {
			out.WorkspaceOrganizations[workspace] = m.OrganizationID
			out.OrganizationIDs = append(out.OrganizationIDs, m.OrganizationID)
		}
	}
	return out
}

func (r *Resolver) validOpen(ctx context.Context, p iam.Principal, scope Scope, authorize func(context.Context) error) bool {
	if r == nil || r.Connector == nil || r.Registry == nil || r.Client == nil || ctx == nil || authorize == nil {
		return false
	}
	return ctx.Err() == nil && validPrincipal(p, scope) && validAudience(scope)
}
func validPrincipal(p iam.Principal, scope Scope) bool {
	return p.SubjectID != "" && !p.IsService() && p.CanAccessWorkspace(scope.WorkspaceID) && scope.ExecutionID != ""
}
func validAudience(scope Scope) bool {
	return !scope.Shared || scope.GroupChatID != "" && scope.ExternalTenantID != "" && (scope.ProviderID == "lark" || scope.ProviderID == "feishu")
}
func projectConnections(rows []enterprise.LarkCLIConnection, scope Scope) []agentbotv1.LarkCLIConnection {
	connections := []agentbotv1.LarkCLIConnection{}
	for _, row := range rows {
		if !row.Ready || scope.ConnectionID != "" && row.ID != scope.ConnectionID || scope.Shared && (row.Provider != scope.ProviderID || row.ExternalTenantID != scope.ExternalTenantID) {
			continue
		}
		connections = append(connections, agentbotv1.LarkCLIConnection{ID: row.ID, Provider: row.Provider, AppID: row.AppID, ExternalSubject: row.ExternalSubject, ExternalTenantID: row.ExternalTenantID, GrantedScopes: row.GrantedScopes})
	}
	return connections
}

func writeResponse(w http.ResponseWriter, response cliapi.Response) {
	for key, values := range response.Header {
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
	w.WriteHeader(response.Status)
	_, _ = w.Write(response.Body)
}

// ValidateSelection 仅检查当前主体明确选择的连接元数据，不刷新或读取凭据。
func ValidateSelection(ctx context.Context, service CredentialService, p iam.Principal, workspace, selected string) error {
	if service == nil || !validPrincipal(p, Scope{WorkspaceID: workspace, ExecutionID: "selection"}) {
		return enterprise.ErrForbidden
	}
	rows, err := service.ListLarkCLIConnections(ctx, actor(p, workspace), workspace)
	if err != nil {
		return err
	}
	if len(projectConnections(rows, Scope{ConnectionID: selected})) != 1 {
		return enterprise.ErrForbidden
	}
	return nil
}
