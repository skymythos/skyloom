package flowplanner

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

func plannerExecutionCapabilities(kind string) *executionmanifest.ExecutionCapabilitySnapshot {
	capabilities := &executionmanifest.ExecutionCapabilitySnapshot{
		TargetKind: kind, TargetID: "machine-1", ObservedAt: time.Now().UTC(),
		ManifestVersion: executionmanifest.APIVersion, Platform: "darwin/arm64", Evidence: "observed",
		Profile: executionmanifest.ExecutionProfileCapabilities{
			ID: "coding", Revision: "profile-v1", RuntimeID: "claude", ModelID: "claude-sonnet", ModelSource: executionmanifest.ModelSourceLocalCLI,
			CLIExecutableSHA256: strings.Repeat("a", 64), AdapterExecutableSHA256: strings.Repeat("b", 64), Unattended: true,
		},
		Features: executionmanifest.ExecutionFeatures{
			Skills: executionmanifest.CapabilitySupported, MCP: executionmanifest.CapabilitySupported,
			Subagents: executionmanifest.CapabilityUnsupported, SystemEnvironment: executionmanifest.CapabilityUnsupported,
		},
	}
	if kind == executionmanifest.ExecutionTargetSandbox {
		capabilities.TargetID, capabilities.Platform, capabilities.Evidence = "sandbox-1", "linux/amd64", "declared"
		capabilities.Profile.ModelSource = executionmanifest.ModelSourcePlatform
		capabilities.Profile.SupportedRuntimeIDs = []string{"pi"}
		capabilities.Profile.CLIExecutableSHA256, capabilities.Profile.AdapterExecutableSHA256 = "", ""
	}
	capabilities.Seal()
	return capabilities
}

func TestServiceFreezesIndependentExecutionCapabilities(t *testing.T) {
	capabilities := plannerExecutionCapabilities(executionmanifest.ExecutionTargetMachine)
	proposal := validProposal()
	service, err := New(Config{Agent: &fakeAgent{proposal: proposal}})
	if err != nil {
		t.Fatal(err)
	}
	request := Request{TaskID: "task-capability", WorkspaceID: "workspace-a", Intent: "Implement change", Revision: 1,
		Policy: CapabilityPolicy{Models: []string{"coding"}, Skills: []string{"tdd", "codegraph"}, MCP: []string{"issues"}, ExecutionCapabilities: capabilities}}
	snapshot, err := service.Plan(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.ExecutionCapabilities == capabilities || snapshot.ExecutionCapabilities.Profile.RuntimeID != "claude" || snapshot.WorkNodes[0].AgentRuntime.Name != "claude" {
		t.Fatalf("frozen execution binding = %#v", snapshot)
	}
	if err := VerifySnapshotDigest(snapshot); err != nil {
		t.Fatal(err)
	}
	capabilities.Profile.RuntimeID = "codex"
	if snapshot.ExecutionCapabilities.Profile.RuntimeID != "claude" {
		t.Fatal("caller mutated the frozen capability snapshot")
	}
	tampered := snapshot
	tampered.ExecutionCapabilities = snapshot.ExecutionCapabilities.Clone()
	tampered.ExecutionCapabilities.Profile.RuntimeID = "codex"
	if err := VerifySnapshotDigest(tampered); !errors.Is(err, ErrInvalidProposal) {
		t.Fatalf("tampered execution capabilities accepted: %v", err)
	}
}

func TestServiceRejectsUnavailableExecutionCapabilities(t *testing.T) {
	for _, test := range []struct {
		name   string
		mutate func(*executionmanifest.ExecutionCapabilitySnapshot, *Proposal)
		want   string
	}{
		{"other CLI", func(_ *executionmanifest.ExecutionCapabilitySnapshot, p *Proposal) {
			p.WorkNodes[0].AgentRuntime.Name = "codex"
		}, "runtime"},
		{"Skills unsupported", func(c *executionmanifest.ExecutionCapabilitySnapshot, _ *Proposal) {
			c.Features.Skills = executionmanifest.CapabilityUnsupported
		}, "Skills"},
		{"MCP unknown", func(c *executionmanifest.ExecutionCapabilitySnapshot, _ *Proposal) {
			c.Features.MCP = executionmanifest.CapabilityUnknown
		}, "MCP"},
		{"subagents unsupported", func(_ *executionmanifest.ExecutionCapabilitySnapshot, p *Proposal) {
			p.WorkNodes[0].Subagents = []executionmanifest.Subagent{{Name: "review"}}
		}, "subagents"},
		{"system environment unsupported", func(_ *executionmanifest.ExecutionCapabilitySnapshot, p *Proposal) {
			p.WorkNodes[0].Environment = []executionmanifest.EnvironmentVariable{{Name: "TOKEN", ValueFromSystemEnv: "TOKEN"}}
		}, "system environment"},
		{"wrong profile", func(_ *executionmanifest.ExecutionCapabilitySnapshot, p *Proposal) { p.WorkNodes[0].Model = "other" }, "model"},
	} {
		t.Run(test.name, func(t *testing.T) {
			capabilities := plannerExecutionCapabilities(executionmanifest.ExecutionTargetMachine)
			proposal := validProposal()
			test.mutate(capabilities, &proposal)
			capabilities.Seal()
			service, _ := New(Config{Agent: &fakeAgent{proposal: proposal}})
			_, err := service.Plan(t.Context(), Request{TaskID: "task-capability", WorkspaceID: "workspace-a", Intent: "Implement change", Revision: 1,
				Policy: CapabilityPolicy{Models: []string{"coding"}, Skills: []string{"tdd", "codegraph"}, MCP: []string{"issues"}, ExecutionCapabilities: capabilities}})
			if !errors.Is(err, ErrPolicyViolation) || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Plan() error = %v, want policy violation containing %q", err, test.want)
			}
		})
	}
}

