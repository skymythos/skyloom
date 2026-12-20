package runnerclient

import (
	"context"
	"encoding/json"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/runner/v1"
)

func (c *V1Client) ReadSessionComposer(ctx context.Context, q runnerport.SessionComposerRequest) (json.RawMessage, error) {
	response, err := c.client.ReadSessionComposer(ctx, &runnerv1.ReadSessionComposerRequest{WorkspaceId: q.WorkspaceID, TaskId: q.TaskID, WorkNodeId: q.WorkNodeID, ExpectedSessionId: q.ExpectedSessionID, RequestedByUserId: q.RequestedByUserID, Kind: q.Kind, ModelSelectionJson: q.ModelSelectionJSON})
	if err != nil {
		return nil, mapV1Error(ctx.Err(), "read session composer", err)
	}
	if len(response.GetDataJson()) > 4<<20 || !json.Valid(response.GetDataJson()) {
		return nil, runnerport.ErrInvalidRequest
	}
	return append(json.RawMessage(nil), response.GetDataJson()...), nil
}
