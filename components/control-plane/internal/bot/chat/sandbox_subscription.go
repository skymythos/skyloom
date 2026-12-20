package workspaceagent

import (
	"context"
	"errors"
	"slices"

	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

var (
	ErrSandboxSubscriptionChanged     = errors.New("sandbox subscription changed")
	ErrSandboxSubscriptionUnavailable = errors.New("sandbox subscription unavailable")
)

const sandboxSubscriptionRuntime = "qwen"

type sandboxSubscriptionStatus func(context.Context, identity.Principal, string, string) native.SubscriptionStatus

type sandboxSubscriptionSpec struct {
	provider  string
	gatewayID string
	protocol  modelconfig.ModelProtocol
	iconBrand string
	runtimes  []string
}

var sandboxSubscriptionSpecs = []sandboxSubscriptionSpec{
	{
		provider:  native.QwenSubscriptionProvider,
		gatewayID: native.QwenSubscriptionGatewayID,
		protocol:  modelconfig.ModelProtocol("openai-chat-completions"),
		iconBrand: "qwen",
		runtimes:  []string{"qwen"},
	},
	{
		provider:  native.OpenAISubscriptionProvider,
		gatewayID: native.OpenAISubscriptionGatewayID,
		protocol:  modelconfig.ModelProtocol("openai-responses"),
		iconBrand: "openai",
		runtimes:  []string{"pi", "codex"},
	},
}

func subscriptionSpecByGateway(gatewayID string) (sandboxSubscriptionSpec, bool) {
	for _, spec := range sandboxSubscriptionSpecs {
		if spec.gatewayID == gatewayID {
			return spec, true
		}
	}
	return sandboxSubscriptionSpec{}, false
}

func (s sandboxSubscriptionSpec) allowsRuntime(runtimeID string) bool {
	return slices.Contains(s.runtimes, runtimeID)
}

// SetSandboxSubscriptionStatus 在启动时绑定个人 Sandbox 订阅状态查询。
func (a *Application) SetSandboxSubscriptionStatus(status sandboxSubscriptionStatus) error {
	if a == nil || status == nil || a.sandboxSubscriptions != nil {
		return ErrInvalid
	}
	a.sandboxSubscriptions = status
	return nil
}

func isSandboxSubscription(ref *ModelRef) bool {
	return ref != nil && native.IsSandboxSubscriptionGateway(ref.GatewayID)
}

func hasSandboxSubscriptionTurn(turns []Turn) bool {
	for _, turn := range turns {
		if turn.Model.SubscriptionRevision != "" || native.IsSandboxSubscriptionGateway(turn.Model.GatewayID) {
			return true
		}
	}
	return false
}

func directSandboxSubscription(ctx context.Context, p identity.Principal, workspaceID string) bool {
	_, pinned := executionenvironment.RuntimeConstraintFromContext(ctx)
	return !pinned && directPersonalSkybot(ctx, p, workspaceID)
}

func (a *Application) authorizeSandboxSubscription(ctx context.Context, p identity.Principal, q SubmitTurnRequest, c Conversation, prior []Turn) error {
	if q.ModelRef == nil {
		return ErrForbidden
	}
	spec, ok := subscriptionSpecByGateway(q.ModelRef.GatewayID)
	if !ok || !directSandboxSubscription(ctx, p, q.WorkspaceID) || !q.isBoundPersonalOwner(p.SubjectID) || !sandboxSubscriptionSubmitScope(q, spec) {
		return ErrForbidden
	}
	if q.ConversationID == "" {
		return nil
	}
	if !allowedSandboxSubscriptionRole(c.ProjectRole) || c.ThreadID != "" || !spec.allowsRuntime(c.RuntimeID) {
		return ErrForbidden
	}
	return a.authorizeOwnedPersonalSkybot(ctx, p, q.WorkspaceID, c, prior)
}

func allowedSandboxSubscriptionRole(role string) bool {
	return role == "" || role == "main"
}

func sandboxSubscriptionSubmitScope(q SubmitTurnRequest, spec sandboxSubscriptionSpec) bool {
	return personalSkybotRequest(q) && allowedSandboxSubscriptionRole(q.ProjectRole) && !q.UserThreadContinuation &&
		(q.ModelSource == "" || q.ModelSource == "maas") && (q.RuntimeID == "" || spec.allowsRuntime(q.RuntimeID))
}

func (a *Application) SandboxSubscriptionModels(ctx context.Context, p identity.Principal, q NativeConfigurationRequest) ([]AvailableModel, error) {
	items := []AvailableModel{}
	if a.sandboxSubscriptions == nil || q.Purpose != PersonalSkybotCatalogPurpose ||
		!verifiedChatModelBrowser(ctx, p.SubjectID) || !directSandboxSubscription(ctx, p, q.WorkspaceID) {
		return items, nil
	}
	conversationRuntime, visible, err := a.sandboxSubscriptionConversationRuntime(ctx, p, q)
	if !visible {
		return items, err
	}
	for _, spec := range sandboxSubscriptionSpecs {
		if q.RuntimeID != "" && !spec.allowsRuntime(q.RuntimeID) {
			continue
		}
		if conversationRuntime != "" && !spec.allowsRuntime(conversationRuntime) {
			continue
		}
		status := a.sandboxSubscriptions(ctx, p, q.WorkspaceID, spec.provider)
		if status.State != "connected" || status.Validate() != nil {
			continue
		}
		for _, item := range status.Models {
			items = append(items, AvailableModel{
				ModelRef:    ModelRef{GatewayID: spec.gatewayID, Model: item.ID},
				ModelID:     item.ID,
				DisplayName: item.DisplayName,
				IconBrand:   spec.iconBrand,
			})
		}
	}
	return items, nil
}

func (a *Application) sandboxSubscriptionConversationRuntime(ctx context.Context, p identity.Principal, q NativeConfigurationRequest) (string, bool, error) {
	if q.ConversationID == "" {
		return "", true, nil
	}
	detail, err := a.turns.GetConversation(ctx, p.SubjectID, q.WorkspaceID, q.ConversationID)
	if err != nil {
		return "", false, err
	}
	if !allowedSandboxSubscriptionRole(detail.Conversation.ProjectRole) || detail.Conversation.ThreadID != "" {
		return "", false, nil
	}
	supported := false
	for _, spec := range sandboxSubscriptionSpecs {
		if spec.allowsRuntime(detail.Conversation.RuntimeID) {
			supported = true
			break
		}
	}
	if !supported {
		return "", false, nil
	}
	err = a.authorizeOwnedPersonalSkybot(ctx, p, q.WorkspaceID, detail.Conversation, detail.Turns)
	return detail.Conversation.RuntimeID, err == nil, err
}

func lastSandboxSubscriptionLock(turns []Turn, gatewayID string) ModelLock {
	for _, turn := range slices.Backward(turns) {
		if turn.Model.GatewayID == gatewayID {
			return turn.Model
		}
	}
	return ModelLock{}
}

func (a *Application) lockSandboxSubscription(ctx context.Context, p identity.Principal, workspace string, ref ModelRef, previous ModelLock) (ModelLock, error) {
	spec, ok := subscriptionSpecByGateway(ref.GatewayID)
	if !ok || a.sandboxSubscriptions == nil {
		return ModelLock{}, ErrSandboxSubscriptionUnavailable
	}
	status := a.sandboxSubscriptions(ctx, p, workspace, spec.provider)
	if status.State != "connected" || status.Validate() != nil {
		return ModelLock{}, ErrSandboxSubscriptionUnavailable
	}
	if !previous.IsZero() && (previous.CredentialUserID != p.SubjectID || previous.SubscriptionRevision != status.Revision) {
		return ModelLock{}, ErrSandboxSubscriptionChanged
	}
	if lock, found := matchSubscriptionModelLock(status, spec, p.SubjectID, ref.Model); found {
		return lock, nil
	}
	return ModelLock{}, ErrSandboxSubscriptionUnavailable
}

func matchSubscriptionModelLock(status native.SubscriptionStatus, spec sandboxSubscriptionSpec, userID, modelID string) (ModelLock, bool) {
	for _, model := range status.Models {
		if model.ID != modelID {
			continue
		}
		lock := ModelLock{
			CredentialUserID: userID, GatewayID: spec.gatewayID, ProviderID: spec.provider,
			ModelID: model.ID, LogicalModel: model.ID, Protocol: spec.protocol, SubscriptionRevision: status.Revision,
		}
		if validSandboxSubscriptionLock(lock) {
			return lock, true
		}
	}
	return ModelLock{}, false
}

func subscriptionNativeModel(lock ModelLock) native.Model {
	return native.Model{
		Protocol: string(lock.Protocol), ProviderID: lock.ProviderID, ModelID: lock.ModelID, BaseURL: lock.BaseURL,
		SubscriptionRevision: lock.SubscriptionRevision, Identity: stableAgentSessionModelIdentity(lock),
	}
}

func validSandboxSubscriptionLock(lock ModelLock) bool {
	spec, ok := subscriptionSpecByGateway(lock.GatewayID)
	if !ok {
		return false
	}
	return validSandboxSubscriptionLockForRuntime(lock, spec.runtimes[0])
}

func validSandboxSubscriptionLockForRuntime(lock ModelLock, runtimeID string) bool {
	spec, ok := subscriptionSpecByGateway(lock.GatewayID)
	if !ok || !spec.allowsRuntime(runtimeID) {
		return false
	}
	if !sandboxSubscriptionLockFieldsZero(lock) {
		return false
	}
	return subscriptionNativeModel(lock).ValidateSubscription(runtimeID) == nil
}

func sandboxSubscriptionLockFieldsZero(lock ModelLock) bool {
	return lock.CredentialUserID != "" && lock.LogicalModel == lock.ModelID &&
		lock.CredentialRevision == 0 && lock.GatewayRevision == 0 &&
		lock.Source == "" && lock.LocalMachineID == "" &&
		lock.ContextWindowTokens == 0 && lock.MaxOutputTokens == 0
}
