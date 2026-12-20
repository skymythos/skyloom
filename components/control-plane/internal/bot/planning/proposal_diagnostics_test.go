package flowplanner

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
)

func diagnosticProposal() Proposal {
	return Proposal{Source: Source{Kind: SourceGenerated}, Explanation: "Implement and verify", Confidence: 0.9, Risk: RiskLow, WorkNodes: []flowspec.WorkNode{
		{ID: "implement", Title: "Implement", Kind: flowspec.WorkNodeGenerated, Prompt: "Implement", Model: "coding", Outputs: []string{"patch"}},
		{ID: "review", Title: "Review", Kind: flowspec.WorkNodeGenerated, Prompt: "Review", Model: "coding", DependsOn: []string{"implement"}, Inputs: []string{"implement.patch"}, Outputs: []string{"report"}},
	}}
}

// 一次提交同时含字段、不同节点、依赖与输入错误时全部返回；调用方不能收到部分可执行节点。
func TestProposalCollectsIndependentDiagnostics(t *testing.T) {
	proposal := diagnosticProposal()
	proposal.Explanation = ""
	proposal.Confidence = 2
	proposal.Source.Kind = "unknown"
	proposal.WorkNodes[0].Title = ""
	proposal.WorkNodes[0].Prompt = ""
	proposal.WorkNodes[0].Model = "forbidden"
	proposal.WorkNodes[0].Outputs = []string{"bad output"}
	proposal.WorkNodes[1].Skills = []string{"secret-skill"}
	proposal.WorkNodes[1].MCP = []string{"secret-mcp"}
	proposal.WorkNodes[1].DependsOn = []string{"missing"}
	proposal.WorkNodes[1].Inputs = []string{"missing.one", "implement.missing"}
	nodes, err := normalizeAndValidateProposal(proposal, CapabilityPolicy{Models: []string{"coding"}}, nil)
	if nodes != nil || err == nil {
		t.Fatalf("invalid candidate returned nodes=%+v err=%v", nodes, err)
	}
	if !errors.Is(err, ErrInvalidProposal) || !errors.Is(err, ErrPolicyViolation) {
		t.Fatalf("lost typed causes: %v", err)
	}
	findings := proposalDiagnosticKeys(err)
	for _, want := range []string{
		"proposal.required_fields||/explanation", "proposal.required_fields||/confidence", "proposal.source||/source",
		"node.required_fields|implement|/worknodes/title", "node.generated_contract|implement|/worknodes/prompt", "node.model|implement|/worknodes/model",
		"node.output|implement|/worknodes/outputs/bad output", "node.skill|review|/worknodes/skills/secret-skill", "node.mcp|review|/worknodes/mcp/secret-mcp",
		"graph.missing_dependency|review|/worknodes/dependsOn/missing", "graph.input|review|/worknodes/inputs/missing.one", "graph.input|review|/worknodes/inputs/implement.missing",
	} {
		if !findings[want] {
			t.Errorf("missing %s in %v", want, findings)
		}
	}
	for _, text := range []string{"invalid proposal source", `model "forbidden"`, `invalid output "bad output"`, `depends on unknown worknode "missing"`, `invalid input "missing.one"`} {
		if !strings.Contains(err.Error(), text) {
			t.Errorf("lost original explanation %q: %v", text, err)
		}
	}
}