func TestServiceRejectsStaleOrInvalidExecutionSnapshotBeforeAgent(t *testing.T) {
	for _, test := range []struct {
		name   string
		mutate func(*executionmanifest.ExecutionCapabilitySnapshot)
	}{
		{"stale", func(c *executionmanifest.ExecutionCapabilitySnapshot) {
			c.ObservedAt = time.Now().Add(-6 * time.Minute)
		}},
		{"changed without revision", func(c *executionmanifest.ExecutionCapabilitySnapshot) { c.Profile.RuntimeID = "codex" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			capabilities := plannerExecutionCapabilities(executionmanifest.ExecutionTargetMachine)
			test.mutate(capabilities)
			agent := &fakeAgent{proposal: validProposal()}
			service, _ := New(Config{Agent: agent})
			_, err := service.Plan(t.Context(), Request{TaskID: "task-capability", WorkspaceID: "workspace-a", Intent: "Implement change", Revision: 1,
				Policy: CapabilityPolicy{Models: []string{"coding"}, ExecutionCapabilities: capabilities}})
			if !errors.Is(err, ErrInvalidRequest) || agent.request.Request.TaskID != "" {
				t.Fatalf("request reached agent despite invalid capabilities: %v", err)
			}
		})
	}
}

func TestCloudExplicitSupportedRuntimeIsPreserved(t *testing.T) {
	capabilities := plannerExecutionCapabilities(executionmanifest.ExecutionTargetSandbox)
	node := flowspec.WorkNode{ID: "implement", Model: "coding", AgentRuntime: executionmanifest.AgentRuntime{Name: "pi"}}
	if err := bindAndValidateExecutionCapabilities(&node, capabilities); err != nil || node.AgentRuntime.Name != "pi" {
		t.Fatalf("supported explicit runtime was changed: node=%#v error=%v", node, err)
	}
	capabilities.TargetKind = executionmanifest.ExecutionTargetMachine
	if err := bindAndValidateExecutionCapabilities(&node, capabilities); err == nil {
		t.Fatal("local machine accepted a second CLI runtime")
	}
}

type templateCapabilitySession struct {
	*runtimeAgentSession
	reference PlanningAssetReference
	content   json.RawMessage
}

func (session *templateCapabilitySession) ExecuteRuntimeTool(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	if call.Name != PlanningToolWorkNodeGet+"__"+PlanningToolVersion {
		return session.runtimeAgentSession.ExecuteRuntimeTool(ctx, call)
	}
	return json.Marshal(struct {
		Reference PlanningAssetReference `json:"reference"`
		Content   json.RawMessage        `json:"content"`
	}{session.reference, session.content})
}

