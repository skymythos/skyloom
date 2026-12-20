package taskruntime

import (
	"context"
	"errors"
	"net/http"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

type chatConfigurationReader interface {
	ReadNativeConfiguration(context.Context, iam.Principal, workspaceagent.NativeConfigurationRequest) (*agentbotv1.SessionConfiguration, error)
}

type chatRuntimeOption struct {
	agentruntime.Descriptor
	RequiresTokenCapacities bool `json:"requiresTokenCapacities"`
}

type chatConfiguration struct {
	*agentbotv1.SessionConfiguration
	AvailableModels       workspaceagent.AvailableModels       `json:"availableModels"`
	Runtimes              []chatRuntimeOption                  `json:"runtimes"`
	RuntimeConfigurations []chatRuntimeConfiguration           `json:"runtimeConfigurations,omitempty"`
	ExecutionPreferences  *workspaceagent.ExecutionPreferences `json:"executionPreferences,omitempty"`
}

func (h *Handler) readChatConfiguration(w http.ResponseWriter, r *http.Request) {
	var q workspaceagent.NativeConfigurationRequest
	h.chatComposerOperation(w, r, &q, func() string { return q.WorkspaceID }, func(ctx context.Context, p iam.Principal) (any, error) {
		if q.Purpose != "" && q.Purpose != workspaceagent.PersonalSkybotCatalogPurpose {
			return nil, workspaceagent.ErrInvalid
		}
		if q.Purpose == workspaceagent.PersonalSkybotCatalogPurpose {
			if !h.verifiedModelBrowser(r, p, q.WorkspaceID) {
				return nil, workspaceagent.ErrForbidden
			}
			ctx = workspaceagent.WithVerifiedChatModelBrowser(ctx, p.SubjectID)
		}
		var (
			result chatConfiguration
			err    error
		)
		if q.Snapshot {
			result, err = h.chatConfigurationSnapshot(ctx, p, q)
		} else if q.Refresh {
			return nil, workspaceagent.ErrInvalid
		} else {
			result, err = h.chatConfiguration(ctx, p, q)
		}
		if err != nil {
			return nil, err
		}
		h.attachChatExecutionPreferences(ctx, p, q.WorkspaceID, &result)
		return result, nil
	})
}

func (h *Handler) chatConfiguration(ctx context.Context, p iam.Principal, q workspaceagent.NativeConfigurationRequest) (chatConfiguration, error) {
	value := chatConfiguration{AvailableModels: workspaceagent.AvailableModels{Models: []workspaceagent.AvailableModel{}}, Runtimes: []chatRuntimeOption{}}
	if q.RuntimeID != "" {
		if _, ok := agentruntime.Lookup(q.RuntimeID); !ok {
			return value, workspaceagent.ErrInvalid
		}
	}
	for _, runtime := range agentruntime.Catalog() {
		value.Runtimes = append(value.Runtimes, chatRuntimeOption{Descriptor: runtime, RequiresTokenCapacities: agentruntime.RequiresTokenCapacities(runtime.RuntimeID)})
	}
	machine, _ := executionenvironment.Selected(ctx)
	if machine == "" {
		models, staticConfig, err := h.loadChatModelsAndStaticConfig(ctx, p, q)
		if err != nil {
			return value, err
		}
		value.AvailableModels = models
		if staticConfig != nil || (q.RuntimeID == "qwen" && q.ModelRef.GatewayID == agentbotv1.QwenSubscriptionGatewayID) {
			value.SessionConfiguration = staticConfig
			return value, nil
		}
	}
	configuration, err := h.chatNativeConfiguration(ctx, p, q, machine)
	value.SessionConfiguration = configuration
	return value, err
}

func (h *Handler) loadChatModelsAndStaticConfig(ctx context.Context, p iam.Principal, q workspaceagent.NativeConfigurationRequest) (workspaceagent.AvailableModels, *agentbotv1.SessionConfiguration, error) {
	models, err := h.chatConfigurationModels(ctx, p, q)
	if err != nil {
		return models, nil, err
	}
	if q.RuntimeID != "" && q.RuntimeID != "qwen" {
		return models, nil, nil
	}
	subscription, err := h.chatSubscriptionModels(ctx, p, q)
	if err != nil {
		return models, nil, err
	}
	models.Models = append(models.Models, subscription...)
	if q.RuntimeID == "qwen" && q.ModelRef.GatewayID == agentbotv1.QwenSubscriptionGatewayID {
		for _, item := range subscription {
			if item.ModelRef == q.ModelRef {
				return models, qwenSubscriptionConfiguration(), nil
			}
		}
	}
	return models, nil, nil
}

func (h *Handler) chatNativeConfiguration(ctx context.Context, p iam.Principal, q workspaceagent.NativeConfigurationRequest, machine string) (*agentbotv1.SessionConfiguration, error) {
	if q.ModelRef == (workspaceagent.ModelRef{}) && (machine == "" || q.RuntimeID == "") {
		return nil, nil
	}
	reader, ok := h.services.Chat.(chatConfigurationReader)
	if !ok {
		return nil, workspaceagent.ErrCapabilityUnavailable
	}
	return reader.ReadNativeConfiguration(ctx, p, q)
}

func (h *Handler) chatConfigurationModels(ctx context.Context, p iam.Principal, q workspaceagent.NativeConfigurationRequest) (workspaceagent.AvailableModels, error) {
	models, err := h.standardChatConfigurationModels(ctx, p, q)
	if err != nil || q.Purpose == "" {
		return models, err
	}
	lister, ok := h.services.Chat.(interface {
		ListPersonalSkybotModels(context.Context, iam.Principal, string, string) ([]workspaceagent.AvailableModel, error)
	})
	if !ok {
		return models, workspaceagent.ErrCapabilityUnavailable
	}
	personal, err := lister.ListPersonalSkybotModels(ctx, p, q.WorkspaceID, q.RuntimeID)
	if err != nil {
		return models, err
	}
	models.Models = append(models.Models, personal...)
	return models, nil
}

func (h *Handler) standardChatConfigurationModels(ctx context.Context, p iam.Principal, q workspaceagent.NativeConfigurationRequest) (workspaceagent.AvailableModels, error) {
	if q.RuntimeID == "" {
		if q.ModelRef != (workspaceagent.ModelRef{}) {
			return workspaceagent.AvailableModels{}, workspaceagent.ErrInvalid
		}
		catalog, ok := h.services.Chat.(managedRoleModelService)
		if !ok {
			return workspaceagent.AvailableModels{}, workspaceagent.ErrCapabilityUnavailable
		}
		return catalog.ListManagedRoleModels(ctx, p, q.WorkspaceID)
	}
	catalog, ok := h.services.Chat.(ChatModelService)
	if !ok {
		return workspaceagent.AvailableModels{}, workspaceagent.ErrCapabilityUnavailable
	}
	return catalog.ListAvailableModels(ctx, p, q.WorkspaceID, workspaceagent.ConversationTypeAgentSession, q.RuntimeID)
}

func (h *Handler) chatComposerOperation(w http.ResponseWriter, r *http.Request, input any, workspaceID func() string, call func(context.Context, iam.Principal) (any, error)) {
	if !body(w, r, input) || !h.requireChat(w, r) {
		return
	}
	principal, ok := workspace(w, r, workspaceID())
	if !ok {
		return
	}
	value, err := call(r.Context(), principal)
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) chatSubscriptionModels(ctx context.Context, p iam.Principal, q workspaceagent.NativeConfigurationRequest) ([]workspaceagent.AvailableModel, error) {
	if q.Purpose == workspaceagent.PersonalSkybotCatalogPurpose && q.ProjectID == "" {
		if lister, ok := h.services.Chat.(interface {
			SandboxSubscriptionModels(context.Context, iam.Principal, workspaceagent.NativeConfigurationRequest) ([]workspaceagent.AvailableModel, error)
		}); ok {
			return lister.SandboxSubscriptionModels(ctx, p, q)
		}
	}
	return []workspaceagent.AvailableModel{}, nil
}

func (h *Handler) listAvailableChatModels(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "conversationType", Required: true}, decode.Field{Name: "runtimeId"}, decode.Field{Name: "purpose"})
	if !ok {
		return
	}
	principal, ok := workspace(w, r, values.String("workspaceId"))
	if !ok || !h.requireChat(w, r) {
		return
	}
	service, ok := h.services.Chat.(ChatModelService)
	if !ok {
		unavailable(w, r, "chat.models_unavailable", "Chat models are unavailable.")
		return
	}
	models, err := h.resolveAvailableChatModels(r.Context(), service, principal, values)
	if err != nil {
		if errors.Is(err, llmgateway.ErrNotFound) {
			response.OK(w, r, workspaceagent.AvailableModels{Models: []workspaceagent.AvailableModel{}})
			return
		}
		if errors.Is(err, workspaceagent.ErrInvalid) {
			invalid(w, r)
			return
		}
		chatFailure(w, r, err)
		return
	}
	response.OK(w, r, models)
}

func (h *Handler) resolveAvailableChatModels(ctx context.Context, service ChatModelService, principal iam.Principal, values decode.Values) (workspaceagent.AvailableModels, error) {
	purpose := values.String("purpose")
	if purpose == "managed_role" {
		catalog, supportsPurpose := h.services.Chat.(managedRoleModelService)
		if !supportsPurpose || values.String("runtimeId") != "" || values.String("conversationType") != string(workspaceagent.ConversationTypeAssistantChat) {
			return workspaceagent.AvailableModels{}, workspaceagent.ErrInvalid
		}
		return catalog.ListManagedRoleModels(ctx, principal, values.String("workspaceId"))
	}
	if purpose != "" {
		return workspaceagent.AvailableModels{}, workspaceagent.ErrInvalid
	}
	return service.ListAvailableModels(ctx, principal, values.String("workspaceId"), workspaceagent.ConversationType(values.String("conversationType")), values.String("runtimeId"))
}
