package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (a *Application) prepareThreadCreation(ctx context.Context, principal iam.Principal, repository projectRepository, request api.Request) (api.Request, error) {
	lookup := request
	lookup.Operation = "project.thread.lookup"
	_, err := repository.CallProject(ctx, principal.SubjectID, lookup)
	if err == nil {
		request.Operation = "project.thread.resume"
		return request, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return request, err
	}
	if err = a.validateThreadExecution(ctx, principal, request); err != nil {
		return request, err
	}
	return request, a.syncThreadRepositories(ctx, principal, request)
}

func (a *Application) validateThreadExecution(ctx context.Context, principal iam.Principal, request api.Request) error {
	var input api.ThreadCreate
	if json.Unmarshal(request.Value, &input) != nil {
		return ErrInvalid
	}
	runtimeID := input.RuntimeID
	if runtimeID == "" {
		runtimeID = "pi"
	}
	if !validAgentRuntime(runtimeID) || runtimeID != strings.TrimSpace(runtimeID) {
		return ErrInvalid
	}
	if input.ModelRef == nil {
		return nil
	}
	model := input.ModelRef
	if !validThreadModelReference(model) {
		return ErrInvalid
	}
	locker, ok := a.executionModels(ConversationTypeAgentSession).(selectedModelLocker)
	if !ok {
		return ErrCapabilityUnavailable
	}
	ctx = llmgateway.WithWorkspaceModelScope(iam.WithPrincipal(ctx, principal), request.WorkspaceID)
	_, err := locker.LockModel(ctx, ModelRef{GatewayID: model.GatewayID, Model: model.Model}, runtimeID)
	return err
}

func validThreadModelReference(model *api.ThreadModelRef) bool {
	return model.GatewayID != "" && model.GatewayID == strings.TrimSpace(model.GatewayID) && len(model.GatewayID) <= 200 && model.Model != "" && model.Model == strings.TrimSpace(model.Model) && len(model.Model) <= 512 && !strings.ContainsAny(model.GatewayID+model.Model, "\x00\n\r")
}
