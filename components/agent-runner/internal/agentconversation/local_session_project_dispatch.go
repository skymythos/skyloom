package agentconversation

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/projectdispatch"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type localProjectDispatchLookup struct {
	WorkItemID        string `json:"workItemId"`
	OperationRevision uint64 `json:"operationRevision,omitempty"`
}

type localProjectDispatchStop struct {
	WorkItemID        string `json:"workItemId"`
	OperationRevision uint64 `json:"operationRevision"`
	ExpectedRevision  uint64 `json:"expectedRevision"`
	RequestSHA256     string `json:"requestSha256"`
}

func (scope *localSessionTools) callProjectDispatchTool(ctx context.Context, turn api.Turn, project localProjectScope, name string, raw json.RawMessage, sourceID string) (json.RawMessage, error) {
	authority, err := scope.localDispatchAuthority(turn, project)
	if err != nil {
		return nil, err
	}
	switch name {
	case native.SessionToolProjectThreadDispatch:
		return scope.registerProjectDispatch(ctx, turn, project, authority, raw)
	case native.SessionToolProjectThreadDispatchGet:
		return scope.getProjectDispatch(ctx, authority, raw)
	case native.SessionToolProjectThreadDispatchStop:
		return scope.stopProjectDispatch(ctx, turn.ID, authority, raw, sourceID)
	default:
		return nil, ErrInvalid
	}
}

func (scope *localSessionTools) localDispatchAuthority(turn api.Turn, project localProjectScope) (native.ProjectDispatchAuthority, error) {
	if scope.dispatch == nil {
		return native.ProjectDispatchAuthority{}, ErrForbidden
	}
	authority := *scope.dispatch
	if !localDispatchRequestMatches(scope.request, turn) ||
		!localDispatchAuthorityMatchesTurn(scope.store.owner, authority, turn) ||
		!localDispatchProjectMatches(authority, turn, project) {
		return native.ProjectDispatchAuthority{}, ErrForbidden
	}
	return authority, nil
}

func localDispatchRequestMatches(request native.RunRequest, turn api.Turn) bool {
	return turn.ID == request.TurnID && turn.WorkspaceID == request.WorkspaceID && turn.ConversationID == request.ConversationID
}

func localDispatchAuthorityMatchesTurn(owner string, authority native.ProjectDispatchAuthority, turn api.Turn) bool {
	return turn.UserID == authority.UserID && authority.UserID == owner && authority.WorkspaceID == turn.WorkspaceID &&
		authority.ParentConversationID == turn.ConversationID
}

func localDispatchProjectMatches(authority native.ProjectDispatchAuthority, turn api.Turn, project localProjectScope) bool {
	conversation := project.conversation
	return conversation.ID == turn.ConversationID && conversation.WorkspaceID == turn.WorkspaceID &&
		conversation.UserID == authority.UserID && conversation.ProjectID == authority.ProjectID &&
		project.project.ID == authority.ProjectID
}

type localDispatchRejection struct {
	Status                string   `json:"status"`
	Code                  string   `json:"code"`
	Message               string   `json:"message"`
	InvalidRepositories   []string `json:"invalidRepositories,omitempty"`
	AvailableRepositories []string `json:"availableRepositories,omitempty"`
}

type localDispatchPreparation struct {
	record    api.ProjectDispatchRecord
	rejection *localDispatchRejection
}

func (scope *localSessionTools) registerProjectDispatch(ctx context.Context, turn api.Turn, project localProjectScope, authority native.ProjectDispatchAuthority, raw json.RawMessage) (json.RawMessage, error) {
	input, digest, err := localDispatchInput(raw, authority)
	if err != nil {
		return nil, err
	}
	lookup := localProjectDispatchLookup{WorkItemID: input.WorkItemID, OperationRevision: input.OperationRevision}
	prior, found, err := scope.existingProjectDispatch(ctx, authority, lookup, digest)
	if err != nil {
		return nil, err
	}
	if found {
		return prior, nil
	}
	prepared, err := scope.prepareProjectDispatchOutcome(ctx, raw)
	if err != nil {
		return nil, err
	}
	if prepared.rejection != nil {
		return json.Marshal(prepared.rejection)
	}
	return scope.registerPreparedProjectDispatch(ctx, turn, project, authority, input, digest, lookup, prepared.record)
}

