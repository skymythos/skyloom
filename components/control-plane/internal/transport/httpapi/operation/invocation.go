package operation

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/idempotency"
)

const maxInvocationResponse = 256 << 10

// PrincipalResolver 每次调用都恢复当前本人身份，不接受工具参数提供的 Principal。
type PrincipalResolver interface {
	ResolveActivePrincipal(context.Context, string) (iam.Principal, error)
}

// Invoker 在同一进程派发已有 HTTP API。绑定上下文只由装配层持有，不存在网络代理出口。
type Invoker struct {
	catalog    *Catalog
	handler    http.Handler
	principals PrincipalResolver
	store      idempotency.Store
	bindActor  func(context.Context, string) context.Context
}

// NewInvoker 绑定目录、实时身份和持久命令回执；store 必须由生产装配提供。
func NewInvoker(catalog *Catalog, handler http.Handler, principals PrincipalResolver, store idempotency.Store, bindActor func(context.Context, string) context.Context) (*Invoker, error) {
	if catalog == nil || handler == nil || principals == nil || store == nil || bindActor == nil {
		return nil, ErrInvalidOperation
	}
	return &Invoker{catalog: catalog, handler: handler, principals: principals, store: store, bindActor: bindActor}, nil
}

// invocationPlan 固定一次操作的服务端合同、已验证输入及写命令标识。
type invocationPlan struct {
	definition Definition
	query      url.Values
	body       []byte
	command    idempotency.Identity
	digest     string
}

// Invoke 的 userID 来自渠道已认证发言者；requestID 在消息持久受理时冻结。
// 只读操作每次重新执行原授权；写操作先持久去重，回执不包含资源正文。
func (invoker *Invoker) Invoke(ctx context.Context, userID, requestID, operationID string, query map[string]any, body json.RawMessage) (json.RawMessage, error) {
	definition := invoker.catalog.operations[operationID].definition
	principal, authorized := invoker.currentPrincipal(ctx, userID)
	if !authorized {
		return outcome(operationID, definition.ReadOnly, "forbidden", http.StatusForbidden, nil, "当前用户身份已不可用。"), nil
	}
	plan, rejected := invoker.prepareInvocation(principal, requestID, operationID, query, body)
	if rejected != nil {
		return rejected, nil
	}
	if stored := plan.begin(ctx, invoker.store); stored != nil {
		return stored, nil
	}
	request, rejected := plan.request(ctx, userID, invoker.bindActor)
	if rejected != nil {
		return rejected, nil
	}
	capture := &invocationRecorder{header: make(http.Header), status: http.StatusOK}
	invoker.handler.ServeHTTP(capture, request)
	result := plan.response(capture, ctx.Err(), query)
	return plan.complete(ctx, invoker.store, result), nil
}

func (invoker *Invoker) currentPrincipal(ctx context.Context, userID string) (iam.Principal, bool) {
	principal, err := invoker.principals.ResolveActivePrincipal(ctx, userID)
	return principal, err == nil && userID != "" && principal.SubjectID == userID && principal.Status == iam.UserActive && !principal.IsService()
}

func (invoker *Invoker) prepareInvocation(principal iam.Principal, requestID, operationID string, query map[string]any, body json.RawMessage) (invocationPlan, json.RawMessage) {
	definition, values, canonical, err := invoker.catalog.Prepare(operationID, query, body)
	plan := invocationPlan{definition: definition, query: values, body: canonical}
	if err != nil {
		return plan, invalidInvocation(operationID, definition)
	}
	if !definition.ReadOnly {
		rejected := plan.bindCommand(principal, requestID)
		return plan, rejected
	}
	return plan, nil
}

func invalidInvocation(operationID string, definition Definition) json.RawMessage {
	if definition.OperationID != "" && !definition.Executable {
		return outcome(operationID, definition.ReadOnly, "protocol_unsupported", http.StatusBadRequest, nil, "该操作需要原有浏览器、回调、流式或文件协议；这是调用协议限制，未改变用户的业务权限。")
	}
	return outcome(operationID, definition.ReadOnly, "invalid_request", http.StatusBadRequest, nil, "操作不存在或 JSON 输入不符合操作合同。")
}
