package agentruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	jsonschemavalidator "github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
)

var (
	ErrInvalidRuntimeTool    = errors.New("workspace agent runtime tool is invalid")
	ErrRuntimeToolInvocation = errors.New("workspace agent runtime tool invocation failed")
	// ErrPlatformOperationRejected 表示可信平台执行器要求停止本轮重复业务失败重试；不携带原始输入或错误。
	ErrPlatformOperationRejected = errors.New("platform operation rejected")
)

const (
	maxRuntimeToolTimeout     = 2 * time.Minute
	maxRuntimeToolOutputBytes = 2 << 20
)

type RuntimeInteraction string

const (
	RuntimeInteractionUserQuestion RuntimeInteraction = "user_question"
	RuntimeInteractionDurableJob   RuntimeInteraction = "durable_job"
)

type RuntimeToolKind string

// RuntimeToolScope 由可信注册决定工具的绑定范围；零值保持既有 Workspace 合同。
// identity 工具的用户由服务端闭包绑定，可无 Workspace 查询本人资源；模型不能选择身份。
type RuntimeToolScope string

const RuntimeToolScopeIdentity RuntimeToolScope = "identity"

const (
	RuntimeToolQuery    RuntimeToolKind = "query"
	RuntimeToolProposal RuntimeToolKind = "proposal"
	RuntimeToolCommand  RuntimeToolKind = "command"
)

// RuntimeToolDefinition is the transport-safe, model-visible projection of a
// tool. It contains no implementation handle, credential or platform address.
type RuntimeToolDefinition struct {
	Kind           RuntimeToolKind
	Scope          RuntimeToolScope
	Name           string
	Version        string
	Description    string
	InputSchema    json.RawMessage
	OutputSchema   json.RawMessage
	Timeout        time.Duration
	MaxOutputBytes int
	// Interaction is set only by trusted platform tool registration. It grants
	// a bounded human-wait deadline without changing ordinary tool limits.
	Interaction RuntimeInteraction
}

func (definition RuntimeToolDefinition) ProviderName() string {
	if strings.TrimSpace(definition.Version) == "" {
		return definition.Name
	}
	return definition.Name + "__" + definition.Version
}

type RuntimeToolCall struct {
	TurnID       string
	WorkspaceID  string
	Name         string
	Arguments    json.RawMessage
	SourceCallID string
}

// RuntimeToolExecutor is implemented by the Control Plane for remote Agent Bot
// calls. Agent Bot can request a tool invocation but cannot execute platform
// work or access platform state directly.
type RuntimeToolExecutor interface {
	ExecuteRuntimeTool(context.Context, RuntimeToolCall) (json.RawMessage, error)
}

type RuntimeToolExecutorFunc func(context.Context, RuntimeToolCall) (json.RawMessage, error)

func (execute RuntimeToolExecutorFunc) ExecuteRuntimeTool(ctx context.Context, call RuntimeToolCall) (json.RawMessage, error) {
	return execute(ctx, call)
}

// RuntimeTool is the single interface consumed by Runtime adapters. Both local
// platform tools and remote stream callbacks are projected through it.
type RuntimeTool struct {
	definition   RuntimeToolDefinition
	execute      RuntimeToolExecutor
	inputSchema  *jsonschemavalidator.Schema
	outputSchema *jsonschemavalidator.Schema
}

func (tool RuntimeTool) Definition() RuntimeToolDefinition {
	definition := tool.definition
	definition.InputSchema = bytes.Clone(definition.InputSchema)
	definition.OutputSchema = bytes.Clone(definition.OutputSchema)
	return definition
}

func (tool RuntimeTool) ValidateArguments(value any) bool {
	return tool.inputSchema != nil && tool.inputSchema.Validate(value) == nil
}

// ToolSchemaViolationError carries a sanitized field path and schema constraint
// without echoing raw argument values or unknown keys.
type ToolSchemaViolationError struct {
	FieldPath  string
	Constraint string
}

