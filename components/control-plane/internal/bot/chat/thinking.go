package workspaceagent

import (
	"context"
	"strings"

	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/google/uuid"
)

type NativeConfigurationRequest struct {
	Purpose        string   `json:"purpose,omitempty"`
	Snapshot       bool     `json:"snapshot,omitempty"`
	Refresh        bool     `json:"refresh,omitempty"`
	ProjectID      string   `json:"projectId,omitempty"`
	WorkspaceID    string   `json:"workspaceId"`
	ConversationID string   `json:"conversationId,omitempty"`
	RuntimeID      string   `json:"runtimeId"`
	ModelRef       ModelRef `json:"modelRef"`
}

type NativeConfigurationReader interface {
	ReadAgentSessionConfiguration(context.Context, iam.Principal, agentbotv1.ConfigurationRequest) (*agentbotv1.SessionConfiguration, error)
}

func (a *Application) ReadNativeConfiguration(ctx context.Context, p iam.Principal, q NativeConfigurationRequest) (*agentbotv1.SessionConfiguration, error) {
	if err := a.authorizeNativeConfiguration(ctx, p, q); err != nil {
		return nil, err
	}
	if machine, _ := executionenvironment.Selected(ctx); machine != "" {
		return a.readLocalNativeConfiguration(ctx, p, q)
	}
	reader, ok := a.workspace.(NativeConfigurationReader)
	locker, canLock := a.executionModels(ConversationTypeAgentSession).(selectedModelLocker)
	if !ok || !canLock {
		return nil, ErrCapabilityUnavailable
	}
	lock, err := locker.LockModel(nativeConfigurationModelContext(ctx, p, q), q.ModelRef, q.RuntimeID)
	if err != nil {
		return nil, err
	}
	ctx = iam.WithPrincipal(ctx, p)
	model, err := a.executionModels(ConversationTypeAgentSession).Resolve(ctx, lock)
	if err != nil {
		return nil, err
	}
	conversationID := q.ConversationID
	if conversationID == "" {
		conversationID = "configuration-" + uuid.NewString()
	}
	return reader.ReadAgentSessionConfiguration(ctx, p, agentbotv1.ConfigurationRequest{
		WorkspaceID: q.WorkspaceID, ConversationID: conversationID, RequestID: uuid.NewString(), RuntimeID: q.RuntimeID,
		Model: agentbotv1.Model{Protocol: string(model.Protocol), BaseURL: model.BaseURL, APIKey: model.APIKey, ModelID: model.Model, ProviderID: lock.ProviderID, Identity: stableAgentSessionModelIdentity(lock), Capabilities: model.Clone()},
	})
}

func cloneThinking(value *agentbotv1.ThinkingSelection) *agentbotv1.ThinkingSelection {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func validThinking(value *agentbotv1.ThinkingSelection) bool {
	return value == nil || (strings.TrimSpace(value.ConfigID) != "" && len(value.ConfigID) <= 128 && value.Value != "" && len(value.Value) <= 128)
}

func sameThinking(a, b *agentbotv1.ThinkingSelection) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func (a *Application) authorizeNativeConfiguration(ctx context.Context, p iam.Principal, q NativeConfigurationRequest) error {
	if !p.CanAccessWorkspace(q.WorkspaceID) || p.SubjectID == "" {
		return ErrForbidden
	}
	if !validAgentRuntime(q.RuntimeID) || !validConfigurationReference(ctx, q.ModelRef) {
		return ErrInvalid
	}
	official := llmgateway.IsPersonalProviderGateway(q.ModelRef.GatewayID)
	if official && (q.Purpose != PersonalSkybotCatalogPurpose || !verifiedChatModelBrowser(ctx, p.SubjectID) || !directPersonalSkybot(ctx, p, q.WorkspaceID)) {
		return ErrForbidden
	}
	if q.ConversationID == "" {
		return nil
	}
	c, err := a.turns.GetConversationBinding(ctx, p.SubjectID, q.ConversationID)
	if err != nil || c.WorkspaceID != q.WorkspaceID || c.Type != ConversationTypeAgentSession {
		return ErrNotFound
	}
	if official {
		detail, err := a.turns.GetConversation(ctx, p.SubjectID, q.WorkspaceID, q.ConversationID)
		if err != nil {
			return err
		}
		return a.authorizeOwnedPersonalSkybot(ctx, p, q.WorkspaceID, detail.Conversation, detail.Turns)
	}
	return nil
}

func nativeConfigurationModelContext(ctx context.Context, p iam.Principal, q NativeConfigurationRequest) context.Context {
	ctx = iam.WithPrincipal(ctx, p)
	if q.WorkspaceID != "" {
		ctx = llmgateway.WithWorkspaceModelScope(ctx, q.WorkspaceID)
	}
	if llmgateway.IsPersonalProviderGateway(q.ModelRef.GatewayID) {
		ctx = llmgateway.WithPersonalProviderModels(llmgateway.WithWorkspaceModelScope(ctx, q.WorkspaceID))
	}
	return ctx
}

func validConfigurationReference(ctx context.Context, ref ModelRef) bool {
	if machine, _ := executionenvironment.Selected(ctx); machine != "" {
		return ref.GatewayID == "" && ref.Model == ""
	}
	return ref.GatewayID != "" && ref.Model != ""
}

func (a *Application) readLocalNativeConfiguration(ctx context.Context, p iam.Principal, q NativeConfigurationRequest) (*agentbotv1.SessionConfiguration, error) {
	reader, ok := a.workspace.(NativeConfigurationReader)
	if !ok {
		return nil, ErrCapabilityUnavailable
	}
	return reader.ReadAgentSessionConfiguration(ctx, p, agentbotv1.ConfigurationRequest{WorkspaceID: q.WorkspaceID, ConversationID: q.ConversationID, ProjectID: q.ProjectID, RequestID: uuid.NewString(), RuntimeID: q.RuntimeID})
}
