package flowplanner_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	planningstate "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/state"
	planningstore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/store"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
)

type candidateRuntimeFunc func(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error)

func (run candidateRuntimeFunc) Run(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	return run(ctx, request)
}

type emptyCandidateSession struct {
	definitions []agentruntime.RuntimeToolDefinition
}

func newEmptyCandidateSession() *emptyCandidateSession {
	names := []string{"flow_search", "flow_get", "worknode_search", "worknode_get", "skill_search", "skill_get", "mcp_search", "mcp_get"}
	definitions := make([]agentruntime.RuntimeToolDefinition, 0, len(names))
	for _, name := range names {
		output := json.RawMessage(`{"type":"object"}`)
		if strings.HasSuffix(name, "_search") {
			output = json.RawMessage(`{"type":"array"}`)
		}
		definitions = append(definitions, agentruntime.RuntimeToolDefinition{Kind: agentruntime.RuntimeToolQuery, Name: name, Version: flowplanner.PlanningToolVersion, Description: "Read the empty authorized asset catalog.", InputSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: output, Timeout: time.Second, MaxOutputBytes: 1024})
	}
	return &emptyCandidateSession{definitions: definitions}
}

func (session *emptyCandidateSession) ToolDefinitions() []agentruntime.RuntimeToolDefinition {
	return append([]agentruntime.RuntimeToolDefinition(nil), session.definitions...)
}
func (session *emptyCandidateSession) ExecuteRuntimeTool(_ context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	if strings.HasSuffix(call.Name, "_search__v1") {
		return json.RawMessage(`[]`), nil
	}
	return json.RawMessage(`{}`), nil
}
func (session *emptyCandidateSession) QueriedAssets() []flowplanner.PlanningAssetReference {
	return nil
}

