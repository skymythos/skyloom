package flowplanner

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
)

func TestRuntimeAgentUsesCurrentPrincipalAndGeneratedFlowTools(t *testing.T) {
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	workNode := PlanningAssetReference{Kind: PlanningAssetWorkNode, Name: "dynamic-node", Version: "3.2.1", Digest: strings.Repeat("b", 64)}
	skill := PlanningAssetReference{Kind: PlanningAssetSkill, Name: "adaptive-skill", Version: "1.4.0", Digest: strings.Repeat("c", 64)}
	mcp := PlanningAssetReference{Kind: PlanningAssetMCP, Name: "context-mcp", Version: "4.0.0", Digest: strings.Repeat("d", 64)}
	session := newRuntimeAgentSession(workNode, skill, mcp)
	factory := &runtimeAgentSessionFactory{session: session}
	runtime := runtimeAgentRuntime{run: func(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		if request.WorkspaceID != "workspace-a" || request.TurnID != "planning:task-1:r7" {
			t.Fatalf("runtime identity = workspace %q, turn %q", request.WorkspaceID, request.TurnID)
		}
		if request.Protocol != modelconfig.ModelProtocolOpenAIResponses || request.BaseURL != "https://gateway.example/v1" || request.APIKey != "secret" || request.Model != "planner-model" {
			t.Fatalf("runtime model = %#v", request)
		}
		if planningPromptContract(request).Name == "flowplanner_flow_decision" {
			if len(request.ToolDefinitions) != 2 || request.ToolExecutor == nil {
				t.Fatalf("flow matching tools = %d, executor nil = %v", len(request.ToolDefinitions), request.ToolExecutor == nil)
			}
			if _, err := request.ToolExecutor.ExecuteRuntimeTool(ctx, agentruntime.RuntimeToolCall{TurnID: request.TurnID, WorkspaceID: request.WorkspaceID, Name: "flow_search__v1", Arguments: json.RawMessage(`{"workspaceId":"workspace-a","query":"task"}`)}); err != nil {
				return agentruntime.RuntimeResult{}, err
			}
			return agentruntime.RuntimeResult{Text: `{"mode":"generate","selected":null,"assessments":[],"reason":"No published Flow matches the analyzed task.","confidence":0.92,"risk":"low"}`}, nil
		}
		if len(request.ToolDefinitions) != 3 || request.ToolExecutor == nil {
			t.Fatalf("runtime tools = %d, executor nil = %v", len(request.ToolDefinitions), request.ToolExecutor == nil)
		}
		if request.Budget.MaxModelCalls != 0 || request.Budget.MaxToolCalls != 0 || request.Budget.Timeout != 0 {
			t.Fatalf("runtime planning budget = %#v", request.Budget)
		}
		if planningPromptContract(request) == nil || planningPromptContract(request).Name != "flowplanner_proposal" || !json.Valid(planningPromptContract(request).Schema) {
			t.Fatalf("runtime structured output = %#v", planningPromptContract(request))
		}
		var outputSchema map[string]any
		if err := json.Unmarshal(planningPromptContract(request).Schema, &outputSchema); err != nil || outputSchema["type"] != "object" || outputSchema["additionalProperties"] != false {
			t.Fatalf("runtime output schema = %#v, err = %v", outputSchema, err)
		}
		properties, _ := outputSchema["properties"].(map[string]any)
		source, _ := properties["source"].(map[string]any)
		variants, _ := source["anyOf"].([]any)
		if len(variants) != 1 {
			t.Fatalf("source schema variants = %#v", source)
		}
		generated, _ := variants[0].(map[string]any)
		generatedProperties, _ := generated["properties"].(map[string]any)
		generatedKind, _ := generatedProperties["kind"].(map[string]any)
		generatedFlowID, _ := generatedProperties["flowId"].(map[string]any)
		if generatedKind["const"] != "generated" || generatedFlowID["const"] != "" {
			t.Fatalf("generated source schema = %#v", source)
		}
		worknodes, _ := properties["worknodes"].(map[string]any)
		stageItems, _ := worknodes["items"].(map[string]any)
		stageProperties, _ := stageItems["properties"].(map[string]any)
		modelSchema, _ := stageProperties["model"].(map[string]any)
		modelEnum, _ := modelSchema["enum"].([]any)
		if len(modelEnum) != 1 || modelEnum[0] != "coding" {
			t.Fatalf("worknode model schema = %#v", modelSchema)
		}
		for _, field := range []string{"skills", "mcp"} {
			collection, _ := stageProperties[field].(map[string]any)
			item, _ := collection["items"].(map[string]any)
			pattern, _ := item["pattern"].(string)
			if pattern == "" {
				t.Fatalf("%s item schema = %#v", field, item)
			}
			for _, value := range []string{"code-review", "code-review@1.0.1"} {
				if matched, err := regexp.MatchString(pattern, value); err != nil || !matched {
					t.Fatalf("%s pattern %q rejected %q: %v", field, pattern, value, err)
				}
			}
			for _, value := range []string{"code-review@1.0.1#" + strings.Repeat("a", 64), strings.Repeat("a", 64)} {
				if matched, err := regexp.MatchString(pattern, value); err != nil || matched {
					t.Fatalf("%s pattern %q accepted malformed reference %q: %v", field, pattern, value, err)
				}
			}
		}
		outputs, _ := stageProperties["outputs"].(map[string]any)
		outputItems, _ := outputs["items"].(map[string]any)
		outputPattern, _ := outputItems["pattern"].(string)
		if matched, err := regexp.MatchString(outputPattern, "acceptance-matrix"); err != nil || !matched {
			t.Fatalf("output pattern %q rejected canonical port: %v", outputPattern, err)
		}
		if matched, err := regexp.MatchString(outputPattern, "M1/M2/M3 acceptance criteria matrix"); err != nil || matched {
			t.Fatalf("output pattern %q accepted prose output: %v", outputPattern, err)
		}
		inputs, _ := stageProperties["inputs"].(map[string]any)
		inputItems, _ := inputs["items"].(map[string]any)
		inputPattern, _ := inputItems["pattern"].(string)
		for _, value := range []string{"task.requirements", "analyze.acceptance-matrix"} {
			if matched, err := regexp.MatchString(inputPattern, value); err != nil || !matched {
				t.Fatalf("input pattern %q rejected %q: %v", inputPattern, value, err)
			}
		}
		if matched, err := regexp.MatchString(inputPattern, "architecture_requirements"); err != nil || matched {
			t.Fatalf("input pattern %q accepted unqualified input: %v", inputPattern, err)
		}
		for _, definition := range request.ToolDefinitions {
			if definition.Kind != agentruntime.RuntimeToolQuery {
				t.Fatalf("tool %q kind = %q", definition.Name, definition.Kind)
			}
		}
		for _, forbidden := range []string{"dynamic-node", "adaptive-skill", "context-mcp", "knowledge-recall"} {
			if strings.Contains(strings.ToLower(request.SystemPrompt), forbidden) {
				t.Fatalf("system prompt hard-codes fixture asset %q: %s", forbidden, request.SystemPrompt)
			}
		}
		for _, field := range []string{"id", "title", "prompt"} {
			value, _ := stageProperties[field].(map[string]any)
			if _, fixed := value["const"]; fixed {
				t.Fatalf("worknode schema fixes %s: %#v", field, value)
			}
		}
		if !strings.Contains(request.SystemPrompt, "Flow") || !strings.Contains(request.SystemPrompt, "WorkNode") || !strings.Contains(request.SystemPrompt, "Skill") || !strings.Contains(request.SystemPrompt, "MCP") {
			t.Fatalf("system prompt does not describe the generic planning contract: %s", request.SystemPrompt)
		}
		if !strings.Contains(request.SystemPrompt, `"name" or "name@version"`) || !strings.Contains(request.SystemPrompt, "never include a digest") {
			t.Fatalf("system prompt does not define capability reference strings: %s", request.SystemPrompt)
		}
		if !strings.Contains(request.SystemPrompt, "strict ancestor reachable through dependsOn") || !strings.Contains(request.SystemPrompt, "C may read A.report while depending only on B") {
			t.Fatal("generation guidance must separate artifact sources from direct scheduling prerequisites")
		}
		if !strings.Contains(request.SystemPrompt, `"task.input"`) || !strings.Contains(request.SystemPrompt, `"dependency-worknode.output"`) {
			t.Fatalf("system prompt does not define worknode input references: %s", request.SystemPrompt)
		}
		if _, err := request.ToolExecutor.ExecuteRuntimeTool(ctx, agentruntime.RuntimeToolCall{TurnID: request.TurnID, WorkspaceID: request.WorkspaceID, Name: "worknode_get__v1", Arguments: json.RawMessage(`{"workspaceId":"workspace-a"}`)}); err != nil {
			return agentruntime.RuntimeResult{}, err
		}
		if _, err := request.ToolExecutor.ExecuteRuntimeTool(ctx, agentruntime.RuntimeToolCall{TurnID: request.TurnID, WorkspaceID: request.WorkspaceID, Name: "skill_get__v1", Arguments: json.RawMessage(`{"workspaceId":"workspace-a"}`)}); err != nil {
			return agentruntime.RuntimeResult{}, err
		}
		if _, err := request.ToolExecutor.ExecuteRuntimeTool(ctx, agentruntime.RuntimeToolCall{TurnID: request.TurnID, WorkspaceID: request.WorkspaceID, Name: "mcp_get__v1", Arguments: json.RawMessage(`{"workspaceId":"workspace-a"}`)}); err != nil {
			return agentruntime.RuntimeResult{}, err
		}
		return agentruntime.RuntimeResult{Text: `{"source":{"kind":"generated","flowId":"","version":"","digest":""},"explanation":"No published Flow matches the analyzed task; generated with exact authorized assets.","confidence":0.92,"risk":"low","worknodes":[{"id":"execute","title":"Execute","kind":"template","template":{"name":"dynamic-node","version":"3.2.1","digest":"` + strings.Repeat("b", 64) + `"},"prompt":"","model":"coding","dependsOn":[],"inputs":[],"outputs":["result"],"skills":["adaptive-skill"],"mcp":["context-mcp"],"promoteChanges":false}]}`}, nil
	}}
	agent, err := NewRuntimeAgent(RuntimeAgentConfig{
		Runtime: runtime,
		Models: PlanningModelResolverFunc(func(context.Context) (modelconfig.FrozenModel, error) {
			return modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://gateway.example/v1", APIKey: "secret", Model: "planner-model"}, nil
		}),
		ToolSessions: factory,
	})
	if err != nil {
		t.Fatal(err)
	}

	proposal, err := agent.Propose(identity.WithPrincipal(t.Context(), principal), AgentRequest{Request: Request{TaskID: "task-1", WorkspaceID: "workspace-a", Intent: "Choose the best available execution plan.", Revision: 7, Policy: CapabilityPolicy{Models: []string{"coding"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if factory.principal.SubjectID != principal.SubjectID || factory.workspaceID != "workspace-a" {
		t.Fatalf("session identity = %#v, workspace %q", factory.principal, factory.workspaceID)
	}
	if len(proposal.AuthorizedAssets) != 3 || proposal.AuthorizedAssets[0] != workNode || proposal.AuthorizedAssets[1] != skill || proposal.AuthorizedAssets[2] != mcp {
		t.Fatalf("authorized assets = %#v", proposal.AuthorizedAssets)
	}
}

func TestRuntimeAgentRejectsAReadOnlyToolsetThatIsNotTheFourPlanningPairs(t *testing.T) {
	session := newRuntimeAgentSession()
	for index := range session.definitions {
		session.definitions[index].Name = "other_query_" + string(rune('a'+index))
	}
	agent := newRuntimeAgentForTest(t, runtimeAgentRuntime{}, session)
	if _, err := agent.Propose(runtimeAgentContext(t), runtimeAgentRequest()); !errors.Is(err, ErrPlanningFailed) {
		t.Fatalf("Propose() error = %v", err)
	}
}

func TestRuntimeAgentServiceFreezesExactCapabilityAssetsIntoSnapshotDigest(t *testing.T) {
	skill := PlanningAssetReference{Kind: PlanningAssetSkill, Name: "adaptive-skill", Version: "1.4.0", Digest: strings.Repeat("c", 64)}
	session := newRuntimeAgentSession(skill)
	runtime := runtimeAgentRuntime{run: func(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		if _, err := request.ToolExecutor.ExecuteRuntimeTool(ctx, agentruntime.RuntimeToolCall{TurnID: request.TurnID, WorkspaceID: request.WorkspaceID, Name: PlanningToolSkillGet + "__" + PlanningToolVersion, Arguments: json.RawMessage(`{"workspaceId":"workspace-a"}`)}); err != nil {
			return agentruntime.RuntimeResult{}, err
		}
		return agentruntime.RuntimeResult{Text: `{"source":{"kind":"generated","flowId":"","version":"","digest":""},"explanation":"Generated with an authorized capability.","confidence":0.9,"risk":"low","worknodes":[{"id":"execute","title":"Execute","kind":"generated","template":null,"prompt":"Perform the task.","model":"coding","dependsOn":[],"inputs":[],"outputs":["result"],"skills":["adaptive-skill"],"mcp":[],"promoteChanges":false}]}`}, nil
	}}
	agent := newRuntimeAgentForTest(t, runtime, session)
	service, err := New(Config{Agent: agent})
	if err != nil {
		t.Fatal(err)
	}
	request := runtimeAgentRequest().Request
	request.Policy.Skills = []string{"adaptive-skill"}
	snapshot, err := service.Plan(runtimeAgentContext(t), request)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.AuthorizedAssets) != 1 || snapshot.AuthorizedAssets[0] != skill {
		t.Fatalf("snapshot authorized assets = %#v", snapshot.AuthorizedAssets)
	}
	if err := VerifySnapshotDigest(snapshot); err != nil {
		t.Fatalf("VerifySnapshotDigest() = %v", err)
	}
	snapshot.AuthorizedAssets[0].Digest = strings.Repeat("d", 64)
	if err := VerifySnapshotDigest(snapshot); !errors.Is(err, ErrInvalidProposal) {
		t.Fatalf("tampered VerifySnapshotDigest() = %v", err)
	}
}

func TestRuntimeAgentRejectsAssetTheCurrentSessionDidNotReturn(t *testing.T) {
	session := newRuntimeAgentSession()
	runtime := runtimeAgentRuntime{run: func(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		return agentruntime.RuntimeResult{Text: `{"source":{"kind":"generated","flowId":"","version":"","digest":""},"explanation":"Generated from an unqueried template.","confidence":0.8,"risk":"low","worknodes":[{"id":"execute","title":"Execute","kind":"template","template":{"name":"hidden-node","version":"1.0.0","digest":"` + strings.Repeat("c", 64) + `"},"prompt":"","model":"coding","dependsOn":[],"inputs":[],"outputs":["result"],"skills":[],"mcp":[],"promoteChanges":false}]}`}, nil
	}}
	agent := newRuntimeAgentForTest(t, runtime, session)
	_, err := agent.Propose(runtimeAgentContext(t), runtimeAgentRequest())
	if !errors.Is(err, ErrPlanningFailed) || !strings.Contains(err.Error(), "not returned") {
		t.Fatalf("Propose() error = %v", err)
	}
}

func TestRuntimeAgentStrictlyParsesOnlyOneProposalJSONObject(t *testing.T) {
	for _, text := range []string{
		"null",
		"```json\n{}\n```",
		`{"source":{"kind":"generated"},"explanation":"x","confidence":0.8,"risk":"low","worknodes":[],"unexpected":true}`,
		`{"source":{"kind":"generated"},"explanation":"x","confidence":0.8,"risk":"low","worknodes":[]} {}`,
	} {
		t.Run(text, func(t *testing.T) {
			agent := newRuntimeAgentForTest(t, runtimeAgentRuntime{run: func(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
				return agentruntime.RuntimeResult{Text: text}, nil
			}}, newRuntimeAgentSession())
			if _, err := agent.Propose(runtimeAgentContext(t), runtimeAgentRequest()); !errors.Is(err, ErrPlanningFailed) {
				t.Fatalf("Propose() error = %v", err)
			}
		})
	}
}

func TestRuntimeAgentMapsModelToolAndSessionFailuresToRetryablePlanningFailure(t *testing.T) {
	tests := []struct {
		name    string
		models  PlanningModelResolver
		factory PlanningToolSessionFactory
		runtime agentruntime.Runtime
	}{
		{name: "model", models: PlanningModelResolverFunc(func(context.Context) (modelconfig.FrozenModel, error) {
			return modelconfig.FrozenModel{}, errors.New("gateway down")
		}), factory: &runtimeAgentSessionFactory{session: newRuntimeAgentSession()}, runtime: runtimeAgentRuntime{}},
		{name: "session", models: runtimeAgentModelResolver(), factory: &runtimeAgentSessionFactory{err: errors.New("registry down")}, runtime: runtimeAgentRuntime{}},
		{name: "tool loop", models: runtimeAgentModelResolver(), factory: &runtimeAgentSessionFactory{session: newRuntimeAgentSession()}, runtime: runtimeAgentRuntime{run: func(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
			return agentruntime.RuntimeResult{}, errors.New("tool failed")
		}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			agent, err := NewRuntimeAgent(RuntimeAgentConfig{Runtime: test.runtime, Models: test.models, ToolSessions: test.factory})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := agent.Propose(runtimeAgentContext(t), runtimeAgentRequest()); !errors.Is(err, ErrPlanningFailed) {
				t.Fatalf("Propose() error = %v", err)
			}
		})
	}
}

func TestRuntimeAgentRequiresCurrentPrincipalInTargetWorkspace(t *testing.T) {
	factory := &runtimeAgentSessionFactory{session: newRuntimeAgentSession()}
	agent, err := NewRuntimeAgent(RuntimeAgentConfig{Runtime: runtimeAgentRuntime{}, Models: runtimeAgentModelResolver(), ToolSessions: factory})
	if err != nil {
		t.Fatal(err)
	}
	for _, ctx := range []context.Context{
		t.Context(),
		identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-b"}}),
	} {
		if _, err := agent.Propose(ctx, runtimeAgentRequest()); !errors.Is(err, ErrPlanningFailed) {
			t.Fatalf("Propose() error = %v", err)
		}
	}
	if factory.calls != 0 {
		t.Fatalf("session factory calls = %d", factory.calls)
	}
}

type runtimeAgentRuntime struct {
	run func(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error)
}

func (runtime runtimeAgentRuntime) Run(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	if planningPromptContract(request).Name == "flowplanner_task_analysis" {
		return agentruntime.RuntimeResult{Text: `{"objective":"Plan the requested task.","constraints":[],"deliverables":[],"acceptanceCriteria":[],"searchQuery":"requested task"}`}, nil
	}
	if runtime.run == nil {
		return agentruntime.RuntimeResult{}, errors.New("runtime was not expected")
	}
	return runtime.run(ctx, request)
}

type runtimeAgentSessionFactory struct {
	session     PlanningToolSession
	err         error
	calls       int
	principal   identity.Principal
	workspaceID string
}

func (factory *runtimeAgentSessionFactory) NewPlanningToolSession(_ context.Context, principal identity.Principal, workspaceID string) (PlanningToolSession, error) {
	factory.calls++
	factory.principal = principal
	factory.workspaceID = workspaceID
	return factory.session, factory.err
}

type runtimeAgentSession struct {
	definitions []agentruntime.RuntimeToolDefinition
	assets      map[string]PlanningAssetReference
	queried     []PlanningAssetReference
	incomplete  map[string]bool
}

func newRuntimeAgentSession(assets ...PlanningAssetReference) *runtimeAgentSession {
	names := []string{PlanningToolFlowSearch, PlanningToolFlowGet, PlanningToolWorkNodeSearch, PlanningToolWorkNodeGet, PlanningToolSkillSearch, PlanningToolSkillGet, PlanningToolMCPSearch, PlanningToolMCPGet}
	definitions := make([]agentruntime.RuntimeToolDefinition, 0, len(names))
	for _, name := range names {
		outputSchema := json.RawMessage(`{"type":"object"}`)
		if strings.HasSuffix(name, "_search") {
			outputSchema = json.RawMessage(`{"type":"array"}`)
		}
		definitions = append(definitions, agentruntime.RuntimeToolDefinition{Kind: agentruntime.RuntimeToolQuery, Name: name, Version: "v1", Description: "Read authorized planning assets.", InputSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: outputSchema, Timeout: time.Second, MaxOutputBytes: 1024})
	}
	byTool := map[string]PlanningAssetReference{}
	for _, asset := range assets {
		byTool[string(asset.Kind)+"_get__v1"] = asset
	}
	return &runtimeAgentSession{definitions: definitions, assets: byTool, incomplete: make(map[string]bool)}
}

func (session *runtimeAgentSession) ToolDefinitions() []agentruntime.RuntimeToolDefinition {
	return append([]agentruntime.RuntimeToolDefinition(nil), session.definitions...)
}

func (session *runtimeAgentSession) ExecuteRuntimeTool(_ context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	if strings.HasSuffix(call.Name, "_search__"+PlanningToolVersion) {
		getName := strings.Replace(call.Name, "_search__", "_get__", 1)
		if asset, ok := session.assets[getName]; ok {
			session.queried = append(session.queried, asset)
			return json.Marshal([]PlanningAssetReference{asset})
		}
		if session.incomplete[call.Name] {
			return json.RawMessage("[" + strings.TrimSuffix(strings.Repeat(`{},`, 100), ",") + "]"), nil
		}
		return json.RawMessage(`[]`), nil
	}
	if asset, ok := session.assets[call.Name]; ok {
		session.queried = append(session.queried, asset)
	}
	return json.RawMessage(`{}`), nil
}

func (session *runtimeAgentSession) QueriedAssets() []PlanningAssetReference {
	result := make([]PlanningAssetReference, 0, len(session.queried))
	seen := make(map[string]struct{}, len(session.queried))
	for _, asset := range session.queried {
		key := planningAssetKey(asset)
		if _, exists := seen[key]; !exists {
			seen[key] = struct{}{}
			result = append(result, asset)
		}
	}
	return result
}

func newRuntimeAgentForTest(t *testing.T, runtime agentruntime.Runtime, session PlanningToolSession) *RuntimeAgent {
	t.Helper()
	agent, err := NewRuntimeAgent(RuntimeAgentConfig{Runtime: runtime, Models: runtimeAgentModelResolver(), ToolSessions: &runtimeAgentSessionFactory{session: session}})
	if err != nil {
		t.Fatal(err)
	}
	return agent
}

func runtimeAgentModelResolver() PlanningModelResolver {
	return PlanningModelResolverFunc(func(context.Context) (modelconfig.FrozenModel, error) {
		return modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://gateway.example/v1", APIKey: "secret", Model: "planner-model"}, nil
	})
}

func runtimeAgentContext(t *testing.T) context.Context {
	t.Helper()
	return identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}})
}

func runtimeAgentRequest() AgentRequest {
	return AgentRequest{Request: Request{TaskID: "task-1", WorkspaceID: "workspace-a", Intent: "Plan this task.", Revision: 1, Policy: CapabilityPolicy{Models: []string{"coding"}}}}
}

func planningPromptContract(request agentruntime.RuntimeRequest) *agentruntime.StructuredOutput {
	_, contract, ok := strings.Cut(request.SystemPrompt, "\n\nTerminal contract: ")
	if !ok {
		return nil
	}
	name, schema, ok := strings.Cut(contract, "\nRequired terminal JSON Schema:\n")
	if !ok {
		return nil
	}
	return &agentruntime.StructuredOutput{Name: name, Schema: json.RawMessage(schema)}
}
