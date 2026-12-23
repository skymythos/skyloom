package planningasset

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

var ErrInvalidToolCall = errors.New("invalid planning asset tool call")

const (
	planningToolTimeout = 15 * time.Second
	planningToolOutput  = 64 << 10
)

var (
	searchInputSchema  = json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"},"limit":{"type":"integer","minimum":1,"maximum":100}},"additionalProperties":false}`)
	getInputSchema     = json.RawMessage(`{"type":"object","properties":{"name":{"type":"string","minLength":1},"version":{"type":"string","minLength":1},"digest":{"type":"string","minLength":1}},"required":["name","version","digest"],"additionalProperties":false}`)
	searchOutputSchema = json.RawMessage(`{"type":"array","items":{"type":"object"}}`)
	getOutputSchema    = json.RawMessage(`{"type":"object"}`)
)

// RuntimeSessionFactory creates one authorization and query-ledger boundary
// for each planning turn. The model never receives a caller-selectable
// Principal or Workspace field.
type RuntimeSessionFactory struct {
	projection *ToolProjection
}

func NewRuntimeSessionFactory(discovery Discovery) (*RuntimeSessionFactory, error) {
	projection, err := NewToolProjection(discovery)
	if err != nil {
		return nil, err
	}
	return &RuntimeSessionFactory{projection: projection}, nil
}

func (factory *RuntimeSessionFactory) NewPlanningToolSession(_ context.Context, principal identity.Principal, workspaceID string) (flowplanner.PlanningToolSession, error) {
	if factory == nil || factory.projection == nil || validateAccess(principal, workspaceID) != nil {
		return nil, ErrForbidden
	}
	return &runtimeSession{projection: factory.projection, principal: principal, workspaceID: workspaceID, queried: make(map[string]flowplanner.PlanningAssetReference)}, nil
}

type runtimeSession struct {
	projection  *ToolProjection
	principal   identity.Principal
	workspaceID string
	mu          sync.Mutex
	queried     map[string]flowplanner.PlanningAssetReference
}

func (session *runtimeSession) ToolDefinitions() []agentruntime.RuntimeToolDefinition {
	return []agentruntime.RuntimeToolDefinition{
		toolDefinition(flowplanner.PlanningToolFlowSearch, "Search visible Flow releases and resolve latest to exact versions.", searchInputSchema, searchOutputSchema),
		toolDefinition(flowplanner.PlanningToolFlowGet, "Get one exact visible Flow release.", getInputSchema, getOutputSchema),
		toolDefinition(flowplanner.PlanningToolWorkNodeSearch, "Search visible WorkNode releases and resolve latest to exact versions.", searchInputSchema, searchOutputSchema),
		toolDefinition(flowplanner.PlanningToolWorkNodeGet, "Get one exact visible WorkNode release.", getInputSchema, getOutputSchema),
		toolDefinition(flowplanner.PlanningToolSkillSearch, "Search visible published Skill releases and resolve latest to exact versions.", searchInputSchema, searchOutputSchema),
		toolDefinition(flowplanner.PlanningToolSkillGet, "Get one exact visible published Skill release.", getInputSchema, getOutputSchema),
		toolDefinition(flowplanner.PlanningToolMCPSearch, "Search visible published MCP releases and resolve latest to exact versions.", searchInputSchema, searchOutputSchema),
		toolDefinition(flowplanner.PlanningToolMCPGet, "Get one exact visible published MCP release.", getInputSchema, getOutputSchema),
	}
}

func toolDefinition(name, description string, input, output json.RawMessage) agentruntime.RuntimeToolDefinition {
	return agentruntime.RuntimeToolDefinition{Kind: agentruntime.RuntimeToolQuery, Name: name, Version: flowplanner.PlanningToolVersion, Description: description, InputSchema: input, OutputSchema: output, Timeout: planningToolTimeout, MaxOutputBytes: planningToolOutput}
}

