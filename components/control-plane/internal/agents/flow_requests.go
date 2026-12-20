package agentsservice

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

const FlowAPISourcePrefix = "api:"

type FlowCaller struct {
	Kind         string
	TokenID      string
	WorkspaceID  string
	DefinitionID string
	Owner        string
	Principal    iam.Principal
}

type FlowRunReceipt struct {
	RequestID    string `json:"requestId"`
	WorkspaceID  string `json:"workspaceId"`
	DefinitionID string `json:"definitionId"`
	Revision     uint64 `json:"revision"`
	Trigger      string `json:"trigger"`
	Status       string `json:"status"`
	Reason       string `json:"reason"`
	RunID        string `json:"runId"`
	ReceiptURL   string `json:"receiptUrl"`
}

type InputValidationError struct {
	Errors []InputIssue `json:"errors"`
}

type InputIssue struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

func (e *InputValidationError) Error() string { return "flow run inputs are invalid" }
func (e *InputValidationError) Unwrap() error { return ErrInvalidInputs }

func (q *EventQueue) RequestFlowRun(ctx context.Context, caller FlowCaller, workspace, definition string, revision uint64, inputs map[string]any, key string) (FlowRunReceipt, bool, error) {
	source, err := flowRequestSource(caller, workspace, definition)
	if err != nil {
		return FlowRunReceipt{}, false, err
	}
	if key == "" || len(key) > 200 {
		return FlowRunReceipt{}, false, ErrInvalid
	}
	digest := flowRequestDigest(definition, revision, inputs)
	if receipt, found, readErr := q.flowRequest(ctx, workspace, source, key, digest); found || readErr != nil {
		return receipt, found, readErr
	}
	if err = q.validateTokenFlowRequest(ctx, caller, workspace, definition); err != nil {
		return FlowRunReceipt{}, false, err
	}
	published, err := q.flowRequestRevision(ctx, workspace, definition, revision, inputs)
	if err != nil {
		return FlowRunReceipt{}, false, err
	}
	target := automation.Subscription{ID: caller.Kind, WorkspaceID: workspace, DefinitionID: definition,
		Revision: published.Definition.Revision, CreatedBy: caller.Owner, Inputs: inputs}
	data := map[string]any{"target": target, "requestDigest": digest}
	if caller.Kind == "token" {
		data["tokenId"] = caller.TokenID
	}
	event := automation.Event{ID: key, WorkspaceID: workspace, Source: source, Type: "cowork.run.requested", Data: data}
	return q.acceptFlowRequest(ctx, event, digest)
}

func (q *EventQueue) flowRequestRevision(ctx context.Context, workspace, definition string, revision uint64, inputs map[string]any) (automation.Revision, error) {
	published, err := q.flowRevision(ctx, workspace, definition, revision)
	if err != nil {
		return automation.Revision{}, err
	}
	if stateInputSupplied(published.Definition, inputs) {
		return automation.Revision{}, ErrInvalid
	}
	if err := automation.ValidateDefinitionParameters(published.Definition, inputs); err != nil {
		return automation.Revision{}, inputValidationError(err)
	}
	return published, nil
}

func (q *EventQueue) validateTokenFlowRequest(ctx context.Context, caller FlowCaller, workspace, definition string) error {
	if caller.Kind != "token" {
		return nil
	}
	record, err := q.Store.GetFlow(ctx, workspace, definition)
	if err != nil {
		return err
	}
	if record.Paused {
		return ErrFlowPaused
	}
	return nil
}

func (q *EventQueue) FlowRunReceipt(ctx context.Context, caller FlowCaller, workspace, key string) (FlowRunReceipt, error) {
	source, err := flowCallerSource(caller, workspace)
	if err != nil {
		return FlowRunReceipt{}, err
	}
	eventReceipt, err := q.Receipt(ctx, workspace, source, key)
	if err != nil {
		return FlowRunReceipt{}, err
	}
	return projectFlowRunReceipt(eventReceipt), nil
}