func (scope *localSessionTools) existingProjectDispatch(ctx context.Context, authority native.ProjectDispatchAuthority, lookup localProjectDispatchLookup, digest string) (json.RawMessage, bool, error) {
	prior, err := scope.readProjectDispatch(ctx, authority, lookup)
	if errors.Is(err, ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if prior.InputSHA256 != digest {
		return nil, false, ErrConflict
	}
	result, err := json.Marshal(prior.Operation)
	return result, true, err
}

func (scope *localSessionTools) registerPreparedProjectDispatch(ctx context.Context, turn api.Turn, project localProjectScope, authority native.ProjectDispatchAuthority, input api.ProjectDispatchRequest, digest string, lookup localProjectDispatchLookup, prepared api.ProjectDispatchRecord) (json.RawMessage, error) {
	if err := validatePreparedProjectDispatch(prepared, input, digest, authority, turn, project); err != nil {
		return nil, err
	}
	if err := scope.validateDispatchSource(ctx, authority, turn.ID, prepared.SourceMessageID); err != nil {
		return nil, err
	}
	if scope.questionInFlight.Load() {
		return nil, ErrConflict
	}
	if _, err := scope.currentTurn(ctx, false); err != nil {
		return nil, err
	}
	return scope.commitPreparedProjectDispatch(ctx, turn, authority, lookup, prepared)
}

func (scope *localSessionTools) commitPreparedProjectDispatch(ctx context.Context, turn api.Turn, authority native.ProjectDispatchAuthority, lookup localProjectDispatchLookup, prepared api.ProjectDispatchRecord) (json.RawMessage, error) {
	planned := turn.WorkMode == "plan"
	if planned != (prepared.Operation.Phase == "planned") {
		return nil, ErrForbidden
	}
	if planned {
		return json.Marshal(prepared.Operation)
	}
	createCtx := context.WithValue(ctx, dispatchRunningSourceKey{}, true)
	value, err := scope.store.ProjectDispatch(createCtx, api.Request{Operation: api.DispatchCreate, WorkspaceID: authority.WorkspaceID, Value: encode(api.ProjectDispatchCommand{Authority: authority, Record: &prepared})})
	if err != nil {
		return nil, err
	}
	return marshalProjectDispatchOperation(value, authority, lookup)
}

func localDispatchInput(raw json.RawMessage, authority native.ProjectDispatchAuthority) (api.ProjectDispatchRequest, string, error) {
	var input api.ProjectDispatchRequest
	if decodeSessionObject(raw, &input) != nil {
		return input, "", ErrInvalid
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return input, "", ErrInvalid
	}
	for _, field := range []string{"workspaceId", "projectId", "parentConversationId"} {
		if _, exists := fields[field]; exists {
			return input, "", ErrForbidden
		}
	}
	input.WorkspaceID, input.ProjectID, input.ParentConversationID = authority.WorkspaceID, authority.ProjectID, authority.ParentConversationID
	normalized, err := projectdispatch.Normalize(input)
	if err != nil {
		return input, "", ErrInvalid
	}
	return normalized, projectdispatch.InputDigest(normalized), nil
}

func validatePreparedProjectDispatch(record api.ProjectDispatchRecord, input api.ProjectDispatchRequest, digest string, authority native.ProjectDispatchAuthority, turn api.Turn, project localProjectScope) error {
	frozenInput, err := projectdispatch.Normalize(record.Input)
	if err != nil {
		return ErrForbidden
	}
	frozenInput.SourceTurnID = ""
	input.SourceTurnID = ""
	if !preparedProjectDispatchInputMatches(record, frozenInput, input, digest) ||
		!preparedProjectDispatchContextMatches(record, authority, turn, project) ||
		!preparedProjectDispatchOperationMatches(record, authority, input) {
		return ErrForbidden
	}
	return nil
}

func preparedProjectDispatchInputMatches(record api.ProjectDispatchRecord, frozenInput, input api.ProjectDispatchRequest, digest string) bool {
	return record.InputSHA256 == digest && reflect.DeepEqual(frozenInput, input)
}

func preparedProjectDispatchContextMatches(record api.ProjectDispatchRecord, authority native.ProjectDispatchAuthority, turn api.Turn, project localProjectScope) bool {
	return record.Authority == authority && record.SourceTurn == turn.ID && record.SourceMessageID != "" &&
		record.EnvironmentGeneration == project.conversation.EnvironmentGeneration
}

func preparedProjectDispatchOperationMatches(record api.ProjectDispatchRecord, authority native.ProjectDispatchAuthority, input api.ProjectDispatchRequest) bool {
	return preparedProjectDispatchOperationOwnerMatches(record, authority) && preparedProjectDispatchOperationScopeMatches(record, authority, input)
}

func preparedProjectDispatchOperationOwnerMatches(record api.ProjectDispatchRecord, authority native.ProjectDispatchAuthority) bool {
	operation := record.Operation
	return operation.UserID == authority.UserID && operation.OrganizationID == authority.OrganizationID &&
		operation.WorkspaceID == authority.WorkspaceID && operation.ProjectID == authority.ProjectID
}

func preparedProjectDispatchOperationScopeMatches(record api.ProjectDispatchRecord, authority native.ProjectDispatchAuthority, input api.ProjectDispatchRequest) bool {
	operation := record.Operation
	return operation.ParentConversationID == authority.ParentConversationID && operation.WorkItemID == input.WorkItemID &&
		operation.OperationRevision == input.OperationRevision && operation.ID == projectdispatch.ID(authority, input)
}

func (scope *localSessionTools) prepareProjectDispatchOutcome(ctx context.Context, raw json.RawMessage) (localDispatchPreparation, error) {
	callCtx, cancel := context.WithTimeout(ctx, sessionAuthorizationTimeout)
	defer cancel()
	// 仅复用端点形状校验，不授予 v1 工具或派发能力。
	validation := &native.SessionTools{Version: native.SessionToolsVersion, Tools: []string{native.SessionToolSkillRead}, Authorization: scope.prepareEndpoint}
	if !native.ValidSessionTools(validation) {
		return localDispatchPreparation{}, ErrForbidden
	}
	client, err := openSessionAuthorization(callCtx, scope.prepareEndpoint)
	if err != nil {
		return localDispatchPreparation{}, ErrForbidden
	}
	defer func() { _ = client.Close() }()
	result, err := client.CallTool(callCtx, &mcp.CallToolParams{Name: native.SessionDispatchPrepareToolName, Arguments: raw})
	if err != nil {
		return localDispatchPreparation{}, err
	}
	if result == nil || result.IsError || result.StructuredContent == nil {
		return localDispatchPreparation{}, ErrForbidden
	}
	return decodePreparedDispatchOutcome(result.StructuredContent)
}

func decodePreparedDispatchOutcome(content any) (localDispatchPreparation, error) {
	var out localDispatchPreparation
	value, err := json.Marshal(content)
	if err != nil {
		return out, ErrForbidden
	}
	rejection, isRejection, err := parseLocalDispatchRejection(value)
	if err != nil {
		return out, err
	}
	if isRejection {
		out.rejection = rejection
		return out, nil
	}
	if json.Unmarshal(value, &out.record) != nil {
		return out, ErrForbidden
	}
	return out, nil
}

// parseLocalDispatchRejection 仅放行来自控制面的已知零写入拒绝，阻止未知或伪造的拒绝载荷跳过注册校验。
// input → output：
//   - status=="rejected" 且 code 为 invalid_repository_selection/model_runtime_unavailable、message 非空 → (rejection, true, nil)
//   - status=="rejected" 但含未知字段、非法 code 或空 message → (nil, true, ErrForbidden)
//   - 非 rejected 对象 → (nil, false, nil)
func parseLocalDispatchRejection(raw json.RawMessage) (*localDispatchRejection, bool, error) {
	var probe struct {
		Status string `json:"status"`
	}
	_ = json.Unmarshal(raw, &probe)
	if probe.Status != "rejected" {
		return nil, false, nil
	}
	var rejection localDispatchRejection
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&rejection) != nil || decoder.Decode(new(any)) != io.EOF {
		return nil, true, ErrForbidden
	}
	if (rejection.Code != "invalid_repository_selection" && rejection.Code != "model_runtime_unavailable") || strings.TrimSpace(rejection.Message) == "" {
		return nil, true, ErrForbidden
	}
	return &rejection, true, nil
}

