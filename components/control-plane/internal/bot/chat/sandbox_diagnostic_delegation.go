package workspaceagent

import (
	"context"
	"encoding/json"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

type scopedSandboxDiagnosticDelegator struct {
	delegate SandboxDiagnosticDelegator
	target   *agentbotv1.PlatformAssistantTarget
}

func (s scopedSandboxDiagnosticDelegator) DiagnoseSandbox(ctx context.Context, p iam.Principal, request sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
	if s.target != nil {
		target, err := bindSandboxDiagnosticTarget(request.Target, *s.target)
		if err != nil {
			return sandboxdiagnostic.Report{}, err
		}
		request.Target = target
	}
	return s.delegate.DiagnoseSandbox(ctx, p, request)
}

type scopedSandboxDiagnosticQueries struct {
	scopedSandboxDiagnosticDelegator
	authorizer SandboxDiagnosticQueryAuthorizer
}

func (s scopedSandboxDiagnosticQueries) AuthorizeDiagnosticQueries(ctx context.Context, p iam.Principal, request sandboxdiagnostic.Request) (sandboxdiagnostic.Target, error) {
	if s.target != nil {
		target, err := bindSandboxDiagnosticTarget(request.Target, *s.target)
		if err != nil {
			return sandboxdiagnostic.Target{}, err
		}
		request.Target = target
	}
	return s.authorizer.AuthorizeDiagnosticQueries(ctx, p, request)
}

func scopedSandboxDiagnostic(delegate SandboxDiagnosticDelegator, target *agentbotv1.PlatformAssistantTarget) SandboxDiagnosticDelegator {
	scoped := scopedSandboxDiagnosticDelegator{delegate: delegate, target: target}
	if authorizer, ok := delegate.(SandboxDiagnosticQueryAuthorizer); ok {
		return scopedSandboxDiagnosticQueries{scopedSandboxDiagnosticDelegator: scoped, authorizer: authorizer}
	}
	return scoped
}

// bindSandboxDiagnosticTarget 补齐父委托的精确范围，显式冲突必须在调用诊断后端前拒绝。
// 父 Task node-a/attempt=4/execution=1 + 未指定细项 → 同一范围；attempt=5 → ErrForbidden。
func bindSandboxDiagnosticTarget(target sandboxdiagnostic.Target, scope agentbotv1.PlatformAssistantTarget) (sandboxdiagnostic.Target, error) {
	kind := scope.Kind
	if kind == "conversation" {
		kind = "development"
	}
	if target.Kind != kind || target.ID != scope.ID {
		return target, ErrForbidden
	}
	var err error
	target.WorkNodeID, err = pinDiagnosticScope(target.WorkNodeID, scope.WorkNodeID)
	if err != nil {
		return target, err
	}
	target.Attempt, err = pinDiagnosticScope(target.Attempt, scope.Attempt)
	if err != nil {
		return target, err
	}
	target.ExecutionGeneration, err = pinDiagnosticScope(target.ExecutionGeneration, scope.Generation)
	return target, err
}

func pinDiagnosticScope[T comparable](value, scope T) (T, error) {
	var zero T
	if scope == zero {
		return value, nil
	}
	if value != zero && value != scope {
		return zero, ErrForbidden
	}
	return scope, nil
}

func (a *Application) delegatedSandboxTools(ctx context.Context, p iam.Principal, request PlatformAssistantDelegationRequest, receipt agentbotv1.PlatformAssistantReceipt, detail ConversationDetail) ([]agentruntime.RuntimeTool, error) {
	if a.SandboxDiagnostics == nil {
		return nil, nil
	}
	for _, turn := range detail.Turns {
		if turn.ID != request.TurnID {
			continue
		}
		worker := &Worker{config: WorkerConfig{Repository: a.turns.repository, Principals: a.sidecar.DelegationPrincipals,
			SandboxDiagnostics: scopedSandboxDiagnostic(a.SandboxDiagnostics, receipt.Target), SessionCapabilities: a.sidecar.SessionCapabilities,
			QueryTools: a.sidecar.QueryTools, ToolAuthorizer: a.sidecar.ToolAuthorizer}}
		tools, err := worker.sandboxDiagnosticTools(turn, worker.localAssistantDelegationRecorder(turn))
		if err != nil {
			return nil, err
		}
		if len(tools) != 1 {
			return nil, ErrCapabilityUnavailable
		}
		tool := tools[0]
		return agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{tool.Definition()}, agentruntime.RuntimeToolExecutorFunc(func(callCtx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
			if ctx.Err() != nil || call.TurnID != receipt.DelegationID || call.WorkspaceID != request.WorkspaceID {
				return nil, ErrForbidden
			}
			if _, err := a.authorizeAssistantDelegation(callCtx, p, request); err != nil {
				return nil, err
			}
			callCtx, cancel := context.WithCancel(iam.WithPrincipal(callCtx, p))
			stop := context.AfterFunc(ctx, cancel)
			defer stop()
			defer cancel()
			call.TurnID = turn.ID
			return tool.Execute(callCtx, call)
		}))
	}
	return nil, ErrConflict
}
