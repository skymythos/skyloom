package workspaceagent

import (
	"context"

	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

// PersonalSkybotCatalogPurpose 标识个人 SkyBot 配置目录。
const PersonalSkybotCatalogPurpose = "personal_skybot"

type chatModelBrowserKey struct{}

// WithVerifiedChatModelBrowser 绑定已重验的浏览器会话用户，供配置和目录读取使用。
func WithVerifiedChatModelBrowser(ctx context.Context, userID string) context.Context {
	return context.WithValue(ctx, chatModelBrowserKey{}, userID)
}

func verifiedChatModelBrowser(ctx context.Context, userID string) bool {
	owner, _ := ctx.Value(chatModelBrowserKey{}).(string)
	return owner != "" && owner == userID
}

// BindDirectConsoleUser 记录直接发送入口已认证的用户。此字段不接收 JSON。
func (q *SubmitTurnRequest) BindDirectConsoleUser(userID string) {
	q.directConsoleUser = userID
}

// BindScheduledOwner 记录由控制面定时调度器核验后的所有者身份。此字段不接收 JSON。
func (q *SubmitTurnRequest) BindScheduledOwner(userID string) {
	q.scheduledOwner = userID
}

func (q SubmitTurnRequest) isBoundPersonalOwner(subjectID string) bool {
	return subjectID != "" && (q.directConsoleUser == subjectID || q.scheduledOwner == subjectID)
}

func (a *Application) authorizePersonalProviderTurn(ctx context.Context, p identity.Principal, q SubmitTurnRequest, c Conversation, prior []Turn) error {
	if q.ModelRef == nil || !llmgateway.IsPersonalProviderGateway(q.ModelRef.GatewayID) {
		return nil
	}
	if !directPersonalSkybot(ctx, p, q.WorkspaceID) || q.directConsoleUser != p.SubjectID || !personalSkybotRequest(q) {
		return ErrForbidden
	}
	if q.ConversationID != "" {
		return a.authorizeOwnedPersonalSkybot(ctx, p, q.WorkspaceID, c, prior)
	}
	return nil
}

func personalSkybotRequest(q SubmitTurnRequest) bool {
	return q.ConversationType == ConversationTypeAgentSession && q.EmployeeID == "" &&
		q.ThreadSourceTurnID == "" && q.DesignSession == nil && q.ProjectRole != "discussion" &&
		skybotAgent(q.AgentBotID)
}

func (a *Application) authorizeOwnedPersonalSkybot(ctx context.Context, p identity.Principal, workspaceID string, c Conversation, prior []Turn) error {
	if !ownedPersonalSkybot(c, p.SubjectID, workspaceID) {
		return ErrForbidden
	}
	if filter, ok := a.turns.repository.(interface {
		FilterPersonalConversations(context.Context, string, string, []Conversation) ([]Conversation, error)
	}); ok {
		visible, err := filter.FilterPersonalConversations(ctx, p.SubjectID, workspaceID, []Conversation{c})
		if err != nil {
			return err
		}
		if len(visible) == 0 {
			return ErrForbidden
		}
	}
	for _, turn := range prior {
		if localGroupExecution(ctx, turn) || !matchesEmployeeAssignment(turn.Instructions, "") {
			return ErrForbidden
		}
	}
	return nil
}

func directPersonalSkybot(ctx context.Context, p identity.Principal, workspaceID string) bool {
	_, group := sharedGroupContext(ctx)
	machine, _ := executionenvironment.Selected(ctx)
	return !group && machine == "" && p.SubjectID != "" && !p.IsService() && p.CanAccessWorkspace(workspaceID)
}

func ownedPersonalSkybot(c Conversation, owner, workspace string) bool {
	return c.UserID == owner && c.WorkspaceID == workspace && c.Type == ConversationTypeAgentSession &&
		c.ProjectRole != "discussion" && c.ThreadID == "" && c.ParentConversationID == "" &&
		c.MachineID == "" && c.OriginChannel == "" && skybotAgent(c.AgentBotID)
}

func skybotAgent(id string) bool { return id == "" || id == FusionBotAgentID }

func validatePersonalProviderTurnModel(p identity.Principal, ref *ModelRef, model ModelLock) error {
	if ref == nil || !llmgateway.IsPersonalProviderGateway(ref.GatewayID) {
		return nil
	}
	if model.GatewayID != ref.GatewayID || model.LogicalModel != ref.Model ||
		model.CredentialUserID != p.SubjectID || model.CredentialWorkspaceID != "" || model.CredentialRevision == 0 ||
		model.Source != "" || model.LocalMachineID != "" {
		return ErrPersonalCredentialUnavailable
	}
	return nil
}

// ListPersonalSkybotModels 返回当前用户可在个人 SkyBot 使用的官方模型。
// 与标准目录分别读取，官方模型不会成为全局或运行时默认项。
func (a *Application) ListPersonalSkybotModels(ctx context.Context, p identity.Principal, workspaceID, runtimeID string) ([]AvailableModel, error) {
	if !verifiedChatModelBrowser(ctx, p.SubjectID) || !directPersonalSkybot(ctx, p, workspaceID) {
		return nil, ErrForbidden
	}
	lister, ok := a.models.(interface {
		listPersonalSkybotModels(context.Context, string, string) ([]AvailableModel, error)
	})
	if !ok {
		return nil, nil
	}
	return lister.listPersonalSkybotModels(identity.WithPrincipal(ctx, p), workspaceID, runtimeID)
}

func (r *PlatformModelResolver) listPersonalSkybotModels(ctx context.Context, workspaceID, runtimeID string) ([]AvailableModel, error) {
	catalog, ok := r.models.(interface {
		ListPersonalProviderGateways(context.Context, string) ([]llmgateway.AvailableGateway, error)
	})
	if !ok {
		return nil, nil
	}
	gateways, err := catalog.ListPersonalProviderGateways(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	return runtimeCatalogModels(gateways, runtimeID), nil
}
