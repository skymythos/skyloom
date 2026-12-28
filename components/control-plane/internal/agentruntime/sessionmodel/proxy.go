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
	lane := "session"
	if strings.HasSuffix(turnID, ":smart-approval") {
		lane = "smart-approval"
	}
	slotKey := workspaceID + "\x00" + conversationID + "\x00" + lane + "\x00" + validated.Protocol
	leaseToken, proxyURL, revokeGrant, err := p.ModelProxy.OpenSessionLease(slotKey, managed.ModelLeaseSpec{
		RunKey:   workspaceID + ":" + conversationID + ":" + turnID,
		Protocol: validated.Protocol,
		BaseURL:  validated.BaseURL,
		APIKey:   strings.TrimSpace(validated.APIKey),
	})
	if err != nil {
		return agentbotv1.Model{}, nil, err
	}
	revoke := func() {
		_ = revokeGrant()
	}
	stop := context.AfterFunc(ctx, revoke)
	validated.BaseURL = llmgateway.RuntimeBaseURL(proxyURL, runnerv1.ModelProtocol(validated.Protocol))
	validated.APIKey = leaseToken
	return validated, func() {
		stop()
		revoke()
	}, nil
}