func (scope *localSessionTools) getProjectDispatch(ctx context.Context, authority native.ProjectDispatchAuthority, raw json.RawMessage) (json.RawMessage, error) {
	lookup, err := decodeProjectDispatchLookup(raw)
	if err != nil {
		return nil, err
	}
	record, err := scope.readProjectDispatch(ctx, authority, lookup)
	if err != nil {
		return nil, err
	}
	return json.Marshal(record.Operation)
}

func (scope *localSessionTools) stopProjectDispatch(ctx context.Context, turnID string, authority native.ProjectDispatchAuthority, raw json.RawMessage, sourceID string) (json.RawMessage, error) {
	stop, err := decodeProjectDispatchStop(raw)
	if err != nil {
		return nil, err
	}
	lookup := localProjectDispatchLookup{WorkItemID: stop.WorkItemID, OperationRevision: stop.OperationRevision}
	requestID, err := dispatchStopRequestID(turnID, sourceID)
	if err != nil {
		return nil, err
	}
	decision := &api.ProjectDispatchDecision{WorkspaceID: authority.WorkspaceID, ProjectID: authority.ProjectID, ParentConversationID: authority.ParentConversationID, WorkItemID: stop.WorkItemID, OperationRevision: stop.OperationRevision, ExpectedRevision: stop.ExpectedRevision, RequestSHA256: stop.RequestSHA256, Decision: "cancel", RequestID: requestID}
	command := api.ProjectDispatchCommand{Authority: authority, Decision: decision}
	value, err := scope.store.ProjectDispatch(ctx, api.Request{Operation: api.DispatchCancel, WorkspaceID: authority.WorkspaceID, Value: encode(command)})
	if err != nil {
		return nil, err
	}
	return marshalProjectDispatchOperation(value, authority, lookup)
}