func (session *runtimeSession) ExecuteRuntimeTool(ctx context.Context, call agentruntime.RuntimeToolCall) (result json.RawMessage, callErr error) {
	defer func() {
		if callErr != nil {
			callErr = runtimeToolFailure{cause: callErr}
		}
	}()
	if session == nil || call.WorkspaceID != session.workspaceID {
		return nil, ErrInvalidToolCall
	}
	var output any
	switch call.Name {
	case flowplanner.PlanningToolFlowSearch + "__" + flowplanner.PlanningToolVersion:
		value, err := session.search(ctx, KindFlow, call.Arguments)
		if err != nil {
			return nil, err
		}
		output = value
	case flowplanner.PlanningToolFlowGet + "__" + flowplanner.PlanningToolVersion:
		value, err := session.get(ctx, KindFlow, call.Arguments)
		if err != nil {
			return nil, err
		}
		output = value
	case flowplanner.PlanningToolWorkNodeSearch + "__" + flowplanner.PlanningToolVersion:
		value, err := session.search(ctx, KindWorkNode, call.Arguments)
		if err != nil {
			return nil, err
		}
		output = value
	case flowplanner.PlanningToolWorkNodeGet + "__" + flowplanner.PlanningToolVersion:
		value, err := session.get(ctx, KindWorkNode, call.Arguments)
		if err != nil {
			return nil, err
		}
		output = value
	case flowplanner.PlanningToolSkillSearch + "__" + flowplanner.PlanningToolVersion:
		value, err := session.search(ctx, KindSkill, call.Arguments)
		if err != nil {
			return nil, err
		}
		output = value
	case flowplanner.PlanningToolSkillGet + "__" + flowplanner.PlanningToolVersion:
		value, err := session.get(ctx, KindSkill, call.Arguments)
		if err != nil {
			return nil, err
		}
		output = value
	case flowplanner.PlanningToolMCPSearch + "__" + flowplanner.PlanningToolVersion:
		value, err := session.search(ctx, KindMCP, call.Arguments)
		if err != nil {
			return nil, err
		}
		output = value
	case flowplanner.PlanningToolMCPGet + "__" + flowplanner.PlanningToolVersion:
		value, err := session.get(ctx, KindMCP, call.Arguments)
		if err != nil {
			return nil, err
		}
		output = value
	default:
		return nil, ErrInvalidToolCall
	}
	encoded, err := json.Marshal(output)
	if err != nil {
		return nil, errToolOutputInvalid
	}
	if len(encoded) > planningToolOutput {
		return nil, errToolOutputTooLarge
	}
	return encoded, nil
}

func (session *runtimeSession) search(ctx context.Context, kind Kind, raw json.RawMessage) ([]Summary, error) {
	var input ToolSearchRequest
	if len(raw) == 0 {
		raw = json.RawMessage(`{}`)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil || input.WorkspaceID != session.workspaceID {
		return nil, ErrInvalidToolCall
	}
	results, err := session.projection.search(ctx, session.principal, kind, ToolSearchRequest{WorkspaceID: session.workspaceID, Query: input.Query, Limit: input.Limit})
	if err == nil {
		for _, result := range results {
			session.record(result.Reference)
		}
	}
	return results, err
}

func (session *runtimeSession) get(ctx context.Context, kind Kind, raw json.RawMessage) (Detail, error) {
	var input ToolGetRequest
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if len(raw) == 0 || decoder.Decode(&input) != nil || input.WorkspaceID != session.workspaceID {
		return Detail{}, ErrInvalidToolCall
	}
	detail, err := session.projection.get(ctx, session.principal, kind, ToolGetRequest{WorkspaceID: session.workspaceID, Name: input.Name, Version: input.Version, Digest: input.Digest})
	if err == nil {
		session.record(detail.Reference)
	}
	return detail, err
}

func (session *runtimeSession) record(reference Reference) {
	asset := flowplanner.PlanningAssetReference{Kind: flowplanner.PlanningAssetKind(reference.Kind), Name: reference.Name, Version: reference.Version, Digest: reference.Digest}
	session.mu.Lock()
	session.queried[string(reference.Kind)+"\x00"+reference.Name+"\x00"+reference.Version+"\x00"+reference.Digest] = asset
	session.mu.Unlock()
}

func (session *runtimeSession) QueriedAssets() []flowplanner.PlanningAssetReference {
	session.mu.Lock()
	defer session.mu.Unlock()
	result := make([]flowplanner.PlanningAssetReference, 0, len(session.queried))
	for _, reference := range session.queried {
		result = append(result, reference)
	}
	return result
}

var _ flowplanner.PlanningToolSessionFactory = (*RuntimeSessionFactory)(nil)
var _ flowplanner.PlanningToolSession = (*runtimeSession)(nil)