func (e *ToolSchemaViolationError) Error() string {
	if e.Constraint == "" {
		return ErrInvalidRuntimeTool.Error()
	}
	return fmt.Sprintf("%s: %s %s", ErrInvalidRuntimeTool.Error(), e.FieldPath, e.Constraint)
}

func (e *ToolSchemaViolationError) Unwrap() error { return ErrInvalidRuntimeTool }

type schemaPathNode struct {
	Properties map[string]schemaPathNode `json:"properties"`
	Items      *schemaPathNode           `json:"items"`
}

func (tool RuntimeTool) validateArgumentsWithDiagnostic(value any) error {
	if tool.inputSchema == nil {
		return ErrInvalidRuntimeTool
	}
	err := tool.inputSchema.Validate(value)
	if err == nil {
		return nil
	}
	var validationErr *jsonschemavalidator.ValidationError
	if !errors.As(err, &validationErr) {
		return ErrInvalidRuntimeTool
	}
	leaf := deepestValidationError(validationErr)
	var root schemaPathNode
	_ = json.Unmarshal(tool.definition.InputSchema, &root)
	return &ToolSchemaViolationError{
		FieldPath:  safeSchemaFieldPath(root, leaf.InstanceLocation),
		Constraint: safeSchemaConstraint(leaf.ErrorKind),
	}
}

func deepestValidationError(err *jsonschemavalidator.ValidationError) *jsonschemavalidator.ValidationError {
	cur := err
	for len(cur.Causes) > 0 {
		cur = cur.Causes[0]
	}
	return cur
}

func safeSchemaFieldPath(root schemaPathNode, loc []string) string {
	node := root
	var b strings.Builder
	b.WriteByte('$')
	for _, seg := range loc {
		if index, err := strconv.Atoi(seg); err == nil && index >= 0 && node.Items != nil {
			b.WriteByte('[')
			b.WriteString(strconv.Itoa(index))
			b.WriteByte(']')
			node = *node.Items
			continue
		}
		next, ok := node.Properties[seg]
		if !ok {
			break
		}
		b.WriteByte('.')
		b.WriteString(seg)
		node = next
	}
	return b.String()
}

func safeSchemaConstraint(errKind jsonschemavalidator.ErrorKind) string {
	switch k := errKind.(type) {
	case *kind.MaxLength:
		return fmt.Sprintf("exceeds maxLength %d", k.Want)
	case *kind.MinLength:
		return fmt.Sprintf("below minLength %d", k.Want)
	case *kind.MaxItems:
		return fmt.Sprintf("exceeds maxItems %d", k.Want)
	case *kind.MinItems:
		return fmt.Sprintf("below minItems %d", k.Want)
	case *kind.Required:
		return "missing required properties: " + strings.Join(k.Missing, ", ")
	case *kind.Type:
		return "expected type " + strings.Join(k.Want, " or ")
	case *kind.Pattern:
		return "does not match required pattern"
	case *kind.Enum:
		return "value is not one of the allowed enum values"
	case *kind.AdditionalProperties:
		return "additional properties are not allowed"
	default:
		return ""
	}
}

// BindArguments 校验模型参数，并为 Workspace 工具注入不可变的会话归属。
// identity 工具保留自身参数且不注入 Workspace；其当前用户由可信执行器绑定。
// 例如 identity 工具的 {} 在无 Workspace 时仍有效；旧工具的跨 Workspace 输入仍拒绝。
func (tool RuntimeTool) BindArguments(workspaceID string, raw json.RawMessage) (json.RawMessage, map[string]any, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	if len(raw) == 0 || !json.Valid(raw) {
		return nil, nil, ErrInvalidRuntimeTool
	}
	var arguments map[string]any
	if json.Unmarshal(raw, &arguments) != nil || arguments == nil {
		return nil, nil, ErrInvalidRuntimeTool
	}
	if tool.definition.Scope == RuntimeToolScopeIdentity {
		if err := tool.validateArgumentsWithDiagnostic(arguments); err != nil {
			return nil, nil, err
		}
		return bytes.Clone(raw), arguments, nil
	}
	if workspaceID == "" {
		return nil, nil, ErrInvalidRuntimeTool
	}
	if supplied, exists := arguments["workspaceId"]; exists {
		value, ok := supplied.(string)
		if !ok || value != workspaceID {
			return nil, nil, ErrRuntimeToolInvocation
		}
	}
	// workspaceId is a Control Plane-bound execution argument, not a model
	// choice. Remove an idempotently rebound value before validating the
	// model-visible schema, then inject the immutable Conversation binding.
	delete(arguments, "workspaceId")
	if err := tool.validateArgumentsWithDiagnostic(arguments); err != nil {
		return nil, nil, err
	}
	arguments["workspaceId"] = workspaceID
	bound, err := json.Marshal(arguments)
	if err != nil {
		return nil, nil, ErrInvalidRuntimeTool
	}
	return bound, arguments, nil
}