func dispatchStopRequestID(turnID, sourceID string) (string, error) {
	if strings.TrimSpace(turnID) == "" || strings.TrimSpace(sourceID) == "" || len(sourceID) > 512 {
		return "", ErrConflict
	}
	sum := sha256.Sum256([]byte(turnID + "\x00" + native.SessionToolProjectThreadDispatchStop + "\x00" + sourceID))
	return "thread-tool-" + hex.EncodeToString(sum[:]), nil
}

func decodeProjectDispatchLookup(raw json.RawMessage) (localProjectDispatchLookup, error) {
	var lookup localProjectDispatchLookup
	if decodeSessionObject(raw, &lookup) != nil || !projectdispatch.ValidWorkItemID(lookup.WorkItemID) {
		return lookup, ErrInvalid
	}
	return lookup, nil
}

func decodeProjectDispatchStop(raw json.RawMessage) (localProjectDispatchStop, error) {
	var stop localProjectDispatchStop
	if decodeSessionObject(raw, &stop) != nil || !projectdispatch.ValidWorkItemID(stop.WorkItemID) || stop.OperationRevision == 0 || stop.ExpectedRevision == 0 || stop.RequestSHA256 == "" {
		return stop, ErrInvalid
	}
	return stop, nil
}

func (scope *localSessionTools) readProjectDispatch(ctx context.Context, authority native.ProjectDispatchAuthority, lookup localProjectDispatchLookup) (api.ProjectDispatchRecord, error) {
	command := api.ProjectDispatchCommand{Authority: authority, WorkItemID: lookup.WorkItemID, OperationRevision: lookup.OperationRevision}
	value, err := scope.store.ProjectDispatch(ctx, api.Request{Operation: api.DispatchGet, WorkspaceID: authority.WorkspaceID, Value: encode(command)})
	if err != nil {
		return api.ProjectDispatchRecord{}, err
	}
	record, ok := value.(api.ProjectDispatchRecord)
	if !ok || !validLocalProjectDispatchRecord(record, authority, lookup) {
		return api.ProjectDispatchRecord{}, ErrForbidden
	}
	return record, nil
}

func validLocalProjectDispatchRecord(record api.ProjectDispatchRecord, authority native.ProjectDispatchAuthority, lookup localProjectDispatchLookup) bool {
	operation := record.Operation
	return record.Authority == authority && operation.UserID == authority.UserID && operation.OrganizationID == authority.OrganizationID &&
		operation.WorkspaceID == authority.WorkspaceID && operation.ProjectID == authority.ProjectID &&
		operation.ParentConversationID == authority.ParentConversationID && operation.WorkItemID == lookup.WorkItemID &&
		operation.OperationRevision != 0 && (lookup.OperationRevision == 0 || operation.OperationRevision == lookup.OperationRevision)
}

func marshalProjectDispatchOperation(value any, authority native.ProjectDispatchAuthority, lookup localProjectDispatchLookup) (json.RawMessage, error) {
	record, ok := value.(api.ProjectDispatchRecord)
	if !ok || !validLocalProjectDispatchRecord(record, authority, lookup) {
		return nil, ErrForbidden
	}
	return json.Marshal(record.Operation)
}

func (scope *localSessionTools) validateDispatchSource(ctx context.Context, authority native.ProjectDispatchAuthority, turnID, messageID string) error {
	tx, err := scope.store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = scope.store.verifiedSourceMessage(ctx, tx, authority.WorkspaceID, authority.ParentConversationID, turnID, messageID); err != nil {
		return err
	}
	return tx.Commit()
}