func TestExactTemplateContentMustFitSelectedExecutionTarget(t *testing.T) {
	reference := PlanningAssetReference{Kind: PlanningAssetWorkNode, Name: "review", Version: "1.0.0", Digest: strings.Repeat("c", 64)}
	capabilities := plannerExecutionCapabilities(executionmanifest.ExecutionTargetSandbox)
	request := Request{TaskID: "task-capability", WorkspaceID: "workspace-a", Revision: 1,
		Policy: CapabilityPolicy{Models: []string{"coding"}, ExecutionCapabilities: capabilities}}
	newProposal := func() Proposal {
		return Proposal{WorkNodes: []flowspec.WorkNode{{ID: "review", Model: "coding", Kind: flowspec.WorkNodeTemplate,
			Template: &flowspec.WorkNodeReference{Name: reference.Name, Version: reference.Version, Digest: reference.Digest}}}}
	}
	for _, test := range []struct {
		name, content, want string
	}{
		{"hidden MCP", `{"model":"old-profile","agentRuntime":"pi","skills":[],"mcp":["database"]}`, "MCP"},
		{"unsupported runtime", `{"model":"old-profile","agentRuntime":"codex","skills":[],"mcp":[]}`, "runtime"},
		{"supported alternate runtime", `{"model":"old-profile","agentRuntime":"pi","skills":[],"mcp":[]}`, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			capabilities.Features.MCP = executionmanifest.CapabilityUnsupported
			capabilities.Seal()
			session := &templateCapabilitySession{runtimeAgentSession: newRuntimeAgentSession(reference), reference: reference, content: json.RawMessage(test.content)}
			proposal := newProposal()
			err := validateProposalTemplateCapabilities(t.Context(), request, session, &proposal)
			if test.want == "" {
				if err != nil || proposal.WorkNodes[0].AgentRuntime.Name != "pi" {
					t.Fatalf("template runtime not preserved: proposal=%#v error=%v", proposal, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("template incompatibility = %v, want %q", err, test.want)
			}
		})
	}
}

func TestGeneratedProposalContractOnlyOffersSelectedExecutionProfile(t *testing.T) {
	capabilities := plannerExecutionCapabilities(executionmanifest.ExecutionTargetMachine)
	capabilities.Features.Skills = executionmanifest.CapabilityUnknown
	capabilities.Features.MCP = executionmanifest.CapabilityUnsupported
	capabilities.Seal()
	output, err := proposalStructuredOutputForPolicy(CapabilityPolicy{Models: []string{"coding", "other"}, ExecutionCapabilities: capabilities})
	if err != nil {
		t.Fatal(err)
	}
	var schema map[string]any
	if err := json.Unmarshal(output.Schema, &schema); err != nil {
		t.Fatal(err)
	}
	fields := schema["properties"].(map[string]any)["worknodes"].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)
	models := fields["model"].(map[string]any)["enum"].([]any)
	if len(models) != 1 || models[0] != "coding" {
		t.Fatalf("model options = %#v", models)
	}
	for _, name := range []string{"skills", "mcp"} {
		if maxItems := fields[name].(map[string]any)["maxItems"]; maxItems != float64(0) {
			t.Fatalf("%s maxItems = %#v", name, maxItems)
		}
	}
}

type candidateCapabilitySession struct {
	*runtimeAgentSession
	search  map[string]json.RawMessage
	details map[string]json.RawMessage
}

func (session *candidateCapabilitySession) ExecuteRuntimeTool(_ context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	if raw, ok := session.search[call.Name]; ok {
		return raw, nil
	}
	var input struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(call.Arguments, &input); err != nil {
		return nil, err
	}
	if raw, ok := session.details[call.Name+"/"+input.Name]; ok {
		return raw, nil
	}
	return nil, errors.New("asset is unavailable")
}

func candidateSummary(reference PlanningAssetReference) json.RawMessage {
	raw, _ := json.Marshal(map[string]any{"reference": reference, "title": reference.Name})
	return raw
}

func candidateDetail(reference PlanningAssetReference, content string) json.RawMessage {
	raw, _ := json.Marshal(struct {
		Reference PlanningAssetReference `json:"reference"`
		Content   json.RawMessage        `json:"content"`
	}{reference, json.RawMessage(content)})
	return raw
}

