package flowplanner

import (
	"bytes"
	"context"
	"encoding/json"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
)

// Enforces explicit positive limits across phases, including deterministic
// discovery and reference hydration. Zero is unlimited; a failed call cannot
// be hidden by a later model completion. Exact WorkNode reads are cached only
// within this request's authorized tool session by workspace and full arguments;
// the first read still records the queried asset, while compilation checks the
// published release again before execution.
type planningBudgetSession struct {
	PlanningToolSession
	workspaceID    string
	mu             sync.Mutex
	left           int
	unlimited      bool
	hadError       bool
	toolFailure    error
	exactWorkNodes map[string]json.RawMessage
}

func newPlanningBudgetSession(inner PlanningToolSession, workspaceID string, limit int) *planningBudgetSession {
	return &planningBudgetSession{PlanningToolSession: inner, workspaceID: workspaceID, left: limit, unlimited: limit == 0}
}
func (session *planningBudgetSession) ExecuteRuntimeTool(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	session.mu.Lock()
	if session.hadError || ctx.Err() != nil || call.WorkspaceID != session.workspaceID {
		session.hadError = true
		session.mu.Unlock()
		return nil, stageFailure("tool budget or binding")
	}
	cacheKey := ""
	if call.Name == PlanningToolWorkNodeGet+"__"+PlanningToolVersion {
		cacheKey = exactWorkNodeCacheKey(call)
		if cached, ok := session.exactWorkNodes[cacheKey]; ok {
			session.mu.Unlock()
			return bytes.Clone(cached), nil
		}
	}
	if !session.unlimited && session.left < 1 {
		session.hadError = true
		session.mu.Unlock()
		return nil, stageFailure("tool budget or binding")
	}
	if !session.unlimited {
		session.left--
	}
	session.mu.Unlock()
	output, err := session.PlanningToolSession.ExecuteRuntimeTool(ctx, call)
	if err != nil || ctx.Err() != nil {
		session.mu.Lock()
		session.hadError = true
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		if session.toolFailure == nil {
			session.toolFailure = safePlanningToolFailure(call.Name, err)
		}
		failure := session.toolFailure
		session.mu.Unlock()
		return nil, failure
	}
	if cacheKey != "" {
		session.mu.Lock()
		if session.exactWorkNodes == nil {
			session.exactWorkNodes = make(map[string]json.RawMessage)
		}
		session.exactWorkNodes[cacheKey] = bytes.Clone(output)
		session.mu.Unlock()
	}
	return output, nil
}

func exactWorkNodeCacheKey(call agentruntime.RuntimeToolCall) string {
	var input struct {
		WorkspaceID string `json:"workspaceId"`
		Name        string `json:"name"`
		Version     string `json:"version"`
		Digest      string `json:"digest"`
	}
	if decodeStrict(call.Arguments, &input) != nil || input.WorkspaceID != "" && input.WorkspaceID != call.WorkspaceID {
		return ""
	}
	reference := PlanningAssetReference{Kind: PlanningAssetWorkNode, Name: input.Name, Version: input.Version, Digest: input.Digest}
	if !validPlanningAssetReference(reference) {
		return ""
	}
	return call.WorkspaceID + "\x00" + planningAssetKey(reference)
}
func (session *planningBudgetSession) failure() error {
	session.mu.Lock()
	defer session.mu.Unlock()
	return session.toolFailure
}

func (session *planningBudgetSession) remaining() int {
	session.mu.Lock()
	defer session.mu.Unlock()
	return session.left
}
func (session *planningBudgetSession) screeningLimit(maximum, reserved int) int {
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.unlimited {
		return maximum
	}
	available := session.left - reserved
	if available < 0 {
		return 0
	}
	if available > maximum {
		return maximum
	}
	return available
}
func (session *planningBudgetSession) failed() bool {
	session.mu.Lock()
	defer session.mu.Unlock()
	return session.hadError
}

type generationSession struct {
	*planningBudgetSession
	discovery *GenerationDiscovery
}

func newGenerationSession(inner *planningBudgetSession, discoveries ...GenerationDiscovery) *generationSession {
	session := &generationSession{planningBudgetSession: inner}
	if len(discoveries) > 0 {
		discovery := discoveries[0]
		session.discovery = &discovery
	}
	return session
}
func (session *generationSession) ToolDefinitions() []agentruntime.RuntimeToolDefinition {
	var result []agentruntime.RuntimeToolDefinition
	for _, definition := range session.planningBudgetSession.ToolDefinitions() {
		if definition.Name == PlanningToolFlowSearch || definition.Name == PlanningToolFlowGet || session.discoveryCloses(definition.Name) {
			continue
		}
		result = append(result, definition)
	}
	return cloneRuntimeToolDefinitions(result)
}

// discoveryCloses freezes only the current generation turn's known catalog
// view. A complete catalog cannot be searched again; its get tool remains
// available for non-empty candidates so every selected asset has an exact read
// in this authorized planning session. Repeated reads may use that session's
// cached content; compilation performs the later release check.
func (session *generationSession) discoveryCloses(name string) bool {
	if session.discovery == nil {
		return false
	}
	for _, catalog := range []struct {
		search string
		get    string
		value  GenerationDiscoveryCatalog
	}{
		{PlanningToolWorkNodeSearch, PlanningToolWorkNodeGet, session.discovery.WorkNodes},
		{PlanningToolSkillSearch, PlanningToolSkillGet, session.discovery.Skills},
		{PlanningToolMCPSearch, PlanningToolMCPGet, session.discovery.MCP},
	} {
		if !catalog.value.Complete {
			continue
		}
		if name == catalog.search || (len(catalog.value.Candidates) == 0 && name == catalog.get) {
			return true
		}
	}
	return false
}
func (session *generationSession) ExecuteRuntimeTool(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	for _, definition := range session.ToolDefinitions() {
		if call.Name == definition.ProviderName() {
			return session.planningBudgetSession.ExecuteRuntimeTool(ctx, call)
		}
	}
	session.mu.Lock()
	session.hadError = true
	session.mu.Unlock()
	return nil, stageFailure("generation tool outside phase")
}

// Programmatic tool calls use the same schema binding and output limits as the
// model loop. In particular workspaceId is bound by the platform, never input.
func invokePlanningTool(ctx context.Context, request Request, session PlanningToolSession, name string, args any) (json.RawMessage, error) {
	definitions, err := agentruntime.ResolveRuntimeTools(agentruntime.RuntimeRequest{ToolDefinitions: session.ToolDefinitions(), ToolExecutor: session})
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	for _, tool := range definitions {
		definition := tool.Definition()
		if definition.ProviderName() != name+"__"+PlanningToolVersion {
			continue
		}
		toolCtx, cancel := context.WithTimeout(ctx, definition.Timeout)
		defer cancel()
		output, err := tool.Execute(toolCtx, agentruntime.RuntimeToolCall{TurnID: planningTurnID(request), WorkspaceID: request.WorkspaceID, Name: definition.ProviderName(), Arguments: raw})
		if err != nil || toolCtx.Err() != nil || len(output) > definition.MaxOutputBytes {
			return nil, stageFailure("tool invocation")
		}
		var value any
		if json.Unmarshal(output, &value) != nil || !tool.ValidateOutput(value) {
			return nil, stageFailure("tool output")
		}
		return output, nil
	}
	return nil, stageFailure("tool unavailable")
}
