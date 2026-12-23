package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

// ErrSandboxDiagnosticQueriesUnavailable 表示目标没有可绑定的当前现场。
// 仅首次建桥可继续持久化诊断；已签发查询授权后遇到此错误必须停止发布结果。
var ErrSandboxDiagnosticQueriesUnavailable = errors.New("sandbox diagnostic queries require a current live target")

// SandboxDiagnosticQueryAuthorizer 重新解析当前目标，绑定运行实例与执行代次。
// 首次允许未指定代次；已冻结的目标在每次查询和报告发布前必须完全一致。
type SandboxDiagnosticQueryAuthorizer interface {
	AuthorizeDiagnosticQueries(context.Context, iam.Principal, sandboxdiagnostic.Request) (sandboxdiagnostic.Target, error)
}

func (w *Worker) sandboxDiagnosticQueryAuthorizer(target sandboxdiagnostic.Target) (SandboxDiagnosticQueryAuthorizer, bool) {
	authorizer, supported := w.config.SandboxDiagnostics.(SandboxDiagnosticQueryAuthorizer)
	return authorizer, supported && target.Kind == "task" && w.config.SessionCapabilities != nil && w.config.QueryTools != nil && w.config.ToolAuthorizer != nil
}

func (w *Worker) openSandboxDiagnosticQueries(ctx context.Context, p iam.Principal, turn Turn, request sandboxdiagnostic.Request) (sandboxdiagnostic.Request, func(), error) {
	authorizer, supported := w.sandboxDiagnosticQueryAuthorizer(request.Target)
	if !supported {
		return request, func() {}, nil
	}
	if _, err := w.authorizeSandboxDiagnostic(ctx, p, turn); err != nil {
		return request, nil, err
	}
	target, err := authorizer.AuthorizeDiagnosticQueries(ctx, p, request)
	if errors.Is(err, ErrSandboxDiagnosticQueriesUnavailable) {
		return request, func() {}, nil
	}
	if err != nil {
		return request, nil, err
	}
	request.Target = target
	return w.startSandboxDiagnosticQueryBridge(ctx, p, turn, request)
}

func (w *Worker) startSandboxDiagnosticQueryBridge(ctx context.Context, p iam.Principal, turn Turn, request sandboxdiagnostic.Request) (sandboxdiagnostic.Request, func(), error) {
	lifetime, cancel := context.WithCancel(ctx)
	tools, names, err := w.sandboxDiagnosticQueryTools(lifetime, p, turn, request)
	if err != nil || len(tools) == 0 {
		cancel()
		return request, func() {}, err
	}
	endpoint, closeBridge, err := w.config.SessionCapabilities.Open(lifetime, p, turn.ConversationID+":"+turn.ID+":"+request.DelegationID, turn.ID, turn.WorkspaceID, tools)
	if err != nil {
		cancel()
		return request, nil, err
	}
	close := func() {
		cancel()
		if closeBridge != nil {
			closeBridge()
		}
	}
	if endpoint.URL == "" {
		close()
		return request, nil, ErrCapabilityUnavailable
	}
	bridge := &sandboxdiagnostic.QueryBridge{URL: endpoint.URL, Headers: map[string]string{}, Tools: names}
	for _, header := range endpoint.Headers {
		bridge.Headers[header.Name] = header.Value
	}
	request.Queries = bridge
	return request, close, nil
}

func (w *Worker) authorizeSandboxDiagnosticQueries(ctx context.Context, p iam.Principal, turn Turn, request sandboxdiagnostic.Request) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := w.authorizeSandboxDiagnostic(ctx, p, turn); err != nil {
		return err
	}
	authorizer, ok := w.config.SandboxDiagnostics.(SandboxDiagnosticQueryAuthorizer)
	if !ok {
		return ErrCapabilityUnavailable
	}
	checked, err := authorizer.AuthorizeDiagnosticQueries(ctx, p, request)
	if err != nil {
		return err
	}
	if checked != request.Target {
		return ErrConflict
	}
	return nil
}

