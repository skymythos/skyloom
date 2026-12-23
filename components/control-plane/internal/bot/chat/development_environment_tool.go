package workspaceagent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
)

const (
	DevelopmentEnvironmentsListToolName    = "development_environments_list"
	DevelopmentEnvironmentsListToolVersion = "v1"
)

type DevelopmentEnvironmentQueryService interface {
	List(context.Context, identity.Principal) ([]developmentenvironment.Environment, error)
}

type DevelopmentEnvironmentReceiptVerifier struct {
	service DevelopmentEnvironmentQueryService
}

func NewDevelopmentEnvironmentReceiptVerifier(service DevelopmentEnvironmentQueryService) (*DevelopmentEnvironmentReceiptVerifier, error) {
	if service == nil {
		return nil, ErrInvalid
	}
	return &DevelopmentEnvironmentReceiptVerifier{service: service}, nil
}

func (verifier *DevelopmentEnvironmentReceiptVerifier) VerifyActionReceipt(ctx context.Context, principal identity.Principal, proposal ActionProposal, result ActionResult) (ActionResult, error) {
	if verifier == nil || verifier.service == nil || proposal.Kind != ActionDevelopmentEnvironmentCreate || proposal.WorkspaceID == "" || proposal.UserID != principal.SubjectID || result.ResourceKind != "development_environment" {
		return ActionResult{}, ErrInvalid
	}
	digest := sha256.Sum256([]byte(proposal.ID))
	expectedID := fmt.Sprintf("%x", digest[:8])
	if result.ResourceID != expectedID {
		return ActionResult{}, ErrInvalid
	}
	values, err := verifier.service.List(ctx, principal)
	if err != nil {
		return ActionResult{}, err
	}
	for _, value := range values {
		if value.ID == expectedID && value.OwnerID == principal.SubjectID {
			return ActionResult{ResourceKind: "development_environment", ResourceID: expectedID, Link: fmt.Sprintf("/w/%s/development-environments", proposal.WorkspaceID)}, nil
		}
	}
	return ActionResult{}, ErrNotFound
}

func NewDevelopmentEnvironmentsListQueryTool(service DevelopmentEnvironmentQueryService) (QueryToolRegistration, error) {
	if service == nil {
		return QueryToolRegistration{}, ErrInvalidQueryTool
	}
	executor := QueryToolExecutorFunc(func(ctx context.Context, call QueryToolCall) (json.RawMessage, error) {
		principal, ok := identity.PrincipalFromContext(ctx)
		if !ok || !principal.CanAccessWorkspace(call.WorkspaceID) {
			return nil, ErrQueryToolAuthorization
		}
		values, err := service.List(ctx, principal)
		if err != nil {
			return nil, err
		}
		type summary struct {
			ID                   string    `json:"id"`
			Name                 string    `json:"name"`
			Size                 string    `json:"size"`
			ImageTemplateID      string    `json:"imageTemplateId"`
			OperatingSystem      string    `json:"operatingSystem"`
			Status               string    `json:"status"`
			Ready                bool      `json:"ready"`
			DesiredState         string    `json:"desiredState"`
			CreatedAt            time.Time `json:"createdAt"`
			IdleTimeoutMinutes   *int      `json:"idleTimeoutMinutes"`
			AgentCLIProvisioning string    `json:"agentCliProvisioning"`
		}
		summaries := make([]summary, 0, len(values))
		for _, value := range values {
			summaries = append(summaries, summary{ID: value.ID, Name: value.Name, Size: value.Size, ImageTemplateID: value.ImageTemplateID, OperatingSystem: value.OperatingSystem, Status: value.Status, Ready: value.Ready, DesiredState: value.DesiredState, CreatedAt: value.CreatedAt, IdleTimeoutMinutes: value.IdleTimeoutMinutes, AgentCLIProvisioning: value.AgentCLIProvisioning})
		}
		return json.Marshal(map[string]any{"environments": summaries, "count": len(summaries)})
	})
	return QueryToolRegistration{Definition: QueryToolDefinition{
		Name: DevelopmentEnvironmentsListToolName, Version: DevelopmentEnvironmentsListToolVersion,
		Description:  "List the current user's personal Development Environment, including lifecycle and readiness status. The Conversation Workspace only authorizes this query; it does not own the environment. This query never creates, starts, stops, or deletes an environment.",
		InputSchema:  json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"object","required":["environments","count"],"properties":{"environments":{"type":"array","items":{"type":"object","required":["id","name","size","status","ready","desiredState","createdAt"],"properties":{"id":{"type":"string"},"name":{"type":"string"},"size":{"type":"string"},"imageTemplateId":{"type":"string"},"operatingSystem":{"type":"string"},"status":{"type":"string"},"ready":{"type":"boolean"},"desiredState":{"type":"string"},"createdAt":{"type":"string"},"idleTimeoutMinutes":{"type":["integer","null"]},"agentCliProvisioning":{"type":"string"}},"additionalProperties":false}},"count":{"type":"integer","minimum":0}},"additionalProperties":false}`),
		Timeout:      10 * time.Second, MaxOutputBytes: 64 << 10,
	}, Executor: executor}, nil
}