func candidateService(t *testing.T, registry *planningstore.Registry, run candidateRuntimeFunc) *flowplanner.Service {
	t.Helper()
	agent, err := flowplanner.NewRuntimeAgent(flowplanner.RuntimeAgentConfig{
		UseCandidateTools: true,
		Runtime:           run,
		Models: flowplanner.PlanningModelResolverFunc(func(context.Context) (modelconfig.FrozenModel, error) {
			return modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://gateway.example/v1", APIKey: "test-only", Model: "planner-model"}, nil
		}),
		ToolSessions: flowplanner.PlanningToolSessionFactoryFunc(func(_ context.Context, principal identity.Principal, workspaceID string) (flowplanner.PlanningToolSession, error) {
			if principal.SubjectID != "owner-one" || workspaceID != "payments" {
				t.Fatalf("asset session principal=%+v workspace=%q", principal, workspaceID)
			}
			return newEmptyCandidateSession(), nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	service, err := flowplanner.New(flowplanner.Config{Agent: agent, PlanningStore: registry})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

type candidateToolOutcome struct {
	Status            string `json:"status"`
	OperationID       string `json:"operationId"`
	CandidateRevision uint64 `json:"candidateRevision"`
	Diagnostics       []struct {
		RuleID    string `json:"ruleId"`
		NodeKey   string `json:"nodeKey"`
		FieldPath string `json:"fieldPath"`
	} `json:"diagnostics"`
	ReceiptRef string                `json:"receiptRef"`
	Candidate  *flowplanner.Proposal `json:"candidate"`
}

func callCandidateTool(t *testing.T, ctx context.Context, request agentruntime.RuntimeRequest, name string, command any) (candidateToolOutcome, error) {
	t.Helper()
	encoded, err := json.Marshal(command)
	if err != nil {
		t.Fatal(err)
	}
	output, err := request.ToolExecutor.ExecuteRuntimeTool(ctx, agentruntime.RuntimeToolCall{TurnID: request.TurnID, WorkspaceID: request.WorkspaceID, Name: name + "__v1", Arguments: encoded})
	if err != nil {
		return candidateToolOutcome{}, err
	}
	var result candidateToolOutcome
	if err := json.Unmarshal(output, &result); err != nil {
		t.Fatalf("%s output %s: %v", name, output, err)
	}
	return result, nil
}

func candidateGenerationRequest(t *testing.T, request agentruntime.RuntimeRequest) bool {
	t.Helper()
	if request.PlannerToolPolicy == nil {
		return false
	}
	if request.ToolExecutor == nil || request.WorkspaceID != "payments" || request.TurnID != planningRequestID {
		t.Fatalf("candidate runtime identity/tool executor=%+v", request)
	}
	// 空目录在 discovery 阶段已被完整枚举，generation 只需四个候选命令。
	if len(request.ToolDefinitions) != 4 || request.PlannerToolPolicy.FinalizeToolName != "flow_candidate_finalize__v1" {
		t.Fatalf("candidate tools=%d policy=%+v", len(request.ToolDefinitions), request.PlannerToolPolicy)
	}
	for _, name := range []string{"flow_candidate_read", "flow_candidate_apply", "flow_candidate_validate", "flow_candidate_finalize"} {
		found := false
		for _, definition := range request.ToolDefinitions {
			if definition.Name == name && definition.Version == "v1" {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing candidate tool %q", name)
		}
	}
	return true
}

func candidatePrelude(t *testing.T, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, bool) {
	t.Helper()
	if request.PlannerToolPolicy != nil {
		return agentruntime.RuntimeResult{}, false
	}
	if request.ToolExecutor == nil {
		return agentruntime.RuntimeResult{Text: `{"objective":"修复重试流程","constraints":[],"deliverables":["patch"],"acceptanceCriteria":["验证原触发条件"],"searchQuery":"retry"}`}, true
	}
	return agentruntime.RuntimeResult{Text: `{"mode":"generate","selected":null,"assessments":[],"reason":"没有匹配的已发布 Flow","confidence":0.9,"risk":"low"}`}, true
}

func candidateNode(id string, dependsOn ...string) flowspec.WorkNode {
	node := flowspec.WorkNode{ID: id, Title: strings.ToUpper(id), Kind: flowspec.WorkNodeGenerated, Prompt: "完成该节点并记录验收结果。", Outputs: []string{"report"}, DependsOn: dependsOn}
	if len(dependsOn) > 0 {
		node.Inputs = []string{dependsOn[0] + ".report"}
	}
	return node
}

func candidateCommand(op string, revision uint64, upsert ...flowspec.WorkNode) map[string]any {
	return map[string]any{"workspaceId": "payments", "operationId": op, "expectedRevision": revision, "upsert": upsert}
}

func TestCandidateToolsRepairOnlyAffectedNodeAndCommitWithoutSummary(t *testing.T) {
	registry := planningstore.NewMemory()
	generationCalls, totalCalls := 0, 0
	service := candidateService(t, registry, func(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		totalCalls++
		if prelude, ok := candidatePrelude(t, request); ok {
			return prelude, nil
		}
		candidateGenerationRequest(t, request)
		generationCalls++
		initial := candidateCommand("initial", 0, candidateNode("analyze"), candidateNode("execute", "missing"))
		initial["metadata"] = map[string]any{"explanation": "诊断并修复重试流程", "confidence": 0.9, "risk": "low"}
		broken, err := callCandidateTool(t, ctx, request, "flow_candidate_apply", initial)
		if err != nil {
			return agentruntime.RuntimeResult{}, err
		}
		if broken.Status != "diagnostic" || broken.CandidateRevision != 1 || len(broken.Diagnostics) == 0 {
			t.Fatalf("unknown dependency result=%+v", broken)
		}
		checkpoint, err := registry.GetPlanning(ctx, "payments", planningRequestID)
		if err != nil || checkpoint.Checkpoint == nil || checkpoint.Checkpoint.Revision != 1 || checkpoint.Checkpoint.Stage != "constructing" {
			t.Fatalf("diagnostic checkpoint=%+v err=%v", checkpoint, err)
		}
		fixed, err := callCandidateTool(t, ctx, request, "flow_candidate_apply", candidateCommand("repair-execute", 1, candidateNode("execute", "analyze")))
		if err != nil {
			return agentruntime.RuntimeResult{}, err
		}
		if fixed.Status != "applied" || fixed.CandidateRevision != 2 || len(fixed.Diagnostics) != 0 {
			t.Fatalf("repair result=%+v", fixed)
		}
		read, err := callCandidateTool(t, ctx, request, "flow_candidate_read", map[string]any{"workspaceId": "payments", "operationId": "read", "expectedRevision": 2})
		if err != nil {
			return agentruntime.RuntimeResult{}, err
		}
		if read.Candidate == nil || len(read.Candidate.WorkNodes) != 2 || read.Candidate.WorkNodes[0].ID != "analyze" || read.Candidate.WorkNodes[1].ID != "execute" || !reflect.DeepEqual(read.Candidate.WorkNodes[1].DependsOn, []string{"analyze"}) {
			t.Fatalf("local repair changed graph=%+v", read.Candidate)
		}
		committed, err := callCandidateTool(t, ctx, request, "flow_candidate_finalize", map[string]any{"workspaceId": "payments", "operationId": "finalize", "expectedRevision": 2})
		if err != nil {
			return agentruntime.RuntimeResult{}, err
		}
		if committed.Status != "committed" || committed.ReceiptRef == "" {
			t.Fatalf("finalize=%+v", committed)
		}
		return agentruntime.RuntimeResult{}, nil // 无模型总结；receipt 是唯一终态输出。
	})
	ctx, input := finalizationContext(t, "owner-one"), finalizationRequest()
	snapshot, err := service.Plan(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	if generationCalls != 1 || totalCalls != 2 || len(snapshot.WorkNodes) != 2 || snapshot.WorkNodes[0].ID != "analyze" || snapshot.WorkNodes[1].ID != "execute" {
		t.Fatalf("calls=%d generation=%d snapshot=%+v", totalCalls, generationCalls, snapshot)
	}
	if snapshot.Planning == nil || snapshot.Planning.Decision.Mode != "generate" {
		t.Fatalf("planning record=%+v", snapshot.Planning)
	}
	state, err := registry.GetPlanning(ctx, input.WorkspaceID, planningRequestID)
	if err != nil || state.State != "committed" || state.Receipt == nil {
		t.Fatalf("committed state=%+v err=%v", state, err)
	}
	if _, err := service.Plan(ctx, input); err != nil || generationCalls != 1 || totalCalls != 2 {
		t.Fatalf("replay err=%v calls=%d", err, totalCalls)
	}
}

func TestCandidateOperationReplayAndChangedPayloadConflict(t *testing.T) {
	registry := planningstore.NewMemory()
	service := candidateService(t, registry, func(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		if prelude, ok := candidatePrelude(t, request); ok {
			return prelude, nil
		}
		candidateGenerationRequest(t, request)
		command := candidateCommand("same-key", 0, candidateNode("analyze"))
		command["metadata"] = map[string]any{"explanation": "分析重试任务", "confidence": 0.9, "risk": "low"}
		first, err := callCandidateTool(t, ctx, request, "flow_candidate_apply", command)
		if err != nil || first.CandidateRevision != 1 || first.Status != "applied" {
			t.Fatalf("first=%+v err=%v", first, err)
		}
		replay, err := callCandidateTool(t, ctx, request, "flow_candidate_apply", command)
		if err != nil || replay.CandidateRevision != 1 || replay.Status != first.Status {
			t.Fatalf("replay=%+v err=%v", replay, err)
		}
		state, err := registry.GetPlanning(ctx, "payments", planningRequestID)
		if err != nil || state.Checkpoint.Revision != 1 {
			t.Fatalf("replay checkpoint=%+v err=%v", state, err)
		}
		changed := candidateCommand("same-key", 0, candidateNode("different"))
		conflict, err := callCandidateTool(t, ctx, request, "flow_candidate_apply", changed)
		if err != nil || conflict.Status != "diagnostic" || len(conflict.Diagnostics) != 1 || conflict.Diagnostics[0].RuleID != "operation.conflict" {
			t.Fatalf("changed payload=%+v err=%v", conflict, err)
		}
		read, err := callCandidateTool(t, ctx, request, "flow_candidate_read", map[string]any{"workspaceId": "payments", "operationId": "read", "expectedRevision": conflict.CandidateRevision})
		if err != nil || read.Candidate == nil || len(read.Candidate.WorkNodes) != 1 || read.Candidate.WorkNodes[0].ID != "analyze" {
			t.Fatalf("candidate mutated on conflict: %+v err=%v", read, err)
		}
		return agentruntime.RuntimeResult{}, errors.New("stop after conflict evidence")
	})
	if _, err := service.Plan(finalizationContext(t, "owner-one"), finalizationRequest()); err == nil {
		t.Fatal("expected runtime stop")
	}
}

func TestCandidateTwoNoProgressChecksBlockAndPreserveCheckpoint(t *testing.T) {
	registry := planningstore.NewMemory()
	service := candidateService(t, registry, func(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		if prelude, ok := candidatePrelude(t, request); ok {
			return prelude, nil
		}
		candidateGenerationRequest(t, request)
		initial := candidateCommand("initial", 0, candidateNode("execute", "missing"))
		initial["metadata"] = map[string]any{"explanation": "修复缺陷", "confidence": 0.9, "risk": "low"}
		first, err := callCandidateTool(t, ctx, request, "flow_candidate_apply", initial)
		if err != nil || first.Status != "diagnostic" {
			t.Fatalf("first=%+v err=%v", first, err)
		}
		one, err := callCandidateTool(t, ctx, request, "flow_candidate_validate", map[string]any{"workspaceId": "payments", "operationId": "recheck-1", "expectedRevision": first.CandidateRevision})
		if err != nil || one.Status != "diagnostic" {
			t.Fatalf("first recheck=%+v err=%v", one, err)
		}
		_, err = callCandidateTool(t, ctx, request, "flow_candidate_validate", map[string]any{"workspaceId": "payments", "operationId": "recheck-2", "expectedRevision": one.CandidateRevision})
		if !errors.Is(err, flowplanner.ErrNoPlanningProgress) {
			t.Fatalf("second recheck err=%v", err)
		}
		return agentruntime.RuntimeResult{}, err
	})
	ctx, input := finalizationContext(t, "owner-one"), finalizationRequest()
	if _, err := service.Plan(ctx, input); err == nil {
		t.Fatal("expected blocked planning")
	}
	state, err := registry.GetPlanning(ctx, input.WorkspaceID, planningRequestID)
	if err != nil || state.State != "blocked_no_progress" || state.Receipt != nil || state.Checkpoint == nil || state.Checkpoint.Revision != 3 {
		t.Fatalf("blocked state=%+v err=%v", state, err)
	}
	if _, err := service.Plan(ctx, input); !errors.Is(err, planningstate.ErrFenced) {
		t.Fatalf("blocked plan should require explicit resume: %v", err)
	}
}