func (w *Worker) sandboxDiagnosticQueryTools(lifetime context.Context, p iam.Principal, turn Turn, request sandboxdiagnostic.Request) ([]agentruntime.RuntimeTool, map[string]string, error) {
	queries, err := w.config.QueryTools.ResolveForTurn(iam.WithPrincipal(lifetime, p), w.config.ToolAuthorizer, QueryToolAuthorizationRequest{TurnID: turn.ID, WorkspaceID: turn.WorkspaceID})
	if err != nil {
		return nil, nil, err
	}
	var definitions []agentruntime.RuntimeToolDefinition
	registered := map[string]agentruntime.RuntimeToolDefinition{}
	names := map[string]string{}
	for _, query := range queries {
		definition, sdkName, ok := sandboxDiagnosticQueryDefinition(query.Definition())
		if !ok {
			continue
		}
		definitions = append(definitions, definition)
		registered[definition.ProviderName()] = definition
		names[sdkName] = definition.ProviderName()
	}
	tools, err := agentruntime.NewRuntimeTools(definitions, agentruntime.RuntimeToolExecutorFunc(func(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		definition, exists := registered[call.Name]
		if !exists || lifetime.Err() != nil || call.TurnID != turn.ID || call.WorkspaceID != turn.WorkspaceID {
			return nil, ErrForbidden
		}
		ctx, cancel := context.WithTimeout(iam.WithPrincipal(ctx, p), definition.Timeout)
		stop := context.AfterFunc(lifetime, cancel)
		defer stop()
		defer cancel()
		output, err := w.executeSandboxDiagnosticQuery(ctx, p, turn, request, call)
		if lifetime.Err() != nil {
			return nil, ErrForbidden
		}
		return output, err
	}))
	return tools, names, err
}

func (w *Worker) executeSandboxDiagnosticQuery(ctx context.Context, p iam.Principal, turn Turn, request sandboxdiagnostic.Request, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	if err := w.authorizeSandboxDiagnosticQueries(ctx, p, turn, request); err != nil {
		return nil, err
	}
	query, err := w.resolveSandboxDiagnosticQuery(ctx, turn, call.Name)
	if err != nil {
		return nil, err
	}
	definition := query.Definition()
	arguments, err := sandboxDiagnosticQueryArguments(query, request.Target, call.Arguments)
	if err != nil {
		return nil, err
	}
	output, err := query.ExecuteQuery(ctx, QueryToolCall{TurnID: turn.ID, WorkspaceID: turn.WorkspaceID, Name: definition.Name, Version: definition.Version, Arguments: arguments})
	if err != nil {
		return nil, err
	}
	if err := w.authorizeSandboxDiagnosticQueries(ctx, p, turn, request); err != nil {
		return nil, err
	}
	// 工具清单可能在查询期间撤销，结果不得在撤销后发布。
	if _, err := w.resolveSandboxDiagnosticQuery(ctx, turn, call.Name); err != nil {
		return nil, err
	}
	return sandboxDiagnosticQueryOutput(query, request.Target, arguments, output)
}

func (w *Worker) resolveSandboxDiagnosticQuery(ctx context.Context, turn Turn, name string) (AuthorizedQueryTool, error) {
	queries, err := w.config.QueryTools.ResolveForTurn(ctx, w.config.ToolAuthorizer, QueryToolAuthorizationRequest{TurnID: turn.ID, WorkspaceID: turn.WorkspaceID})
	if err != nil {
		return AuthorizedQueryTool{}, err
	}
	for _, query := range queries {
		if _, _, allowed := sandboxDiagnosticQueryDefinition(query.Definition()); allowed && query.Definition().ProviderName() == name {
			return query, nil
		}
	}
	return AuthorizedQueryTool{}, ErrQueryToolAuthorization
}
