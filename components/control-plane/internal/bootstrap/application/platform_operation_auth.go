package application

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/idempotency"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/operation"
)

type platformOperationPrincipals interface {
	ResolveActivePrincipal(context.Context, string) (iam.Principal, error)
}

// platformOperationBridge 只由本进程装配和已认证渠道持有。每个实例拥有独立上下文键，
// 外部请求不能通过 HTTP header、预存 Principal 或另一个桥的标记获得内部派发身份。
type platformOperationBridge struct {
	mu         sync.RWMutex
	principals platformOperationPrincipals
	catalog    *operation.Catalog
	invoker    *operation.Invoker
}

type platformOperationContextKey struct{ bridge *platformOperationBridge }
type platformOperationActor struct{ userID string }

func newPlatformOperationBridge() *platformOperationBridge { return &platformOperationBridge{} }

// Bind 仅在 HTTP 装配时绑定一次真实 mux 和命令回执存储；错误阻断启动。
func (bridge *platformOperationBridge) Bind(mux *http.ServeMux, principals platformOperationPrincipals, store idempotency.Store) error {
	if bridge == nil || mux == nil || principals == nil || store == nil {
		return operation.ErrInvalidOperation
	}
	bridge.mu.Lock()
	defer bridge.mu.Unlock()
	if bridge.invoker != nil {
		return operation.ErrInvalidOperation
	}
	catalog, err := operation.NewCatalog()
	if err != nil {
		return err
	}
	invoker, err := operation.NewInvoker(catalog, mux, principals, store, func(ctx context.Context, userID string) context.Context {
		return context.WithValue(ctx, platformOperationContextKey{bridge}, platformOperationActor{userID})
	})
	if err != nil {
		return err
	}
	bridge.principals, bridge.catalog, bridge.invoker = principals, catalog, invoker
	return nil
}

// Authenticator 仅为这一装配实例识别可信的内部派发。普通请求始终交原认证器处理。
func (bridge *platformOperationBridge) Authenticator(original controlPlaneAuthenticator) controlPlaneAuthenticator {
	if bridge == nil || original == nil {
		return original
	}
	return platformOperationAuthenticator{controlPlaneAuthenticator: original, bridge: bridge}
}

type platformOperationAuthenticator struct {
	controlPlaneAuthenticator
	bridge *platformOperationBridge
}

func (auth platformOperationAuthenticator) Middleware(next http.Handler) http.Handler {
	external := auth.controlPlaneAuthenticator.Middleware(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		actor, internal := r.Context().Value(platformOperationContextKey{auth.bridge}).(platformOperationActor)
		if !internal {
			external.ServeHTTP(w, r)
			return
		}
		auth.bridge.mu.RLock()
		principals := auth.bridge.principals
		auth.bridge.mu.RUnlock()
		if principals == nil {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		principal, err := principals.ResolveActivePrincipal(r.Context(), actor.userID)
		if err != nil || principal.SubjectID != actor.userID || principal.Status != iam.UserActive || principal.IsService() {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r.WithContext(iam.WithPrincipal(r.Context(), principal)))
	})
}

func (bridge *platformOperationBridge) current(ctx context.Context, userID string) (*operation.Catalog, *operation.Invoker, iam.Principal, bool) {
	if bridge == nil {
		return nil, nil, iam.Principal{}, false
	}
	bridge.mu.RLock()
	principals, catalog, invoker := bridge.principals, bridge.catalog, bridge.invoker
	bridge.mu.RUnlock()
	if principals == nil || catalog == nil || invoker == nil {
		return nil, nil, iam.Principal{}, false
	}
	principal, err := principals.ResolveActivePrincipal(ctx, userID)
	return catalog, invoker, principal, err == nil && userID != "" && principal.SubjectID == userID && principal.Status == iam.UserActive && !principal.IsService()
}

// Search 返回平台功能目录而非资源数据；目录不代替调用时原 API 的权限校验。
func (bridge *platformOperationBridge) Search(ctx context.Context, userID, query string, limit int) (json.RawMessage, error) {
	catalog, _, principal, ok := bridge.current(ctx, userID)
	if !ok {
		return platformBridgeFailure("forbidden", "当前本人身份或操作目录不可用。"), nil
	}
	if len(query) > 2000 {
		return platformBridgeFailure("invalid_request", "搜索文字超过支持长度。"), nil
	}
	operations := catalog.SearchAllowed(query, limit, func(definition operation.Definition) bool {
		return platformOperationVisible(principal, definition)
	})
	raw, err := json.Marshal(map[string]any{"operations": operations, "count": len(operations), "authorization": "operation_contract_only; current API authorization is checked when invoked"})
	return raw, err
}

// Describe 返回可执行参数和协议限制；不要求用户先选择 Workspace 或开发机。
func (bridge *platformOperationBridge) Describe(ctx context.Context, userID, operationID string) (json.RawMessage, error) {
	catalog, _, principal, ok := bridge.current(ctx, userID)
	if !ok {
		return platformBridgeFailure("forbidden", "当前本人身份或操作目录不可用。"), nil
	}
	raw, exists := catalog.DescribeAllowed(strings.TrimSpace(operationID), func(definition operation.Definition) bool {
		return platformOperationVisible(principal, definition)
	})
	if !exists {
		return platformBridgeFailure("not_found", "未找到该平台操作。"), nil
	}
	return raw, nil
}

// Invoke 逐次恢复当前发言者，再经同一 handler 的身份与领域授权执行。
func (bridge *platformOperationBridge) Invoke(ctx context.Context, userID, requestID, operationID string, query map[string]any, body json.RawMessage) (json.RawMessage, error) {
	_, invoker, _, ok := bridge.current(ctx, userID)
	if !ok {
		raw, _ := json.Marshal(map[string]any{"status": "forbidden", "readOnly": false, "message": "当前本人身份或操作目录不可用。"})
		return raw, nil
	}
	return invoker.Invoke(ctx, userID, requestID, operationID, query, body)
}

func platformOperationVisible(principal iam.Principal, definition operation.Definition) bool {
	return principal.CanOperatePlatform() || !strings.HasPrefix(definition.Path, "/api/v1/embedding-")
}

func platformBridgeFailure(status, message string) json.RawMessage {
	raw, _ := json.Marshal(map[string]string{"status": status, "message": message})
	return raw
}
