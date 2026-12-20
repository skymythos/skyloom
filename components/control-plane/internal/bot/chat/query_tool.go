package workspaceagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	jsonschemavalidator "github.com/santhosh-tekuri/jsonschema/v6"
)

var (
	ErrInvalidQueryTool       = errors.New("workspace agent query tool is invalid")
	ErrQueryToolUnavailable   = errors.New("workspace agent query tool is unavailable")
	ErrQueryToolAuthorization = errors.New("workspace agent query tool authorization failed")
)

const (
	maxQueryToolTimeout     = 30 * time.Second
	maxQueryToolOutputBytes = 64 << 10
)

var (
	queryToolNamePattern    = regexp.MustCompile(`^[a-z][a-z0-9_]{0,47}$`)
	queryToolVersionPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_]{0,11}$`)
)

// QueryToolRef is an exact, immutable tool identity. Callers must authorize
// these refs for the current Turn before resolving them through the registry.
type QueryToolRef struct {
	Name    string
	Version string
}

type QueryToolAuthorizationRequest struct {
	TurnID      string
	WorkspaceID string
	// 会话与检索范围来自已接受的 Turn，不进入模型可编辑参数。
	ConversationID  string
	KnowledgeBaseID string
	ExecutionKind   string
}

// QueryToolAuthorizer is implemented by the platform application layer. It
// evaluates the authenticated principal in ctx and returns exact tool versions
// authorized for one Turn; the registry never infers authorization itself.
type QueryToolAuthorizer interface {
	AuthorizedQueryTools(context.Context, QueryToolAuthorizationRequest) ([]QueryToolRef, error)
}

// QueryToolDefinition is the model-safe metadata for one read-only platform
// query. It deliberately cannot represent Proposal or Command tools.
type QueryToolDefinition struct {
	Name           string
	Version        string
	Description    string
	InputSchema    json.RawMessage
	OutputSchema   json.RawMessage
	Timeout        time.Duration
	MaxOutputBytes int
}

// ProviderName preserves the exact version in the provider-visible function
// identity while staying inside the conservative OpenAI function-name grammar.
func (d QueryToolDefinition) ProviderName() string { return d.Name + "__" + d.Version }

type QueryToolCall struct {
	TurnID          string
	WorkspaceID     string
	Name            string
	Version         string
	Arguments       json.RawMessage
	ConversationID  string
	KnowledgeBaseID string
	ExecutionKind   string
}

// QueryToolExecutor is the only execution seam available to the Runtime. An
// adapter must call this platform interface; it must not query infrastructure,
// persistence, Knowledge providers, or Secrets directly.
type QueryToolExecutor interface {
	ExecuteQuery(context.Context, QueryToolCall) (json.RawMessage, error)
}

type QueryToolExecutorFunc func(context.Context, QueryToolCall) (json.RawMessage, error)

func (execute QueryToolExecutorFunc) ExecuteQuery(ctx context.Context, call QueryToolCall) (json.RawMessage, error) {
	return execute(ctx, call)
}

// WorkspaceQueryToolAuthorizer projects a fixed, version-pinned platform
// allow-list only after rechecking the active Principal in ctx. Individual
// domain services still enforce resource-level authorization when executed.
type WorkspaceQueryToolAuthorizer struct{ refs []QueryToolRef }

func NewWorkspaceQueryToolAuthorizer(refs ...QueryToolRef) (*WorkspaceQueryToolAuthorizer, error) {
	if len(refs) == 0 {
		return nil, ErrInvalidQueryTool
	}
	seen := map[QueryToolRef]struct{}{}
	for _, ref := range refs {
		if !queryToolNamePattern.MatchString(ref.Name) || !queryToolVersionPattern.MatchString(ref.Version) {
			return nil, ErrInvalidQueryTool
		}
		if _, exists := seen[ref]; exists {
			return nil, ErrInvalidQueryTool
		}
		seen[ref] = struct{}{}
	}
	return &WorkspaceQueryToolAuthorizer{refs: append([]QueryToolRef(nil), refs...)}, nil
}

func (authorizer *WorkspaceQueryToolAuthorizer) AuthorizedQueryTools(ctx context.Context, request QueryToolAuthorizationRequest) ([]QueryToolRef, error) {
	principal, ok := identity.PrincipalFromContext(ctx)
	if authorizer == nil || !ok || principal.SubjectID == "" || !principal.CanAccessWorkspace(request.WorkspaceID) || strings.TrimSpace(request.TurnID) == "" {
		return nil, ErrQueryToolAuthorization
	}
	return append([]QueryToolRef(nil), authorizer.refs...), nil
}

type QueryToolRegistration struct {
	Definition QueryToolDefinition
	Executor   QueryToolExecutor
}

// AuthorizedQueryTool is a current-Turn capability projection. RuntimeRequest
// accepts only this query-only type, so Proposal and Command cannot enter the
// model tool loop through the public Runtime seam.
type AuthorizedQueryTool struct {
	definition   QueryToolDefinition
	executor     QueryToolExecutor
	inputSchema  *jsonschemavalidator.Schema
	outputSchema *jsonschemavalidator.Schema
	binding      QueryToolAuthorizationRequest
}

func (tool AuthorizedQueryTool) Valid() bool {
	return tool.inputSchema != nil && tool.outputSchema != nil && validQueryToolRegistration(QueryToolRegistration{Definition: tool.definition, Executor: tool.executor})
}

func (tool AuthorizedQueryTool) Definition() QueryToolDefinition {
	definition := tool.definition
	definition.InputSchema = bytes.Clone(definition.InputSchema)
	definition.OutputSchema = bytes.Clone(definition.OutputSchema)
	return definition
}

func (tool AuthorizedQueryTool) ExecuteQuery(ctx context.Context, call QueryToolCall) (json.RawMessage, error) {
	if !tool.Valid() || call.Name != tool.definition.Name || call.Version != tool.definition.Version {
		return nil, ErrQueryToolUnavailable
	}
	var arguments map[string]any
	if json.Unmarshal(call.Arguments, &arguments) != nil || arguments == nil || arguments["workspaceId"] != call.WorkspaceID {
		return nil, ErrQueryToolAuthorization
	}
	if tool.binding.TurnID != "" && (call.TurnID != tool.binding.TurnID || call.WorkspaceID != tool.binding.WorkspaceID) {
		return nil, ErrQueryToolAuthorization
	}
	call.ConversationID, call.KnowledgeBaseID, call.ExecutionKind = tool.binding.ConversationID, tool.binding.KnowledgeBaseID, tool.binding.ExecutionKind
	return tool.executor.ExecuteQuery(ctx, call)
}

func (tool AuthorizedQueryTool) ValidateArguments(value any) bool {
	return tool.Valid() && tool.inputSchema.Validate(value) == nil
}

func (tool AuthorizedQueryTool) ValidateOutput(value any) bool {
	return tool.Valid() && tool.outputSchema.Validate(value) == nil
}

type QueryToolRegistry struct {
	registrations map[QueryToolRef]registeredQueryTool
	toolPolicy    AgentToolPolicy
}

type registeredQueryTool struct {
	registration QueryToolRegistration
	inputSchema  *jsonschemavalidator.Schema
	outputSchema *jsonschemavalidator.Schema
}

func NewQueryToolRegistry(registrations ...QueryToolRegistration) (*QueryToolRegistry, error) {
	registry := &QueryToolRegistry{registrations: make(map[QueryToolRef]registeredQueryTool, len(registrations))}
	for _, registration := range registrations {
		if !validQueryToolRegistration(registration) {
			return nil, ErrInvalidQueryTool
		}
		ref := QueryToolRef{Name: registration.Definition.Name, Version: registration.Definition.Version}
		if _, exists := registry.registrations[ref]; exists {
			return nil, ErrInvalidQueryTool
		}
		registration.Definition.InputSchema = bytes.Clone(registration.Definition.InputSchema)
		registration.Definition.OutputSchema = bytes.Clone(registration.Definition.OutputSchema)
		inputSchema, err := agentruntime.CompileToolSchema(registration.Definition.InputSchema, "workspace-agent-"+registration.Definition.ProviderName()+"-input.schema.json")
		if err != nil {
			return nil, ErrInvalidQueryTool
		}
		outputSchema, err := agentruntime.CompileToolSchema(registration.Definition.OutputSchema, "workspace-agent-"+registration.Definition.ProviderName()+"-output.schema.json")
		if err != nil {
			return nil, ErrInvalidQueryTool
		}
		registry.registrations[ref] = registeredQueryTool{registration: registration, inputSchema: inputSchema, outputSchema: outputSchema}
	}
	return registry, nil
}

// resolve performs exact-version projection after platform authorization. It
// deliberately has no exported bypass around ResolveForTurn.
func (r *QueryToolRegistry) resolve(refs []QueryToolRef) ([]AuthorizedQueryTool, error) {
	if r == nil {
		return nil, ErrInvalidQueryTool
	}
	resolved := make([]AuthorizedQueryTool, 0, len(refs))
	seen := make(map[QueryToolRef]struct{}, len(refs))
	for _, ref := range refs {
		if _, duplicate := seen[ref]; duplicate {
			return nil, ErrInvalidQueryTool
		}
		registered, ok := r.registrations[ref]
		if !ok {
			return nil, ErrQueryToolUnavailable
		}
		seen[ref] = struct{}{}
		definition := registered.registration.Definition
		definition.InputSchema = bytes.Clone(definition.InputSchema)
		definition.OutputSchema = bytes.Clone(definition.OutputSchema)
		resolved = append(resolved, AuthorizedQueryTool{definition: definition, executor: registered.registration.Executor, inputSchema: registered.inputSchema, outputSchema: registered.outputSchema})
	}
	return resolved, nil
}

func (r *QueryToolRegistry) ResolveForTurn(ctx context.Context, authorizer QueryToolAuthorizer, request QueryToolAuthorizationRequest) ([]AuthorizedQueryTool, error) {
	if r == nil || authorizer == nil || request.TurnID == "" || request.WorkspaceID == "" {
		return nil, ErrInvalidQueryTool
	}
	refs, err := authorizer.AuthorizedQueryTools(ctx, request)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrQueryToolAuthorization
	}
	tools, err := r.resolve(refs)
	if err != nil {
		return nil, err
	}
	for i := range tools {
		tools[i].binding = request
	}
	return r.gateQueries(ctx, tools)
}

func validQueryToolRegistration(registration QueryToolRegistration) bool {
	definition := registration.Definition
	return registration.Executor != nil &&
		queryToolNamePattern.MatchString(definition.Name) &&
		queryToolVersionPattern.MatchString(definition.Version) &&
		len(definition.Description) > 0 && len(definition.Description) <= 2048 &&
		agentruntime.ValidToolSchema(definition.InputSchema) && !agentruntime.DeclaresPlatformBoundInput(definition.InputSchema) && agentruntime.ValidToolSchema(definition.OutputSchema) &&
		definition.Timeout > 0 && definition.Timeout <= maxQueryToolTimeout &&
		definition.MaxOutputBytes > 0 && definition.MaxOutputBytes <= maxQueryToolOutputBytes
}