func TestFlowCandidatesExcludeUnavailableCLIWithExactEvidence(t *testing.T) {
	bad := PlanningAssetReference{Kind: PlanningAssetFlow, Name: "codex-flow", Version: "1.0.0", Digest: strings.Repeat("a", 64)}
	good := PlanningAssetReference{Kind: PlanningAssetFlow, Name: "claude-flow", Version: "1.0.0", Digest: strings.Repeat("b", 64)}
	summaries := []json.RawMessage{candidateSummary(bad), candidateSummary(good)}
	search, _ := json.Marshal(summaries)
	inner := &candidateCapabilitySession{runtimeAgentSession: newRuntimeAgentSession(), search: map[string]json.RawMessage{PlanningToolFlowSearch + "__v1": search}, details: map[string]json.RawMessage{
		PlanningToolFlowGet + "__v1/" + bad.Name:  candidateDetail(bad, `{"worknodes":[{"id":"implement","model":"old-profile","agentRuntime":"codex"}]}`),
		PlanningToolFlowGet + "__v1/" + good.Name: candidateDetail(good, `{"worknodes":[{"id":"implement","model":"old-profile","agentRuntime":"claude"}]}`),
	}}
	request := Request{TaskID: "task-capability", WorkspaceID: "workspace-a", Revision: 1,
		Policy: CapabilityPolicy{Models: []string{"coding"}, ExecutionCapabilities: plannerExecutionCapabilities(executionmanifest.ExecutionTargetMachine)}}
	budget := newPlanningBudgetSession(inner, request.WorkspaceID, 8)
	matching := newFlowMatchSession(budget)
	if _, err := invokePlanningTool(t.Context(), request, matching, PlanningToolFlowSearch, map[string]any{"query": "task", "limit": 2}); err != nil {
		t.Fatal(err)
	}
	filtered, excluded, err := filterFlowCandidates(t.Context(), request, matching, budget, summaries)
	if err != nil {
		t.Fatal(err)
	}
	var candidates []json.RawMessage
	if json.Unmarshal(filtered, &candidates) != nil || len(candidates) != 1 || !strings.Contains(string(candidates[0]), good.Name) {
		t.Fatalf("compatible candidates = %s", filtered)
	}
	if len(excluded) != 1 || excluded[0].Reference != bad || !strings.Contains(excluded[0].Reason, "codex") {
		t.Fatalf("excluded evidence = %#v", excluded)
	}
	decision := FlowDecision{Mode: "reuse", Selected: &good, Assessments: append([]FlowAssessment{{Reference: good, Suitable: true, Reason: "fits task and target"}}, excluded...), Reason: "reuse", Confidence: 0.9, Risk: RiskLow}
	if err := matching.ValidateDecision(decision); err != nil {
		t.Fatalf("screened matching evidence rejected: %v", err)
	}
	if budget.remaining() != 5 {
		t.Fatalf("unexpected screening budget = %d", budget.remaining())
	}
}

func TestGenerationCandidateScreeningLeavesBudgetForPlainCLIFlow(t *testing.T) {
	capabilities := plannerExecutionCapabilities(executionmanifest.ExecutionTargetMachine)
	request := Request{TaskID: "task-capability", WorkspaceID: "workspace-a", Revision: 1,
		Policy: CapabilityPolicy{Models: []string{"coding"}, ExecutionCapabilities: capabilities}}
	inner := &candidateCapabilitySession{runtimeAgentSession: newRuntimeAgentSession(), search: map[string]json.RawMessage{
		PlanningToolSkillSearch + "__v1": json.RawMessage(`[]`), PlanningToolMCPSearch + "__v1": json.RawMessage(`[]`),
	}}
	budget := newPlanningBudgetSession(inner, request.WorkspaceID, 3)
	discovery, err := discoverGenerationAssets(t.Context(), request, newGenerationSession(budget))
	if err != nil || budget.failed() || !discovery.Skills.Complete || !discovery.MCP.Complete {
		t.Fatalf("plain CLI discovery = %#v, error=%v, budget failed=%v", discovery, err, budget.failed())
	}
	if discovery.WorkNodes.Complete || discovery.WorkNodes.IncompleteReason == "" || len(discovery.WorkNodes.Candidates) != 0 {
		t.Fatalf("unsearched WorkNode catalog was misreported: %#v", discovery.WorkNodes)
	}
}

