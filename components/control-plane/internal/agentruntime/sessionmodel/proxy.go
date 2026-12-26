package sessionmodel

import (
	"context"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

type Proxy struct {
	ModelProxy *managed.ModelProxy
}

func (p Proxy) Open(ctx context.Context, workspaceID, conversationID, turnID string, model agentbotv1.Model) (agentbotv1.Model, func(), error) {
	if model.SubscriptionRevision != "" || p.ModelProxy == nil {
		return Direct{}.Open(ctx, workspaceID, conversationID, turnID, model)
	}
	validated, _, err := Direct{}.Open(ctx, workspaceID, conversationID, turnID, model)
	if err != nil {
		return agentbotv1.Model{}, nil, err
	}
	leaseToken, proxyURL, err := p.ModelProxy.MintLease(managed.ModelLeaseSpec{
		RunKey:   workspaceID + ":" + conversationID + ":" + turnID,
		Protocol: validated.Protocol,
		BaseURL:  validated.BaseURL,
		APIKey:   strings.TrimSpace(validated.APIKey),
	})
	if err != nil {
		return agentbotv1.Model{}, nil, err
	}
	revoke := func() {
		p.ModelProxy.RevokeLease(leaseToken)
	}
	stop := context.AfterFunc(ctx, revoke)
	validated.BaseURL = llmgateway.RuntimeBaseURL(proxyURL, runnerv1.ModelProtocol(validated.Protocol))
	validated.APIKey = leaseToken
	return validated, func() {
		stop()
		revoke()
	}, nil
}