// 修正一个原有缺陷后，其余缺陷的身份必须是之前集合的子集，不能被误判成新回归。
func TestProposalRepairDoesNotRevealHiddenIndependentFinding(t *testing.T) {
	proposal := diagnosticProposal()
	proposal.WorkNodes[0].Prompt = ""
	proposal.WorkNodes[1].Prompt = ""
	proposal.WorkNodes[1].Model = "forbidden"
	policy := CapabilityPolicy{Models: []string{"coding"}}
	_, err := normalizeAndValidateProposal(proposal, policy, nil)
	before := proposalDiagnosticKeys(err)
	if len(before) != 3 {
		t.Fatalf("expected all three initial findings: %v", before)
	}
	proposal.WorkNodes[0].Prompt = "Implement"
	_, err = normalizeAndValidateProposal(proposal, policy, nil)
	after := proposalDiagnosticKeys(err)
	if len(after) != 2 {
		t.Fatalf("remaining findings=%v", after)
	}
	for key := range after {
		if !before[key] {
			t.Fatalf("repair introduced previously hidden finding %s", key)
		}
	}
	proposal.WorkNodes[1].Prompt = "Review"
	proposal.WorkNodes[1].Model = "coding"
	nodes, err := normalizeAndValidateProposal(proposal, policy, nil)
	if err != nil || len(nodes) != 2 {
		t.Fatalf("repaired candidate=%+v err=%v", nodes, err)
	}
}

func TestProposalOutputContractsAndCollectionsAllChecked(t *testing.T) {
	proposal := diagnosticProposal()
	node := &proposal.WorkNodes[0]
	node.Outputs = []string{"patch", "patch", "report"}
	node.Skills = []string{"allowed", "allowed"}
	node.Inputs = []string{"task.input", "task.input"}
	node.OutputContracts = map[string]flowspec.ArtifactContract{"patch": {}, "report": {}, "absent": {}}
	node.CompletionApproval = &flowspec.CompletionApproval{Artifact: "missing", OnTimeout: "continue"}
	policy := CapabilityPolicy{Models: []string{"coding"}, Skills: []string{"allowed"}}
	_, err := normalizeAndValidateProposal(proposal, policy, nil)
	keys := proposalDiagnosticKeys(err)
	for _, path := range []string{"outputs", "skills", "inputs"} {
		if !keys["node.duplicate_value|implement|/worknodes/"+path] {
			t.Errorf("lost duplicate %s", path)
		}
	}
	for _, name := range []string{"patch", "report", "absent"} {
		if !keys["node.output_contract|implement|/worknodes/outputContracts/"+name] {
			t.Errorf("lost output contract %s", name)
		}
	}
	if !keys["node.completion_approval|implement|/worknodes/completionApproval"] {
		t.Fatal("approval was masked by output contract")
	}
	for i := 0; i < 20; i++ {
		_, next := normalizeAndValidateProposal(proposal, policy, nil)
		if next.Error() != err.Error() {
			t.Fatal("map traversal changed diagnostic order")
		}
	}
}

func TestProposalGraphRulesRemainEnforcedWithLocalErrors(t *testing.T) {
	proposal := diagnosticProposal()
	proposal.WorkNodes[0].Prompt = ""
	proposal.WorkNodes[0].DependsOn = []string{"review"}
	_, err := normalizeAndValidateProposal(proposal, CapabilityPolicy{Models: []string{"coding"}}, nil)
	if keys := proposalDiagnosticKeys(err); !keys["graph.cycle||/worknodes/dependsOn"] || !keys["node.generated_contract|implement|/worknodes/prompt"] {
		t.Fatalf("cycle masked: %v", keys)
	}
	proposal = diagnosticProposal()
	proposal.WorkNodes[0].PromoteChanges = true
	proposal.WorkNodes[1].PromoteChanges = true
	proposal.WorkNodes[1].DependsOn = nil
	proposal.WorkNodes[1].Inputs = nil
	proposal.WorkNodes[0].Prompt = ""
	_, err = normalizeAndValidateProposal(proposal, CapabilityPolicy{Models: []string{"coding"}}, nil)
	if !proposalDiagnosticKeys(err)["graph.code_promotion||/worknodes/promoteChanges"] || !strings.Contains(err.Error(), "parallel Task branch promotion cannot merge code") {
		t.Fatalf("promotion check masked: %v", err)
	}
	proposal.WorkNodes[1].ID = "implement"
	nodes, err := normalizeAndValidateProposal(proposal, CapabilityPolicy{Models: []string{"coding"}}, nil)
	if nodes != nil || !proposalDiagnosticKeys(err)["node.duplicate_id|implement|/worknodes/id"] {
		t.Fatalf("duplicate identity accepted: %v", err)
	}
}

