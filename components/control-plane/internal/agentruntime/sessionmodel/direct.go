package sessionmodel

import (
	"context"
	"errors"
	"net/url"
	"strings"

	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

// Direct validates and prepares the frozen Gateway configuration for the
// Sandbox. Model traffic and credentials never require a Control Plane proxy.
// The close callback satisfies the execution lifecycle contract; it does not
// revoke the upstream credential, whose ownership remains with its issuer.
type Direct struct{}

func (Direct) Open(ctx context.Context, workspaceID, conversationID, turnID string, model agentbotv1.Model) (agentbotv1.Model, func(), error) {
	if model.SubscriptionRevision != "" {
		if ctx == nil || workspaceID == "" || conversationID == "" || turnID == "" {
			return agentbotv1.Model{}, nil, errors.New("invalid Agent Session subscription scope")
		}
		runtimeID := "qwen"
		if model.ProviderID == agentbotv1.OpenAISubscriptionProvider {
			runtimeID = "pi"
		}
		if err := model.ValidateSubscription(runtimeID); err != nil {
			return agentbotv1.Model{}, nil, err
		}
		if err := ctx.Err(); err != nil {
			return agentbotv1.Model{}, nil, err
		}
		return model, func() {}, nil
	}
	protocol := runnerv1.ModelProtocol(model.Protocol)
	upstream, err := url.Parse(strings.TrimRight(strings.TrimSpace(model.BaseURL), "/"))
	if ctx == nil || workspaceID == "" || conversationID == "" || turnID == "" || model.ModelID == "" || model.APIKey == "" ||
		!protocol.Valid() || err != nil || upstream.User != nil ||
		(upstream.Scheme != "http" && upstream.Scheme != "https") || upstream.Host == "" || upstream.RawQuery != "" || upstream.Fragment != "" ||
		strings.ContainsAny(model.APIKey+model.ModelID, "\x00\r\n") {
		return agentbotv1.Model{}, nil, errors.New("invalid Agent Session model configuration")
	}
	if err := ctx.Err(); err != nil {
		return agentbotv1.Model{}, nil, err
	}
	model.BaseURL = llmgateway.RuntimeBaseURL(upstream.String(), protocol)
	return model, func() {}, nil
}
