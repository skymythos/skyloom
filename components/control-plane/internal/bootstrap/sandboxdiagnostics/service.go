package sandboxdiagnostics

import (
	"context"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/sessionmodel"
	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnosticexecution"
	diagnostics "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnostics"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

// Service 只连接控制面已授权的资源观察和诊断传输，不拥有启动或重试端口。
type Service struct {
	Methods     MethodProvider
	Executions  *diagnosticexecution.Service
	Principals  PrincipalResolver
	Transport   Transport
	Development Development
	Tasks       TaskTargets
	Chat        Resources
	Models      workspaceagent.ModelResolver
	Automation  *agentsservice.Service
}

func Delegator(value *Service) workspaceagent.SandboxDiagnosticDelegator {
	if value == nil {
		return nil
	}
	return value
}

func (s *Service) DiagnoseSandbox(ctx context.Context, p iam.Principal, request sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
	if !s.diagnosticPrincipalAllowed(p, request) {
		return sandboxdiagnostic.Report{}, workspaceagent.ErrForbidden
	}
	ctx = iam.WithPrincipal(ctx, p)
	target, endpoint, evidence, err := s.resolve(ctx, p, request.Target)
	if err != nil {
		return sandboxdiagnostic.Report{}, err
	}
	request.Target = target
	if endpoint.ManagementURL == "" {
		return PersistedReport(request, evidence), nil
	}
	model, closeModel, err := s.diagnosticModel(ctx, request)
	if err != nil {
		return sandboxdiagnostic.Report{}, err
	}
	defer closeModel()
	request.Model = model
	// 再解析一次，证书签发前不能沿用被重建或回收的目标地址。
	if err = s.recheckDiagnosticTarget(ctx, p, target, endpoint); err != nil {
		return sandboxdiagnostic.Report{}, err
	}
	report, err := s.invokeBoundedDiagnostic(ctx, p, endpoint, request)
	if ctx.Err() != nil {
		return sandboxdiagnostic.Report{}, ctx.Err()
	}
	// 输出前再次核对现场，传输失败的回执也不能沿用已切代或回收的资源。
	if checkErr := s.recheckDiagnosticTarget(ctx, p, target, endpoint); checkErr != nil {
		return sandboxdiagnostic.Report{}, checkErr
	}
	if err != nil {
		report = FailedReport(request, nil)
	}
	collected, collectErr := s.CollectionEvidence(ctx, request)
	if collectErr != nil {
		return sandboxdiagnostic.Report{}, collectErr
	}
	report.Evidence = append(collected, append(evidence, report.Evidence...)...)
	return BoundReport(report), nil
}

// AuthorizeDiagnosticQueries 只授权当前 Task，并分别冻结运行实例和执行代次。
// 显式旧代次在普通诊断中可返回存量证据；查询桥必须重新解析当前代次才能拒绝旧现场。
func (s *Service) AuthorizeDiagnosticQueries(ctx context.Context, p iam.Principal, request sandboxdiagnostic.Request) (sandboxdiagnostic.Target, error) {
	if err := ctx.Err(); err != nil {
		return sandboxdiagnostic.Target{}, err
	}
	if !s.diagnosticPrincipalAllowed(p, request) || request.Target.Kind != "task" {
		return sandboxdiagnostic.Target{}, workspaceagent.ErrForbidden
	}
	current := request.Target
	current.Generation, current.ExecutionGeneration, current.Attempt = 0, 0, 0
	resolved, endpoint, _, err := s.resolve(iam.WithPrincipal(ctx, p), p, current)
	if err != nil {
		return sandboxdiagnostic.Target{}, err
	}
	if !diagnosticQueryTargetAvailable(resolved, endpoint) || !diagnosticQueryTargetCompatible(request.Target, resolved) {
		return sandboxdiagnostic.Target{}, workspaceagent.ErrSandboxDiagnosticQueriesUnavailable
	}
	return resolved, nil
}

func diagnosticQueryTargetAvailable(target sandboxdiagnostic.Target, endpoint diagnostics.Endpoint) bool {
	return endpoint.ManagementURL != "" && target.Generation > 0 && target.ExecutionGeneration > 0 && (target.WorkNodeID == "" || target.Attempt > 0)
}

func diagnosticQueryTargetCompatible(want, got sandboxdiagnostic.Target) bool {
	if want.Generation == 0 {
		want.Generation = got.Generation
	}
	if want.ExecutionGeneration == 0 {
		want.ExecutionGeneration = got.ExecutionGeneration
	}
	if want.WorkNodeID == "" {
		want.WorkNodeID = got.WorkNodeID
	}
	if want.Attempt == 0 {
		want.Attempt = got.Attempt
	}
	want.OwnerID = got.OwnerID
	return want == got
}

func (s *Service) diagnosticPrincipalAllowed(p iam.Principal, request sandboxdiagnostic.Request) bool {
	return s != nil && s.Transport != nil && p.SubjectID != "" && request.UserID == p.SubjectID && p.CanAccessWorkspace(request.Target.WorkspaceID)
}

func (s *Service) diagnosticModel(ctx context.Context, request sandboxdiagnostic.Request) (*sandboxdiagnostic.Model, func(), error) {
	if s.Models == nil {
		return nil, nil, workspaceagent.ErrCapabilityUnavailable
	}
	lock, err := s.Models.Lock(ctx)
	if err != nil {
		return nil, nil, err
	}
	model, err := s.Models.Resolve(ctx, lock)
	if err != nil {
		return nil, nil, err
	}
	frozen, closeModel, err := (sessionmodel.Direct{}).Open(ctx, request.Target.WorkspaceID, request.ContextID, request.DelegationID, agentbotv1.Model{Protocol: string(model.Protocol), BaseURL: model.BaseURL, APIKey: model.APIKey, ModelID: model.Model, ProviderID: lock.ProviderID, Capabilities: model.Clone()})
	if err != nil {
		return nil, nil, err
	}
	return &sandboxdiagnostic.Model{Protocol: frozen.Protocol, BaseURL: frozen.BaseURL, APIKey: frozen.APIKey, ModelID: frozen.ModelID, ProviderID: frozen.ProviderID, ContextWindowTokens: frozen.ContextWindowTokens, MaxOutputTokens: frozen.MaxOutputTokens}, closeModel, nil
}

func (s *Service) recheckDiagnosticTarget(ctx context.Context, p iam.Principal, target sandboxdiagnostic.Target, endpoint diagnostics.Endpoint) error {
	checked, live, _, err := s.resolve(ctx, p, target)
	if err != nil {
		return err
	}
	if checked != target || live != endpoint {
		return workspaceagent.ErrConflict
	}
	return nil
}

func (s *Service) resolve(ctx context.Context, p iam.Principal, target sandboxdiagnostic.Target) (sandboxdiagnostic.Target, diagnostics.Endpoint, []sandboxdiagnostic.Evidence, error) {
	target.OwnerID = p.SubjectID
	switch target.Kind {
	case "project", "development":
		return s.resolveDevelopment(ctx, p, target)
	case "task":
		if s.Tasks == nil {
			return target, diagnostics.Endpoint{}, nil, workspaceagent.ErrCapabilityUnavailable
		}
		return s.Tasks.DiagnosticTarget(ctx, p, target)
	case "automation":
		return s.resolveAutomation(ctx, p, target)
	default:
		return target, diagnostics.Endpoint{}, nil, workspaceagent.ErrInvalid
	}
}