func (q *EventQueue) acceptFlowRequest(ctx context.Context, event automation.Event, digest string) (FlowRunReceipt, bool, error) {
	if _, err := q.Accept(ctx, event); err != nil {
		if errors.Is(err, ErrConflict) {
			return q.flowRequest(ctx, event.WorkspaceID, event.Source, event.ID, digest)
		}
		return FlowRunReceipt{}, false, err
	}
	receipt, _, err := q.flowRequest(ctx, event.WorkspaceID, event.Source, event.ID, digest)
	return receipt, false, err
}

func (q *EventQueue) flowRequest(ctx context.Context, workspace, source, key, digest string) (FlowRunReceipt, bool, error) {
	eventReceipt, err := q.Receipt(ctx, workspace, source, key)
	if errors.Is(err, ErrNotFound) {
		return FlowRunReceipt{}, false, nil
	}
	if err != nil {
		return FlowRunReceipt{}, false, err
	}
	stored, _ := eventReceipt.Event.Data["requestDigest"].(string)
	if stored != digest {
		return FlowRunReceipt{}, false, ErrConflict
	}
	return projectFlowRunReceipt(eventReceipt), true, nil
}

func (q *EventQueue) flowRevision(ctx context.Context, workspace, definition string, revision uint64) (automation.Revision, error) {
	if revision == 0 {
		return q.Store.LatestRevision(ctx, workspace, definition)
	}
	return q.Store.GetRevision(ctx, workspace, definition, revision)
}

func projectFlowRunReceipt(receipt automation.EventReceipt) FlowRunReceipt {
	target := automation.Subscription{}
	raw, _ := json.Marshal(receipt.Event.Data["target"])
	_ = json.Unmarshal(raw, &target)
	trigger := "manual"
	if strings.HasPrefix(receipt.Event.Source, FlowAPISourcePrefix) {
		trigger = "api"
	}
	result := FlowRunReceipt{RequestID: receipt.Event.ID, WorkspaceID: receipt.Event.WorkspaceID,
		DefinitionID: target.DefinitionID, Revision: target.Revision, Trigger: trigger, Status: receipt.Status,
		ReceiptURL: "/api/v1/agent-flows/run-receipt?workspaceId=" + url.QueryEscape(receipt.Event.WorkspaceID) + "&requestId=" + url.QueryEscape(receipt.Event.ID)}
	if len(receipt.Routes) == 1 {
		result.Status, result.Reason, result.RunID = receipt.Routes[0].Status, receipt.Routes[0].Failure, receipt.Routes[0].RunID
	}
	return result
}

func flowRequestSource(caller FlowCaller, workspace, definition string) (string, error) {
	source, err := flowCallerSource(caller, workspace)
	if err != nil {
		return "", err
	}
	if caller.Kind == "token" && caller.DefinitionID != "" && caller.DefinitionID != definition {
		return "", ErrForbidden
	}
	return source, nil
}

func flowCallerSource(caller FlowCaller, workspace string) (string, error) {
	switch caller.Kind {
	case "token":
		if caller.TokenID == "" || caller.Owner == "" || caller.WorkspaceID != workspace {
			return "", ErrForbidden
		}
		return FlowAPISourcePrefix + caller.TokenID, nil
	case "user":
		if !allowed(caller.Principal, workspace, true) {
			return "", ErrForbidden
		}
		return "manual:" + caller.Principal.SubjectID, nil
	default:
		return "", ErrForbidden
	}
}

func inputValidationError(err error) error {
	message := err.Error()
	path := "/inputs"
	if start := strings.IndexByte(message, '"'); start >= 0 {
		if end := strings.IndexByte(message[start+1:], '"'); end >= 0 {
			path += "/" + strings.ReplaceAll(message[start+1:start+1+end], "~", "~0")
		}
	}
	return &InputValidationError{Errors: []InputIssue{{Path: path, Message: message}}}
}

func flowRequestDigest(definition string, revision uint64, inputs map[string]any) string {
	raw, _ := json.Marshal(struct {
		DefinitionID string         `json:"definitionId"`
		Revision     uint64         `json:"requestedRevision"`
		Inputs       map[string]any `json:"inputs"`
	}{definition, revision, inputs})
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}
