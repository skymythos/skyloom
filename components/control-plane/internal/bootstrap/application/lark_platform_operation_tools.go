package application

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/sessiontools"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/systemskills"
)

const (
	platformSearchTool   = "platform_operations_search__v1"
	platformDescribeTool = "platform_operation_describe__v1"
	platformInvokeTool   = "platform_operation_invoke__v1"
)

func platformOperationToolDefinitions() []agentruntime.RuntimeToolDefinition {
	definitions := []agentruntime.RuntimeToolDefinition{
		{Name: "platform_operations_search", Kind: agentruntime.RuntimeToolQuery, Description: "Discover current SkyMythos platform operations by product, resource, name or intent. Search in English operation names if a Chinese keyword has no match. This is an API catalog, not a grant of permission. Use describe before invoking an operation.", InputSchema: json.RawMessage(`{"type":"object","properties":{"query":{"type":"string","maxLength":2000},"limit":{"type":"integer","minimum":1,"maximum":30}},"additionalProperties":false}`)},
		{Name: "platform_operation_describe", Kind: agentruntime.RuntimeToolQuery, Description: "Read the exact query/body contract, response, side effects and protocol availability of one platform operation. Referenced schema definitions are included. The actual caller's permissions are checked by the API when invoked.", InputSchema: json.RawMessage(`{"type":"object","required":["operationId"],"properties":{"operationId":{"type":"string","minLength":1,"maxLength":200}},"additionalProperties":false}`)},
		{Name: "platform_operation_invoke", Kind: agentruntime.RuntimeToolCommand, Description: "Invoke a previously described operation as the current human user through the real platform handler. Query/body follow its exact schema. No caller-selected URL, headers, identity or cookie. Mutations require the user's explicit intent and keep the original API's confirmation/revision rules. A repeated mutation of the same operation in this inbound request must keep identical parameters. Unknown outcome must be queried, never retried with changed parameters.", InputSchema: json.RawMessage(`{"type":"object","required":["operationId"],"properties":{"operationId":{"type":"string","minLength":1,"maxLength":200},"query":{"type":"object"},"body":{"type":"object"}},"additionalProperties":false}`)},
	}
	for i := range definitions {
		definitions[i].Version = "v1"
		definitions[i].Scope = agentruntime.RuntimeToolScopeIdentity
		definitions[i].OutputSchema = json.RawMessage(`{"type":"object"}`)
		definitions[i].Timeout = 60 * time.Second
		definitions[i].MaxOutputBytes = 1 << 20
	}
	return definitions
}

func larkPlatformDocsToolDefinition() agentruntime.RuntimeToolDefinition {
	return agentruntime.RuntimeToolDefinition{
		Name:           "system_skill_read",
		Version:        "v1",
		Kind:           agentruntime.RuntimeToolQuery,
		Scope:          agentruntime.RuntimeToolScopeIdentity,
		Description:    sessiontools.SkillReadDescription,
		InputSchema:    json.RawMessage(sessiontools.SkillReadInputSchema),
		OutputSchema:   json.RawMessage(sessiontools.SkillReadOutputSchema),
		Timeout:        5 * time.Second,
		MaxOutputBytes: 128 << 10,
	}
}

// platformAssistantToolSession 保存一轮操作发现状态，身份与消息键均由可信入口绑定。
type platformAssistantToolSession struct {
	assistant                      *larkPlatformAssistant
	userID, workspaceID, requestID string
	mu                             sync.Mutex
	described                      map[string]bool
	contracts                      map[string]json.RawMessage
	authority                      *assistantAuthorityRecorder
}
type platformOperationInput struct {
	Query       json.RawMessage `json:"query"`
	Limit       int             `json:"limit"`
	OperationID string          `json:"operationId"`
	Body        json.RawMessage `json:"body"`
}