func (tool RuntimeTool) ValidateOutput(value any) bool {
	return tool.outputSchema != nil && tool.outputSchema.Validate(value) == nil
}

func (tool RuntimeTool) Execute(ctx context.Context, call RuntimeToolCall) (json.RawMessage, error) {
	if tool.execute == nil || call.Name != tool.definition.ProviderName() {
		return nil, ErrRuntimeToolInvocation
	}
	bound, _, err := tool.BindArguments(call.WorkspaceID, call.Arguments)
	if err != nil {
		return nil, ErrRuntimeToolInvocation
	}
	call.Arguments = bound
	output, err := tool.execute.ExecuteRuntimeTool(ctx, call)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// 只保留可信错误身份，丢弃包装中可能包含的原始参数或依赖错误。
		if errors.Is(err, ErrPlatformOperationRejected) {
			return nil, ErrPlatformOperationRejected
		}
		if _, recovery := RuntimeToolRecovery(err); recovery != nil {
			return nil, recovery
		}
		return nil, ErrRuntimeToolInvocation
	}
	return bytes.Clone(output), nil
}

// ResolveRuntimeTools 将本地工具或远程定义转换为唯一的校验/执行入口。
// 两种来源混用、重名或非法 Schema 均在调用工具前失败；空输入返回 nil。
func ResolveRuntimeTools(request RuntimeRequest) ([]RuntimeTool, error) {
	hasLocal := len(request.AdditionalTools) > 0
	hasRemote := len(request.ToolDefinitions) > 0 || request.ToolExecutor != nil
	if hasLocal && hasRemote || (len(request.ToolDefinitions) > 0) != (request.ToolExecutor != nil) {
		return nil, ErrInvalidRuntimeTool
	}
	if !hasLocal && !hasRemote {
		return nil, nil
	}
	if hasRemote {
		return buildRuntimeTools(request.ToolDefinitions, request.ToolExecutor)
	}
	definitions := make([]RuntimeToolDefinition, 0, len(request.AdditionalTools))
	executors := make(map[string]RuntimeTool, len(request.AdditionalTools))
	for _, tool := range request.AdditionalTools {
		definition := tool.Definition()
		definitions = append(definitions, definition)
		executors[definition.ProviderName()] = tool
	}
	return buildRuntimeTools(definitions, RuntimeToolExecutorFunc(func(ctx context.Context, call RuntimeToolCall) (json.RawMessage, error) {
		tool, ok := executors[call.Name]
		if !ok {
			return nil, ErrRuntimeToolInvocation
		}
		return tool.Execute(ctx, call)
	}))
}

// NewRuntimeTools validates and binds trusted Control Plane implementations for
// additional command tools. Callers retain no way to bypass argument/output
// schemas or the immutable Workspace binding enforced by RuntimeTool.Execute.
func NewRuntimeTools(definitions []RuntimeToolDefinition, executor RuntimeToolExecutor) ([]RuntimeTool, error) {
	return buildRuntimeTools(definitions, executor)
}

