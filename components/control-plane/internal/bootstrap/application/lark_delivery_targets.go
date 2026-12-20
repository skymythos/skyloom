package application

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	httpresponse "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

// deliveryNameSource 把已知发送者的 open_id 解析成显示名。解析不到时返回空字符串。
type deliveryNameSource interface {
	DisplayName(ctx context.Context, provider, tenantID, subject string) (string, error)
}

type deliveryTargetOption struct {
	PlatformBotID  string `json:"platformBotId,omitempty"`
	Kind           string `json:"kind"`
	Label          string `json:"label"`
	ExternalChatID string `json:"externalChatId,omitempty"`
	ExternalUserID string `json:"externalUserId,omitempty"`
}

type larkDeliveryNames struct {
	identity *iam.Service
	source   imgateway.ConfigSource
}

func (names larkDeliveryNames) DisplayName(ctx context.Context, provider, tenantID, subject string) (string, error) {
	if names.identity == nil || names.source == nil {
		return "", nil
	}
	config, err := names.source.ResolveChannel(ctx)
	if err != nil || !config.Enabled || config.Provider != provider || config.TenantID != tenantID {
		return "", err
	}
	principal, err := names.identity.ResolveLinkedPrincipal(ctx, iam.ExternalIdentity{OrganizationID: config.OrganizationID, ConnectionID: config.OrganizationID + ":" + config.Provider, Provider: config.Provider, ExternalTenantID: config.TenantID, Issuer: config.Domain, Subject: subject})
	if errors.Is(err, iam.ErrAuthenticationFailed) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(principal.DisplayName), nil
}

// ListDeliveryTargets 列出当前成员可以选择的结果去向：已启用的群、自己的私聊、有显示名的已知成员。
func (handler larkChannelHTTP) ListDeliveryTargets(writer http.ResponseWriter, request *http.Request) {
	principal, ok := iam.PrincipalFromContext(request.Context())
	workspaceID := strings.TrimSpace(request.URL.Query().Get("workspaceId"))
	if !ok || handler.repository == nil || !principal.CanAccessWorkspace(workspaceID) {
		larkBindingFailure(writer, request, http.StatusForbidden, "lark_chat_binding_forbidden")
		return
	}
	bindings, err := handler.repository.ListChatBindings(request.Context(), workspaceID)
	if err != nil {
		larkBindingFailure(writer, request, http.StatusInternalServerError, "lark_chat_binding_failed")
		return
	}
	options := chatDeliveryOptions(bindings, principal.SubjectID)
	users, err := handler.userDeliveryOptions(request.Context(), workspaceID)
	if err != nil {
		larkBindingFailure(writer, request, http.StatusInternalServerError, "lark_chat_binding_failed")
		return
	}
	options = append(options, users...)
	if handler.platformNotifications != nil {
		option, err := handler.platformNotifications.Option(request.Context(), principal.SubjectID)
		if err != nil {
			larkBindingFailure(writer, request, http.StatusInternalServerError, "lark_chat_binding_failed")
			return
		}
		if option != nil {
			options = append(options, *option)
		}
	}
	httpresponse.List(writer, request, http.StatusOK, options, len(options))
}

func chatDeliveryOptions(bindings []conversation.ChatBinding, callerID string) []deliveryTargetOption {
	options := []deliveryTargetOption{}
	for _, binding := range bindings {
		if !binding.Enabled {
			continue
		}
		if binding.IsGroup() {
			options = append(options, deliveryTargetOption{Kind: "group", Label: binding.ExternalChatID, ExternalChatID: binding.ExternalChatID})
			continue
		}
		if binding.UserID == callerID {
			options = append(options, deliveryTargetOption{Kind: "direct", Label: "我和机器人的私聊", ExternalChatID: binding.ExternalChatID})
		}
	}
	return options
}

func (handler larkChannelHTTP) userDeliveryOptions(ctx context.Context, workspaceID string) ([]deliveryTargetOption, error) {
	if handler.names == nil {
		return nil, nil
	}
	provider, tenantID, scoped := handler.channelScope(ctx)
	if !scoped {
		return nil, nil
	}
	senders, err := handler.repository.ListKnownSenders(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	return namedUserOptions(ctx, handler.names, senders, provider, tenantID)
}

func namedUserOptions(ctx context.Context, names deliveryNameSource, senders []conversation.KnownSender, provider, tenantID string) ([]deliveryTargetOption, error) {
	options := []deliveryTargetOption{}
	for _, sender := range senders {
		if sender.Provider != provider || sender.TenantID != tenantID {
			continue
		}
		name, err := names.DisplayName(ctx, sender.Provider, sender.TenantID, sender.ExternalUserID)
		if err != nil {
			return nil, err
		}
		name = strings.TrimSpace(name)
		if name == "" || name == sender.ExternalUserID {
			continue
		}
		options = append(options, deliveryTargetOption{Kind: "user", Label: name, ExternalUserID: sender.ExternalUserID})
	}
	return options, nil
}
