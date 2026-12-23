package agentconversation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/sessiontools"
	"github.com/google/jsonschema-go/jsonschema"
)

type localProjectArgs struct {
	ThreadID             string                 `json:"threadId"`
	DeliveryID           string                 `json:"deliveryId"`
	DeliveryDigest       string                 `json:"deliveryDigest"`
	RequirementsRevision uint64                 `json:"requirementsRevision"`
	ExecutionGeneration  uint64                 `json:"executionGeneration"`
	Status               api.ThreadReviewStatus `json:"status"`
	Note                 string                 `json:"note"`
	ExpectedRevision     uint64                 `json:"expectedRevision"`
}

func (scope *localSessionTools) executeProjectTool(ctx context.Context, name string, raw json.RawMessage, sourceID string) (json.RawMessage, bool, error) {
	turn, err := scope.authorizedTurn(ctx, name)
	if err != nil {
		return nil, false, err
	}
	project, err := scope.projectScope(ctx, turn, name)
	if err != nil {
		return nil, false, err
	}
	callID := sourceID
	if callID == "" {
		callID, err = sessionToolID("mcp-call-")
		if err != nil {
			return nil, false, err
		}
	}
	if err = scope.usage(ctx, native.RuntimeUsageEvent{Kind: native.RuntimeUsageMCPStart, ID: "skymythos-platform", Name: "SkyMythos Platform", CallID: callID}); err != nil {
		return nil, false, err
	}
	out, recoverable, err := scope.invokeScopedProjectTool(ctx, turn, project, name, raw, sourceID)
	status := "succeeded"
	if err != nil {
		status = "failed"
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		status = "canceled"
	}
	_ = scope.usage(ctx, native.RuntimeUsageEvent{Kind: native.RuntimeUsageMCPEnd, ID: "skymythos-platform", Name: "SkyMythos Platform", CallID: callID, Status: status})
	return out, recoverable, err
}

func (scope *localSessionTools) invokeScopedProjectTool(ctx context.Context, turn api.Turn, project localProjectScope, name string, raw json.RawMessage, sourceID string) (json.RawMessage, bool, error) {
	var out json.RawMessage
	var err error
	if native.IsDispatchSessionTool(name) {
		out, err = scope.callProjectDispatchTool(ctx, turn, project, name, raw, sourceID)
	} else {
		out, err = scope.callProjectTool(ctx, project, name, raw, sourceID)
		if errors.Is(err, sessiontools.ErrProjectToolInvalid) {
			err = errors.Join(err, ErrInvalid)
		}
	}
	recoverable := projectThreadTool(name) || errors.Is(err, sessiontools.ErrProjectToolInvalid)
	if err == nil && validateProjectOutput(name, out) != nil {
		return nil, false, ErrInvalid
	}
	return out, recoverable, err
}

func (scope *localSessionTools) callProjectTool(ctx context.Context, project localProjectScope, name string, raw json.RawMessage, sourceID string) (json.RawMessage, error) {
	if !projectThreadTool(name) {
		bound := sessiontools.ProjectToolScope{UserID: scope.store.owner, WorkspaceID: scope.request.WorkspaceID, ProjectID: project.project.ID, ConversationID: scope.request.ConversationID, TurnID: scope.request.TurnID}
		return sessiontools.ProjectMemory(ctx, func(ctx context.Context, user string, q api.Request) (json.RawMessage, error) {
			if q.ProjectID != bound.ProjectID {
				return nil, ErrForbidden
			}
			return scope.callProjectStore(ctx, user, q)
		}, bound, name, raw)
	}
	var input localProjectArgs
	if decodeSessionObject(raw, &input) != nil {
		return nil, ErrInvalid
	}
	thread, err := scope.ownedProjectThread(ctx, project, input.ThreadID)
	if err != nil {
		return nil, err
	}
	if name == native.SessionToolProjectThreadGet {
		return scope.projectThreadDetail(ctx, thread)
	}
	return scope.projectThreadCommand(ctx, project, thread, name, input, sourceID)
}

func (scope *localSessionTools) callProjectStore(ctx context.Context, user string, q api.Request) (json.RawMessage, error) {
	if user != scope.store.owner || q.WorkspaceID != scope.request.WorkspaceID {
		return nil, ErrForbidden
	}
	value, err := scope.store.ProjectOperation(ctx, q)
	if err != nil {
		return nil, err
	}
	return json.Marshal(value)
}

func (scope *localSessionTools) projectThreadDetail(ctx context.Context, thread api.Thread) (json.RawMessage, error) {
	detail, err := scope.store.Detail(ctx, scope.request.WorkspaceID, thread.ID)
	if err != nil {
		return nil, err
	}
	if detail.Conversation.ThreadID != thread.ID || detail.Conversation.ProjectID != thread.ProjectID || detail.Conversation.ParentConversationID != scope.request.ConversationID {
		return nil, ErrForbidden
	}
	return sessiontools.ProjectThreadDetail(thread, detail)
}

func (scope *localSessionTools) projectThreadCommand(ctx context.Context, project localProjectScope, thread api.Thread, name string, in localProjectArgs, sourceID string) (json.RawMessage, error) {
	q := api.Request{WorkspaceID: scope.request.WorkspaceID, ProjectID: project.project.ID, ConversationID: thread.ID}
	switch name {
	case native.SessionToolProjectThreadDeliveryGet:
		q.Operation = "project.thread.delivery.get"
		q.Value = encode(map[string]string{"deliveryId": in.DeliveryID})
	case native.SessionToolProjectThreadDeliveryCapture:
		q.Operation = "project.thread.delivery.capture"
		q.Value = encode(map[string]string{"deliveryId": in.DeliveryID})
	case native.SessionToolProjectThreadReview:
		if thread.State != api.ThreadActive || strings.TrimSpace(sourceID) == "" || len(sourceID) > 512 {
			return nil, ErrConflict
		}
		sum := sha256.Sum256([]byte(scope.request.TurnID + "\x00" + name + "\x00" + sourceID))
		q.Operation = "project.thread.review"
		q.TurnID = scope.request.TurnID
		q.IdempotencyKey = "thread-tool-" + hex.EncodeToString(sum[:])
		q.Value = encode(api.ThreadReview{Status: in.Status, Source: "agent_tool", Note: strings.TrimSpace(in.Note), DeliveryID: in.DeliveryID, DeliveryDigest: in.DeliveryDigest, RequirementsRevision: in.RequirementsRevision, ExecutionGeneration: in.ExecutionGeneration, ExpectedRevision: in.ExpectedRevision})
	default:
		return nil, ErrInvalid
	}
	value, err := scope.store.ThreadOperation(ctx, q)
	if err != nil {
		return nil, err
	}
	return json.Marshal(value)
}

func validateProjectOutput(name string, raw json.RawMessage) error {
	definition, ok := sessiontools.ProjectTool(name)
	if !ok || len(raw) > definition.MaxOutputBytes {
		return ErrInvalid
	}
	var object map[string]any
	if json.Unmarshal(raw, &object) != nil || object == nil {
		return ErrInvalid
	}
	var schema jsonschema.Schema
	if json.Unmarshal([]byte(definition.OutputSchema), &schema) != nil {
		return ErrInvalid
	}
	resolved, err := schema.Resolve(nil)
	if err != nil || resolved.Validate(object) != nil {
		return ErrInvalid
	}
	return nil
}