func buildRuntimeTools(definitions []RuntimeToolDefinition, executor RuntimeToolExecutor) ([]RuntimeTool, error) {
	result := make([]RuntimeTool, 0, len(definitions))
	seen := make(map[string]struct{}, len(definitions))
	for _, definition := range definitions {
		if !validRuntimeToolDefinition(definition) {
			return nil, ErrInvalidRuntimeTool
		}
		providerName := definition.ProviderName()
		if _, duplicate := seen[providerName]; duplicate {
			return nil, ErrInvalidRuntimeTool
		}
		seen[providerName] = struct{}{}
		inputSchema, err := CompileToolSchema(definition.InputSchema, fmt.Sprintf("agent-bot-%s-input.schema.json", providerName))
		if err != nil {
			return nil, ErrInvalidRuntimeTool
		}
		outputSchema, err := CompileToolSchema(definition.OutputSchema, fmt.Sprintf("agent-bot-%s-output.schema.json", providerName))
		if err != nil {
			return nil, ErrInvalidRuntimeTool
		}
		definition.InputSchema = bytes.Clone(definition.InputSchema)
		definition.OutputSchema = bytes.Clone(definition.OutputSchema)
		result = append(result, RuntimeTool{definition: definition, execute: executor, inputSchema: inputSchema, outputSchema: outputSchema})
	}
	return result, nil
}

func validRuntimeToolDefinition(definition RuntimeToolDefinition) bool {
	return (definition.Kind == RuntimeToolQuery || definition.Kind == RuntimeToolProposal || definition.Kind == RuntimeToolCommand) &&
		(definition.Scope == "" || definition.Scope == RuntimeToolScopeIdentity) &&
		queryToolNamePattern.MatchString(definition.Name) &&
		queryToolVersionPattern.MatchString(definition.Version) &&
		len(definition.Description) > 0 && len(definition.Description) <= 2048 &&
		ValidToolSchema(definition.InputSchema) && !DeclaresPlatformBoundInput(definition.InputSchema) && ValidToolSchema(definition.OutputSchema) &&
		definition.Timeout > 0 && (definition.Timeout <= maxRuntimeToolTimeout || (definition.Interaction == RuntimeInteractionUserQuestion || definition.Interaction == RuntimeInteractionDurableJob) && definition.Timeout <= time.Hour) &&
		(definition.Interaction == "" || definition.Interaction == RuntimeInteractionUserQuestion || definition.Interaction == RuntimeInteractionDurableJob) &&
		definition.MaxOutputBytes > 0 && definition.MaxOutputBytes <= maxRuntimeToolOutputBytes
}

// DeclaresPlatformBoundInput 检测平台绑定字段；这些身份不能由模型 Schema 开放选择。
func DeclaresPlatformBoundInput(schema json.RawMessage) bool {
	var document struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if json.Unmarshal(schema, &document) != nil {
		return false
	}
	for _, name := range []string{"workspaceId", "userId", "workspaceRole", "platformRole"} {
		if _, exists := document.Properties[name]; exists {
			return true
		}
	}
	return false
}

// ValidToolSchema 检查有界 JSON 对象；null、数组及超过 32 KiB 的正文均拒绝。
func ValidToolSchema(value json.RawMessage) bool {
	if len(value) == 0 || len(value) > 32<<10 || !json.Valid(value) {
		return false
	}
	var object map[string]any
	return json.Unmarshal(value, &object) == nil && object != nil
}

// CompileToolSchema 编译工具输入/输出 Schema，供注册时检查和每次调用校验。
// 非法 JSON 或无法解析的 Schema 返回错误，不注册半成品工具。
func CompileToolSchema(value json.RawMessage, uri string) (*jsonschemavalidator.Schema, error) {
	var document any
	if err := json.Unmarshal(value, &document); err != nil {
		return nil, err
	}
	compiler := jsonschemavalidator.NewCompiler()
	if err := compiler.AddResource(uri, document); err != nil {
		return nil, err
	}
	return compiler.Compile(uri)
}

var queryToolNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,47}$`)
var queryToolVersionPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_]{0,11}$`)