// tools 将用户和入站请求身份闭包绑定；describe 后才能 invoke，重试不采用模型 call ID。
func (a *larkPlatformAssistant) tools(userID, workspaceID, requestID string, authority ...*assistantAuthorityRecorder) ([]agentruntime.RuntimeTool, error) {
	session := &platformAssistantToolSession{assistant: a, userID: userID, workspaceID: workspaceID, requestID: requestID, described: map[string]bool{}, contracts: map[string]json.RawMessage{}}
	if len(authority) == 1 {
		session.authority = authority[0]
	}
	definitions := append(platformOperationToolDefinitions(), larkPlatformDocsToolDefinition())
	return agentruntime.NewRuntimeTools(definitions, session)
}
func (s *platformAssistantToolSession) ExecuteRuntimeTool(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if call.TurnID != s.requestID || call.WorkspaceID != s.workspaceID {
		return nil, ErrPlatformAssistantInvalid
	}
	if _, err := s.assistant.authorize(ctx, s.userID, s.workspaceID); err != nil {
		return nil, err
	}
	if call.Name == sessiontools.SkillReadToolName {
		result, err := readLarkPlatformDocsSkill(call.Arguments)
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]json.RawMessage{"result": result})
	}
	var input platformOperationInput
	if json.Unmarshal(call.Arguments, &input) != nil {
		return nil, ErrPlatformAssistantInvalid
	}
	result, err := s.execute(ctx, call.Name, input)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]json.RawMessage{"result": result})
}
func (s *platformAssistantToolSession) execute(ctx context.Context, name string, input platformOperationInput) (json.RawMessage, error) {
	switch name {
	case platformSearchTool:
		var query string
		if len(input.Query) > 0 && json.Unmarshal(input.Query, &query) != nil {
			return nil, ErrPlatformAssistantInvalid
		}
		return s.assistant.operations.Search(ctx, s.userID, query, input.Limit)
	case platformDescribeTool:
		result, err := s.assistant.operations.Describe(ctx, s.userID, input.OperationID)
		if err == nil {
			s.mu.Lock()
			s.described[input.OperationID] = true
			s.contracts[input.OperationID] = append(json.RawMessage(nil), result...)
			s.mu.Unlock()
		}
		return result, err
	case platformInvokeTool:
		return s.invoke(ctx, input)
	default:
		return nil, ErrPlatformAssistantInvalid
	}
}
func (s *platformAssistantToolSession) invoke(ctx context.Context, input platformOperationInput) (json.RawMessage, error) {
	s.mu.Lock()
	known := s.described[input.OperationID]
	s.mu.Unlock()
	if !known {
		return json.RawMessage(`{"status":"rejected","reason":"Describe this operation before invoking it."}`), nil
	}
	if s.authority != nil && s.authority.readOnly && !s.assistant.readOnlyOperation(ctx, s.userID, input.OperationID) {
		return json.RawMessage(`{"status":"rejected","reason":"The refreshed report phase is read-only; no mutation was executed."}`), nil
	}
	var query map[string]any
	if len(input.Query) > 0 && json.Unmarshal(input.Query, &query) != nil {
		return nil, ErrPlatformAssistantInvalid
	}
	readOnly, err := s.operationReadOnly(input.OperationID)
	if err != nil {
		return nil, err
	}
	if !readOnly {
		return nil, s.propose(ctx, input, query)
	}
	result, err := s.assistant.operations.Invoke(ctx, s.userID, s.requestID, input.OperationID, query, input.Body)
	if err != nil {
		return nil, err
	}
	return result, s.captureReceipt(input, result)
}

func (s *platformAssistantToolSession) operationReadOnly(id string) (bool, error) {
	s.mu.Lock()
	raw := s.contracts[id]
	s.mu.Unlock()
	var contract struct {
		Operation struct {
			ReadOnly *bool `json:"readOnly"`
		} `json:"operation"`
	}
	if json.Unmarshal(raw, &contract) != nil || contract.Operation.ReadOnly == nil {
		return false, ErrPlatformAssistantInvalid
	}
	return *contract.Operation.ReadOnly, nil
}
func (s *platformAssistantToolSession) propose(ctx context.Context, input platformOperationInput, query map[string]any) error {
	if s.authority == nil || s.authority.confirmation == nil {
		return ErrPlatformAssistantInvalid
	}
	preparer, ok := s.assistant.operations.(assistantOperationPreparer)
	if !ok {
		return ErrPlatformAssistantUnavailable
	}
	prepared, err := preparer.PrepareAssistantOperation(ctx, s.userID, input.OperationID, query, input.Body)
	if err != nil {
		return err
	}
	return s.authority.confirmation.propose(prepared)
}

func (s *platformAssistantToolSession) captureReceipt(input platformOperationInput, result json.RawMessage) error {
	if s.authority == nil {
		return nil
	}
	return s.authority.capture(input.OperationID, input.Query, input.Body, result)
}

func readLarkPlatformDocsSkill(raw json.RawMessage) (json.RawMessage, error) {
	var input sessiontools.SkillRead
	if json.Unmarshal(raw, &input) != nil || input.SkillID != systemskills.PlatformDocsSkillID || input.Offset < 0 {
		return nil, ErrPlatformAssistantInvalid
	}
	meta := systemskills.PlatformDocsMeta()
	source := api.InstructionSource{
		Kind:    "system_skill",
		ID:      systemskills.PlatformDocsSkillID,
		Name:    meta.Name,
		Version: meta.Version,
		Digest:  meta.Digest,
		Enabled: true,
	}
	if input.Path == "" {
		for _, docPath := range systemskills.PlatformDocsPaths() {
			source.Files = append(source.Files, api.InstructionFile{Path: docPath})
		}
	} else {
		file, ok := systemskills.PlatformDocsFile(input.Path)
		if !ok {
			return nil, ErrPlatformAssistantInvalid
		}
		source.Files = []api.InstructionFile{{Path: file.Path, Content: file.Content, Executable: file.Executable}}
	}
	result, err := sessiontools.ReadFrozenSkillSource(source, input)
	if err != nil {
		return nil, ErrPlatformAssistantInvalid
	}
	return result, nil
}