func TestProposalDiagnosticCollectionDoesNotMutateInput(t *testing.T) {
	proposal := diagnosticProposal()
	proposal.WorkNodes[0].Outputs = []string{"z", "a"}
	proposal.WorkNodes[0].Prompt = ""
	before := append([]string(nil), proposal.WorkNodes[0].Outputs...)
	_, _ = normalizeAndValidateProposal(proposal, CapabilityPolicy{Models: []string{"coding"}}, nil)
	if !reflect.DeepEqual(before, proposal.WorkNodes[0].Outputs) {
		t.Fatal("validation mutated caller's output order")
	}
}

func proposalDiagnosticKeys(err error) map[string]bool {
	keys := map[string]bool{}
	var visit func(error)
	visit = func(value error) {
		if value == nil {
			return
		}
		if diagnostic, ok := value.(*CandidateDiagnostic); ok {
			keys[diagnostic.RuleID+"|"+diagnostic.NodeKey+"|"+diagnostic.FieldPath] = true
			return
		}
		if joined, ok := value.(interface{ Unwrap() []error }); ok {
			for _, child := range joined.Unwrap() {
				visit(child)
			}
			return
		}
		if wrapped, ok := value.(interface{ Unwrap() error }); ok {
			visit(wrapped.Unwrap())
		}
	}
	visit(err)
	return keys
}

// 同节点同时缺少两项能力时必须一次展示；修好 Skills 后只剩原 MCP finding。
func TestCapabilityDiagnosticsExposeAllUnsupportedFeatures(t *testing.T) {
	capabilities := plannerExecutionCapabilities("machine")
	capabilities.Features.Skills = "unsupported"
	capabilities.Features.MCP = "unsupported"
	node := diagnosticProposal().WorkNodes[0]
	node.Skills = []string{"skill"}
	node.MCP = []string{"server"}
	before := candidateDiagnostics(bindAndValidateExecutionCapabilities(&node, capabilities))
	if len(before) != 2 {
		t.Fatalf("capability findings=%+v", before)
	}
	node.Skills = nil
	after := candidateDiagnostics(bindAndValidateExecutionCapabilities(&node, capabilities))
	if len(after) != 1 || after[0].FieldPath != "/worknodes/mcp" {
		t.Fatalf("remaining findings=%+v", after)
	}
	found := false
	for _, prior := range before {
		if prior.RuleID == after[0].RuleID && prior.FieldPath == after[0].FieldPath && prior.NodeKey == after[0].NodeKey {
			found = true
		}
	}
	if !found {
		t.Fatal("fixed feature exposed a previously hidden finding")
	}
}

// main 的不限时合同合入后，非法显式时长仍应成为可局部修复的稳定诊断。
func TestProposalTimeoutDiagnosticsSurviveMainIntegration(t *testing.T) {
	proposal := diagnosticProposal()
	proposal.WorkNodes[0].AttemptBudget.Timeout = "PT0S"
	proposal.WorkNodes[1].Prompt = ""
	_, err := normalizeAndValidateProposal(proposal, CapabilityPolicy{Models: []string{"coding"}}, nil)
	findings := proposalDiagnosticKeys(err)
	for _, key := range []string{"node.attempt_timeout|implement|/worknodes/attemptBudget/timeout", "node.generated_contract|review|/worknodes/prompt"} {
		if !findings[key] {
			t.Fatalf("missing %s: %v", key, findings)
		}
	}
	proposal.WorkNodes[0].AttemptBudget.Timeout = ""
	proposal.WorkNodes[1].Prompt = "Review"
	nodes, err := normalizeAndValidateProposal(proposal, CapabilityPolicy{Models: []string{"coding"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, node := range nodes {
		if node.AttemptBudget.Timeout != "" {
			t.Fatalf("introduced implicit timeout: %+v", node.AttemptBudget)
		}
	}
}