func TestWorkNodeCandidatesExcludeUnavailableRuntimeAndKeepFailureDistinct(t *testing.T) {
	bad := PlanningAssetReference{Kind: PlanningAssetWorkNode, Name: "codex-review", Version: "1.0.0", Digest: strings.Repeat("a", 64)}
	good := PlanningAssetReference{Kind: PlanningAssetWorkNode, Name: "claude-review", Version: "1.0.0", Digest: strings.Repeat("b", 64)}
	request := Request{TaskID: "task-capability", WorkspaceID: "workspace-a", Revision: 1,
		Policy: CapabilityPolicy{Models: []string{"coding"}, ExecutionCapabilities: plannerExecutionCapabilities(executionmanifest.ExecutionTargetMachine)}}
	catalog := GenerationDiscoveryCatalog{Candidates: []json.RawMessage{candidateSummary(bad), candidateSummary(good)}, Complete: true}
	inner := &candidateCapabilitySession{runtimeAgentSession: newRuntimeAgentSession(), details: map[string]json.RawMessage{
		PlanningToolWorkNodeGet + "__v1/" + bad.Name:  candidateDetail(bad, `{"model":"old-profile","agentRuntime":"codex","skills":[],"mcp":[]}`),
		PlanningToolWorkNodeGet + "__v1/" + good.Name: candidateDetail(good, `{"model":"old-profile","agentRuntime":"claude","skills":[],"mcp":[]}`),
	}}
	filtered, err := filterWorkNodeCandidates(t.Context(), request, inner, catalog)
	if err != nil || !filtered.Complete || len(filtered.Candidates) != 1 || len(filtered.Excluded) != 1 || filtered.Excluded[0].Reference != bad {
		t.Fatalf("screened WorkNodes = %#v, error=%v", filtered, err)
	}
	delete(inner.details, PlanningToolWorkNodeGet+"__v1/"+good.Name)
	if _, err := filterWorkNodeCandidates(t.Context(), request, inner, catalog); err == nil {
		t.Fatal("failed exact WorkNode read was treated as an incompatible candidate")
	}
}

func TestExactWorkNodeReadIsReusedWithinAuthorizedPlanningSession(t *testing.T) {
	reference := PlanningAssetReference{Kind: PlanningAssetWorkNode, Name: "review", Version: "1.0.0", Digest: strings.Repeat("d", 64)}
	inner := &candidateCapabilitySession{runtimeAgentSession: newRuntimeAgentSession(), details: map[string]json.RawMessage{
		PlanningToolWorkNodeGet + "__v1/" + reference.Name: candidateDetail(reference, `{"model":"old","agentRuntime":"claude"}`),
	}}
	budget := newPlanningBudgetSession(inner, "workspace-a", 1)
	request := Request{TaskID: "task-capability", WorkspaceID: "workspace-a", Revision: 1}
	args := map[string]string{"name": reference.Name, "version": reference.Version, "digest": reference.Digest}
	first, err := invokePlanningTool(t.Context(), request, budget, PlanningToolWorkNodeGet, args)
	if err != nil || budget.remaining() != 0 {
		t.Fatalf("first exact read = %s, error=%v, remaining=%d", first, err, budget.remaining())
	}
	second, err := invokePlanningTool(t.Context(), request, budget, PlanningToolWorkNodeGet, args)
	if err != nil || string(second) != string(first) || budget.failed() {
		t.Fatalf("cached exact read = %s, error=%v, failed=%v", second, err, budget.failed())
	}
	shuffled := agentruntime.RuntimeToolCall{WorkspaceID: "workspace-a", Name: PlanningToolWorkNodeGet + "__v1", Arguments: json.RawMessage(`{"digest":"` + reference.Digest + `", "version":"1.0.0", "name":"review"}`)}
	third, err := budget.ExecuteRuntimeTool(t.Context(), shuffled)
	if err != nil || string(third) != string(first) || budget.remaining() != 0 {
		t.Fatalf("same reference in another JSON order was not cached: %v", err)
	}
	other := map[string]string{"name": reference.Name, "version": "2.0.0", "digest": reference.Digest}
	if _, err := invokePlanningTool(t.Context(), request, budget, PlanningToolWorkNodeGet, other); err == nil {
		t.Fatal("different exact release reused the cached result")
	}
	wrongWorkspace := shuffled
	wrongWorkspace.WorkspaceID = "workspace-b"
	if _, err := budget.ExecuteRuntimeTool(t.Context(), wrongWorkspace); err == nil {
		t.Fatal("cached exact release crossed the authorized workspace boundary")
	}
}
