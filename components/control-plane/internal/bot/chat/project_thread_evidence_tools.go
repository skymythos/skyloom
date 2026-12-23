package workspaceagent

import (
	"context"
	"encoding/json"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func projectThreadEvidenceDefinitions() []agentruntime.RuntimeToolDefinition {
	return []agentruntime.RuntimeToolDefinition{
		localProjectToolDefinition(native.SessionToolProjectThreadDeliveryGet),
		localProjectToolDefinition(native.SessionToolProjectThreadDeliveryCapture),
	}
}
func (a *Application) projectThreadEvidenceTool(ctx context.Context, p iam.Principal, turn Turn, scope projectThreadScope, call agentruntime.RuntimeToolCall, args projectThreadArguments) (json.RawMessage, error) {
	thread, err := a.ownedProjectThread(ctx, p, turn, scope, args.ThreadID)
	if err != nil {
		return nil, err
	}
	operation := "project.thread.delivery.get"
	if call.Name == "project_thread_delivery_capture__v1" {
		operation = "project.thread.delivery.capture"
	}
	return a.ProjectOperation(ctx, p, api.Request{Operation: operation, WorkspaceID: turn.WorkspaceID, ProjectID: scope.project.ID, ConversationID: thread.ID, Value: dispatchPayload(map[string]string{"deliveryId": args.DeliveryID})})
}
