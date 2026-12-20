package sandboxdiagnostics

import (
	"context"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnosticexecution"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnostics"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

type diagnosticCollectingTransport interface {
	DiagnoseWithCollector(context.Context, diagnostics.Endpoint, sandboxdiagnostic.Request, sandboxdiagnostic.Collector) (sandboxdiagnostic.Report, error)
}

type scopedDiagnosticCollector struct {
	service   *Service
	principal iam.Principal
	request   sandboxdiagnostic.Request
	endpoint  diagnostics.Endpoint
}

func (c scopedDiagnosticCollector) Accept(ctx context.Context, request sandboxdiagnostic.Request, artifact sandboxdiagnostic.ExecutionArtifact) (sandboxdiagnostic.Receipt, error) {
	if diagnosticexecution.ScopeOf(request) != diagnosticexecution.ScopeOf(c.request) {
		return sandboxdiagnostic.Receipt{}, workspaceagent.ErrForbidden
	}
	if err := c.service.recheckDiagnosticTarget(ctx, c.principal, request.Target, c.endpoint); err != nil {
		return sandboxdiagnostic.Receipt{}, err
	}
	if err := ValidateCollectedMethod(c.request, artifact); err != nil {
		return sandboxdiagnostic.Receipt{}, err
	}
	if c.service.Methods != nil {
		if err := c.service.Methods.Recheck(ctx, c.principal, c.request, artifact); err != nil {
			return sandboxdiagnostic.Receipt{}, err
		}
	}
	return c.service.Executions.Accept(ctx, request, artifact)
}

func (s *Service) invokeDiagnostic(ctx context.Context, p iam.Principal, endpoint diagnostics.Endpoint, request sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
	if s.Executions == nil {
		return s.Transport.Diagnose(ctx, endpoint, request)
	}
	transport, ok := s.Transport.(diagnosticCollectingTransport)
	if !ok || request.Origin == nil {
		return sandboxdiagnostic.Report{}, workspaceagent.ErrCapabilityUnavailable
	}
	request.Methods = nil
	if s.Methods != nil {
		var err error
		request.Methods, err = s.Methods.Methods(ctx, p, request)
		if err != nil {
			return sandboxdiagnostic.Report{}, err
		}
	}
	collector := scopedDiagnosticCollector{service: s, principal: p, request: request, endpoint: endpoint}
	return transport.DiagnoseWithCollector(ctx, endpoint, request, collector)
}

// AuthorizeScope 对持久来源每次检查当前用户与原来源，不沿用活跃 Turn 的工具 grant。
// 已取消的来源仍可受限受理终态；历史正文读取不要求重新启动原 Sandbox。
func (s *Service) AuthorizeScope(ctx context.Context, scope diagnosticexecution.Scope) error {
	if s.Principals == nil || scope.Origin.ConversationID == "" || scope.Origin.TurnID == "" {
		return workspaceagent.ErrForbidden
	}
	p, err := s.Principals.ResolveActivePrincipal(ctx, scope.UserID)
	if err != nil || !originOwnerAllowed(p, scope.UserID, scope.Target.WorkspaceID) {
		return workspaceagent.ErrForbidden
	}
	detail, err := s.Chat.GetConversation(ctx, p, scope.Target.WorkspaceID, scope.Origin.ConversationID)
	if err != nil {
		return err
	}
	if !originConversationMatches(detail, p.SubjectID, scope) {
		return workspaceagent.ErrForbidden
	}
	if scope.Origin.AudienceKind != "personal" || scope.Origin.AudienceID != p.SubjectID {
		return workspaceagent.ErrForbidden
	}
	_, _, _, err = s.resolve(iam.WithPrincipal(ctx, p), p, scope.Target)
	return err
}

func originOwnerAllowed(principal iam.Principal, user, workspace string) bool {
	return user != "" && principal.SubjectID == user && principal.Status == iam.UserActive && !principal.IsService() && principal.CanAccessWorkspace(workspace)
}

func originConversationMatches(detail workspaceagent.ConversationDetail, user string, scope diagnosticexecution.Scope) bool {
	conversation := detail.Conversation
	return conversation.Type == workspaceagent.ConversationTypeAssistantChat &&
		conversation.UserID == user &&
		conversation.WorkspaceID == scope.Target.WorkspaceID &&
		conversation.ID == scope.Origin.ConversationID &&
		conversation.ProjectID == scope.Origin.ProjectID &&
		OriginTurn(detail, scope.Origin.TurnID)
}

func OriginTurn(detail workspaceagent.ConversationDetail, id string) bool {
	for _, turn := range detail.Turns {
		if turn.ID == id && turn.ConversationID == detail.Conversation.ID && turn.UserID == detail.Conversation.UserID && turn.WorkspaceID == detail.Conversation.WorkspaceID {
			return true
		}
	}
	return false
}
