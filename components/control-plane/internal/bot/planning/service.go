// Package flowplanner owns the deterministic contract between a platform
// Planner Agent and the Task Preflight that freezes an executable Flow.
package flowplanner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/versioned"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

const SchemaVersion = "fusion.io/v1alpha1"

var (
	ErrInvalidConfig    = errors.New("invalid flow planner configuration")
	ErrInvalidRequest   = errors.New("invalid flow planning request")
	ErrInvalidProposal  = errors.New("invalid flow proposal")
	ErrPolicyViolation  = errors.New("flow proposal violates capability policy")
	ErrApprovalRequired = errors.New("flow proposal requires approval before execution")
)

var (
	identifierPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
	portPattern       = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,127}$`)
)

type SourceKind string

const (
	SourceRelease   SourceKind = "release"
	SourceGenerated SourceKind = "generated"
)

type RiskLevel string

const (
	RiskLow      RiskLevel = "low"
	RiskMedium   RiskLevel = "medium"
	RiskHigh     RiskLevel = "high"
	RiskCritical RiskLevel = "critical"
)

type Source struct {
	WorkspaceID string     `json:"workspaceId,omitempty"`
	Kind        SourceKind `json:"kind"`
	FlowID      string     `json:"flowId,omitempty"`
	Version     string     `json:"version,omitempty"`
	Digest      string     `json:"digest,omitempty"`
}

type Proposal struct {
	Source           Source                       `json:"source"`
	Explanation      string                       `json:"explanation"`
	Confidence       float64                      `json:"confidence"`
	Risk             RiskLevel                    `json:"risk"`
	WorkNodes        []flowspec.WorkNode          `json:"worknodes"`
	Policy           executionmanifest.FlowPolicy `json:"policy,omitempty"`
	AuthorizedAssets []PlanningAssetReference     `json:"-"`
	Planning         *PlanningRecord              `json:"-"`
}

type CapabilityPolicy struct {
	Models                []string                                       `json:"models"`
	Skills                []string                                       `json:"skills,omitempty"`
	MCP                   []string                                       `json:"mcp,omitempty"`
	ExecutionCapabilities *executionmanifest.ExecutionCapabilitySnapshot `json:"executionCapabilities,omitempty"`
}

type Request struct {
	TaskID      string           `json:"taskId"`
	WorkspaceID string           `json:"workspaceId"`
	Intent      string           `json:"intent"`
	Revision    uint64           `json:"revision"`
	Policy      CapabilityPolicy `json:"policy"`
}

type AgentRequest struct {
	Request Request `json:"request"`
	// Finalizer 由 Service 绑定请求和持久仓库；模型及 RPC 输入不能设置它。
	Finalizer *FinalizationService `json:"-"`
}

// Agent is the only variable seam of the module. A production adapter may use
// an LLM and task-scoped tools; tests use a deterministic in-memory adapter.
// The returned Proposal is untrusted until Service validates and freezes it.
type Agent interface {
	Propose(context.Context, AgentRequest) (Proposal, error)
}

type AgentFunc func(context.Context, AgentRequest) (Proposal, error)

func (function AgentFunc) Propose(ctx context.Context, request AgentRequest) (Proposal, error) {
	return function(ctx, request)
}

type Snapshot struct {
	SchemaVersion         string                                         `json:"schemaVersion"`
	ID                    string                                         `json:"id"`
	TaskID                string                                         `json:"taskId"`
	WorkspaceID           string                                         `json:"workspaceId"`
	Revision              uint64                                         `json:"revision"`
	Source                Source                                         `json:"source"`
	Explanation           string                                         `json:"explanation"`
	Confidence            float64                                        `json:"confidence"`
	Risk                  RiskLevel                                      `json:"risk"`
	ApprovalRequired      bool                                           `json:"approvalRequired"`
	WorkNodes             []flowspec.WorkNode                            `json:"worknodes"`
	Policy                executionmanifest.FlowPolicy                   `json:"policy,omitempty"`
	AuthorizedAssets      []PlanningAssetReference                       `json:"authorizedAssets,omitempty"`
	Planning              *PlanningRecord                                `json:"planning,omitempty"`
	ExecutionCapabilities *executionmanifest.ExecutionCapabilitySnapshot `json:"executionCapabilities,omitempty"`
	SHA256                string                                         `json:"sha256,omitempty"`
}

// Keep zero-valued policies absent so snapshots frozen before FlowPolicy was
// introduced retain their original canonical digest.
func (s Snapshot) MarshalJSON() ([]byte, error) {
	type wire struct {
		SchemaVersion         string                                         `json:"schemaVersion"`
		ID                    string                                         `json:"id"`
		TaskID                string                                         `json:"taskId"`
		WorkspaceID           string                                         `json:"workspaceId"`
		Revision              uint64                                         `json:"revision"`
		Source                Source                                         `json:"source"`
		Explanation           string                                         `json:"explanation"`
		Confidence            float64                                        `json:"confidence"`
		Risk                  RiskLevel                                      `json:"risk"`
		ApprovalRequired      bool                                           `json:"approvalRequired"`
		WorkNodes             []flowspec.WorkNode                            `json:"worknodes"`
		Policy                *executionmanifest.FlowPolicy                  `json:"policy,omitempty"`
		AuthorizedAssets      []PlanningAssetReference                       `json:"authorizedAssets,omitempty"`
		Planning              *PlanningRecord                                `json:"planning,omitempty"`
		ExecutionCapabilities *executionmanifest.ExecutionCapabilitySnapshot `json:"executionCapabilities,omitempty"`
		SHA256                string                                         `json:"sha256,omitempty"`
	}
	var policy *executionmanifest.FlowPolicy
	if s.Policy != (executionmanifest.FlowPolicy{}) {
		policy = &s.Policy
	}
	return json.Marshal(wire{SchemaVersion: s.SchemaVersion, ID: s.ID, TaskID: s.TaskID, WorkspaceID: s.WorkspaceID, Revision: s.Revision, Source: s.Source, Explanation: s.Explanation, Confidence: s.Confidence, Risk: s.Risk, ApprovalRequired: s.ApprovalRequired, WorkNodes: s.WorkNodes, Policy: policy, AuthorizedAssets: s.AuthorizedAssets, Planning: s.Planning, ExecutionCapabilities: s.ExecutionCapabilities, SHA256: s.SHA256})
}

type Config struct {
	Agent                         Agent
	MinimumAutoApprovalConfidence float64
	PlanningStore                 PlanningStore
}

type Service struct {
	agent             Agent
	minimumConfidence float64
	planningStore     PlanningStore
}

func New(config Config) (*Service, error) {
	if config.Agent == nil || config.MinimumAutoApprovalConfidence < 0 || config.MinimumAutoApprovalConfidence > 1 {
		return nil, ErrInvalidConfig
	}
	if config.MinimumAutoApprovalConfidence == 0 {
		config.MinimumAutoApprovalConfidence = 0.8
	}
	return &Service{agent: config.Agent, minimumConfidence: config.MinimumAutoApprovalConfidence, planningStore: config.PlanningStore}, nil
}

func (service *Service) Plan(ctx context.Context, request Request) (Snapshot, error) {
	if service == nil || service.agent == nil {
		return Snapshot{}, ErrInvalidConfig
	}
	if err := validateRequestIdentity(request); err != nil {
		return Snapshot{}, err
	}
	if service.planningStore != nil {
		return service.planWithFinalization(ctx, request, 0)
	}
	if err := validateRequest(request); err != nil {
		return Snapshot{}, err
	}
	proposal, err := service.agent.Propose(ctx, AgentRequest{Request: cloneRequest(request)})
	if err != nil {
		return Snapshot{}, fmt.Errorf("planner agent: %w", err)
	}
	return service.buildSnapshot(request, proposal)
}

// buildSnapshot 是工具预检、整包 Proposal 和 Release 共用的确定性合同出口。
// 输入已经完成资产读取的 Proposal；输出带摘要的 Snapshot，但本方法不产生持久副作用。
func (service *Service) buildSnapshot(request Request, proposal Proposal) (Snapshot, error) {
	authorizedAssets, err := normalizeAndValidateAuthorizedAssets(proposal)
	if err != nil {
		return Snapshot{}, err
	}
	worknodes, err := normalizeAndValidateProposal(proposal, request.Policy, authorizedAssets)
	if err != nil {
		return Snapshot{}, err
	}
	snapshot := Snapshot{
		SchemaVersion: SchemaVersion, ID: "generated:" + request.TaskID + ":r" + fmt.Sprint(request.Revision), TaskID: request.TaskID, WorkspaceID: request.WorkspaceID, Revision: request.Revision,
		Source: proposal.Source, Explanation: strings.TrimSpace(proposal.Explanation), Confidence: proposal.Confidence, Risk: proposal.Risk, WorkNodes: worknodes, Policy: proposal.Policy, AuthorizedAssets: authorizedAssets, Planning: ClonePlanningRecord(proposal.Planning), ExecutionCapabilities: request.Policy.ExecutionCapabilities.Clone(),
		ApprovalRequired: proposal.Confidence < service.minimumConfidence || proposal.Risk == RiskHigh || proposal.Risk == RiskCritical,
	}
	digest, err := snapshotDigest(snapshot)
	if err != nil {
		return Snapshot{}, err
	}
	snapshot.SHA256 = digest
	return snapshot, nil
}

// VerifySnapshotDigest lets TaskSpec persistence and a later Runner prove that
// they received the exact canonical Snapshot frozen by Preflight.
func VerifySnapshotDigest(snapshot Snapshot) error {
	if snapshot.SchemaVersion != SchemaVersion || snapshot.ID != "generated:"+snapshot.TaskID+":r"+fmt.Sprint(snapshot.Revision) || !validDigest(snapshot.SHA256) {
		return ErrInvalidProposal
	}
	want := snapshot.SHA256
	snapshot.SHA256 = ""
	got, err := snapshotDigest(snapshot)
	if err != nil {
		return err
	}
	if got != want {
		return fmt.Errorf("%w: snapshot digest mismatch", ErrInvalidProposal)
	}
	return nil
}

func snapshotDigest(snapshot Snapshot) (string, error) {
	snapshot.SHA256 = ""
	encoded, err := json.Marshal(snapshot)
	if err != nil {
		return "", fmt.Errorf("encode canonical flow snapshot: %w", err)
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:]), nil
}

func validateRequestIdentity(request Request) error {
	if !strings.HasPrefix(request.TaskID, "task-") || strings.TrimSpace(request.WorkspaceID) == "" || strings.TrimSpace(request.Intent) == "" || request.Revision == 0 || len(request.Policy.Models) == 0 {
		return ErrInvalidRequest
	}
	return nil
}

func validateRequest(request Request) error {
	if err := validateRequestIdentity(request); err != nil {
		return err
	}
	if capabilities := request.Policy.ExecutionCapabilities; capabilities != nil {
		if err := capabilities.ValidateForPlanning(time.Now()); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidRequest, err)
		}
		if !contains(request.Policy.Models, capabilities.Profile.ID) {
			return fmt.Errorf("%w: execution model is outside policy", ErrInvalidRequest)
		}
	}
	return nil
}

// normalizeAndValidateProposal 在同一次检查中收集独立缺陷，避免修复首个错误后，
// 原本已存在的第二个错误被收敛判定误认成新增回归。身份歧义的图检查延后，失败不返回部分节点。
func normalizeAndValidateProposal(proposal Proposal, policy CapabilityPolicy, authorizedAssets []PlanningAssetReference) ([]flowspec.WorkNode, error) {
	var failures []error
	for _, field := range []struct {
		path    string
		invalid bool
	}{
		{"/explanation", strings.TrimSpace(proposal.Explanation) == ""},
		{"/confidence", proposal.Confidence < 0 || proposal.Confidence > 1},
		{"/risk", !validRisk(proposal.Risk)},
		{"/worknodes", len(proposal.WorkNodes) == 0},
	} {
		if field.invalid {
			failures = append(failures, candidateError("proposal.required_fields", "", field.path, ErrInvalidProposal))
		}
	}
	if err := validateSource(proposal.Source); err != nil {
		failures = append(failures, candidateError("proposal.source", "", "/source", err))
	}
	allowedModels, allowedSkills, allowedMCP := stringSet(policy.Models), stringSet(policy.Skills), stringSet(policy.MCP)
	worknodes := make([]flowspec.WorkNode, len(proposal.WorkNodes))
	byID := make(map[string]flowspec.WorkNode, len(proposal.WorkNodes))
	ambiguousIDs := false
	for index, worknode := range proposal.WorkNodes {
		worknode = normalizeStage(worknode)
		for _, field := range []struct {
			path    string
			invalid bool
		}{
			{"/worknodes/id", !identifierPattern.MatchString(worknode.ID)},
			{"/worknodes/title", worknode.Title == ""},
			{"/worknodes/model", worknode.Model == "" || worknode.Employee != nil},
			{"/worknodes/outputs", len(worknode.Outputs) == 0},
		} {
			if field.invalid {
				failures = append(failures, candidateError("node.required_fields", worknode.ID, field.path, fmt.Errorf("%w: invalid worknode %q", ErrInvalidProposal, worknode.ID)))
			}
		}
		if _, exists := byID[worknode.ID]; exists {
			ambiguousIDs = true
			failures = append(failures, candidateError("node.duplicate_id", worknode.ID, "/worknodes/id", fmt.Errorf("%w: duplicate worknode %q", ErrInvalidProposal, worknode.ID)))
		}
		switch worknode.Kind {
		case flowspec.WorkNodeGenerated:
			if worknode.Template != nil || worknode.Prompt == "" {
				failures = append(failures, candidateError("node.generated_contract", worknode.ID, "/worknodes/prompt", fmt.Errorf("%w: generated worknode %q requires a prompt and no template", ErrInvalidProposal, worknode.ID)))
			}
		case flowspec.WorkNodeTemplate:
			if worknode.Template == nil || !identifierPattern.MatchString(worknode.Template.Name) || !versioned.ValidSemVer(worknode.Template.Version) || !validDigest(worknode.Template.Digest) {
				failures = append(failures, candidateError("node.template_reference", worknode.ID, "/worknodes/template", fmt.Errorf("%w: template worknode %q requires an exact release", ErrInvalidProposal, worknode.ID)))
			}
		default:
			failures = append(failures, candidateError("node.kind", worknode.ID, "/worknodes/kind", fmt.Errorf("%w: unknown worknode kind %q", ErrInvalidProposal, worknode.Kind)))
		}
		if !allowedModels[worknode.Model] {
			failures = append(failures, candidateError("node.model", worknode.ID, "/worknodes/model", fmt.Errorf("%w: model %q", ErrPolicyViolation, worknode.Model)))
		}
		if policy.ExecutionCapabilities != nil {
			if err := bindAndValidateExecutionCapabilities(&worknode, policy.ExecutionCapabilities); err != nil {
				for _, diagnostic := range candidateDiagnostics(err) {
					failures = append(failures, candidateError(diagnostic.RuleID, diagnostic.NodeKey, diagnostic.FieldPath, fmt.Errorf("%w: %s", ErrPolicyViolation, diagnostic.Message)))
				}
			}
		}
		for _, skill := range worknode.Skills {
			if !allowedSkills[skill] && !authorizedCapabilityValue(PlanningAssetSkill, skill, authorizedAssets) {
				failures = append(failures, candidateError("node.skill", worknode.ID, diagnosticItemPath("/worknodes/skills", skill), fmt.Errorf("%w: skill %q", ErrPolicyViolation, skill)))
			}
		}
		for _, server := range worknode.MCP {
			if !allowedMCP[server] && !authorizedCapabilityValue(PlanningAssetMCP, server, authorizedAssets) {
				failures = append(failures, candidateError("node.mcp", worknode.ID, diagnosticItemPath("/worknodes/mcp", server), fmt.Errorf("%w: MCP %q", ErrPolicyViolation, server)))
			}
		}
		if !validEmployeeMCPToolPolicies(proposal.Source.Kind, worknode) {
			failures = append(failures, candidateError("node.employee_mcp_tool_policies", worknode.ID, "/worknodes/employeeMcpToolPolicies", ErrInvalidProposal))
		}
		if err := flowspec.ValidateMCPAllowedTools(worknode.MCP, worknode.MCPAllowedTools); err != nil {
			failures = append(failures, candidateError("node.mcp_allowed_tools", worknode.ID, "/worknodes/mcpAllowedTools", fmt.Errorf("%w: %s", ErrInvalidProposal, err.Error())))
		}
		for _, col := range []struct {
			path   string
			values []string
		}{
			{"/worknodes/dependsOn", worknode.DependsOn}, {"/worknodes/inputs", worknode.Inputs}, {"/worknodes/outputs", worknode.Outputs}, {"/worknodes/skills", worknode.Skills}, {"/worknodes/mcp", worknode.MCP},
		} {
			if hasDuplicates(col.values) {
				failures = append(failures, candidateError("node.duplicate_value", worknode.ID, col.path, fmt.Errorf("%w: duplicate worknode collection value in %q", ErrInvalidProposal, worknode.ID)))
			}
		}
		for _, output := range worknode.Outputs {
			if !portPattern.MatchString(output) {
				failures = append(failures, candidateError("node.output", worknode.ID, diagnosticItemPath("/worknodes/outputs", output), fmt.Errorf("%w: invalid output %q", ErrInvalidProposal, output)))
			}
		}
		failures = append(failures, proposalOutputDiagnostics(worknode)...)
		if _, err := worknode.AttemptBudget.ParseTimeout(); err != nil {
			failures = append(failures, candidateError("node.attempt_timeout", worknode.ID, "/worknodes/attemptBudget/timeout", fmt.Errorf("%w: worknode %q attempt timeout: %v", ErrInvalidProposal, worknode.ID, err)))
		}
		worknodes[index], byID[worknode.ID] = worknode, worknode
	}
	// 同名节点无法确定输入究竟引用谁；其余局部字段仍已检查，不让任意 map 覆盖决定图结论。
	if !ambiguousIDs {
		failures = append(failures, proposalGraphDiagnostics(worknodes, byID)...)
		if hasCycle(worknodes) {
			failures = append(failures, candidateError("graph.cycle", "", "/worknodes/dependsOn", fmt.Errorf("%w: worknode graph contains a cycle", ErrInvalidProposal)))
		}
		if err := validateCodePromotionOrder(worknodes); err != nil {
			failures = append(failures, candidateError("graph.code_promotion", "", "/worknodes/promoteChanges", fmt.Errorf("%w: %v", ErrInvalidProposal, err)))
		}
	}
	if err := errors.Join(failures...); err != nil {
		return nil, err
	}
	sort.Slice(worknodes, func(i, j int) bool { return worknodes[i].ID < worknodes[j].ID })
	return worknodes, nil
}

func diagnosticItemPath(path, value string) string {
	return path + "/" + strings.ReplaceAll(strings.ReplaceAll(value, "~", "~0"), "/", "~1")
}

// proposalOutputDiagnostics 逐合同复用原校验，并单独检查审批，避免 map 遍历顺序掩盖其他端口缺陷。
func proposalOutputDiagnostics(node flowspec.WorkNode) []error {
	var failures []error
	names := make([]string, 0, len(node.OutputContracts))
	for name := range node.OutputContracts {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		probe := node
		probe.OutputContracts = map[string]flowspec.ArtifactContract{name: node.OutputContracts[name]}
		probe.CompletionApproval = nil
		if err := validateOutputContracts(probe); err != nil {
			failures = append(failures, candidateError("node.output_contract", node.ID, diagnosticItemPath("/worknodes/outputContracts", name), fmt.Errorf("%w: worknode %q: %v", ErrInvalidProposal, node.ID, err)))
		}
	}
	probe := node
	probe.OutputContracts = nil
	if err := validateOutputContracts(probe); err != nil {
		failures = append(failures, candidateError("node.completion_approval", node.ID, "/worknodes/completionApproval", fmt.Errorf("%w: worknode %q: %v", ErrInvalidProposal, node.ID, err)))
	}
	return failures
}

func proposalGraphDiagnostics(nodes []flowspec.WorkNode, byID map[string]flowspec.WorkNode) []error {
	var failures []error
	dependencies := make(map[string][]string, len(nodes))
	producers := map[string]string{}
	for _, node := range nodes {
		dependencies[node.ID] = node.DependsOn
		for _, output := range node.Outputs {
			producers[node.ID+"."+output] = node.ID
		}
	}
	for _, node := range nodes {
		for _, dependency := range node.DependsOn {
			if dependency == node.ID {
				failures = append(failures, candidateError("graph.cycle", node.ID, "/worknodes/dependsOn", fmt.Errorf("%w: cycle at worknode %q", ErrInvalidProposal, node.ID)))
			}
			if _, exists := byID[dependency]; !exists {
				failures = append(failures, candidateError("graph.missing_dependency", node.ID, diagnosticItemPath("/worknodes/dependsOn", dependency), fmt.Errorf("%w: worknode %q depends on unknown worknode %q", ErrInvalidProposal, node.ID, dependency)))
			}
		}
		for _, input := range node.Inputs {
			if err := executionmanifest.ValidateArtifactInput(dependencies, producers, node.ID, input); err != nil {
				failures = append(failures, candidateError("graph.input", node.ID, diagnosticItemPath("/worknodes/inputs", input), fmt.Errorf("%w: invalid input %q for worknode %q: %v", ErrInvalidProposal, input, node.ID, err)))
			}
		}
	}
	return failures
}

func authorizedCapabilityValue(kind PlanningAssetKind, value string, assets []PlanningAssetReference) bool {
	value = strings.TrimSpace(value)
	name, version, exact := strings.Cut(value, "@")
	matched := 0
	for _, asset := range assets {
		if asset.Kind != kind || asset.Name != name {
			continue
		}
		if exact {
			if asset.Version == version {
				return true
			}
			continue
		}
		matched++
	}
	return !exact && matched == 1
}

func validateSource(source Source) error {
	switch source.Kind {
	case SourceGenerated:
		if source.FlowID == "" && source.Version == "" && source.Digest == "" {
			return nil
		}
		if validFlowReference(source) {
			return nil
		}
	case SourceRelease:
		if validFlowReference(source) {
			return nil
		}
	}
	return fmt.Errorf("%w: invalid proposal source", ErrInvalidProposal)
}

func validFlowReference(source Source) bool {
	return identifierPattern.MatchString(source.FlowID) && versioned.ValidSemVer(source.Version) && validDigest(source.Digest)
}

func cloneOutputContracts(contracts map[string]flowspec.ArtifactContract) map[string]flowspec.ArtifactContract {
	if len(contracts) == 0 {
		return nil
	}
	result := make(map[string]flowspec.ArtifactContract, len(contracts))
	for name, contract := range contracts {
		contract.MediaType = strings.TrimSpace(contract.MediaType)
		contract.SchemaRef = strings.TrimSpace(contract.SchemaRef)
		contract.SchemaDigest = strings.TrimSpace(contract.SchemaDigest)
		contract.GateKind = strings.TrimSpace(contract.GateKind)
		result[strings.TrimSpace(name)] = contract
	}
	return result
}

func validateOutputContracts(worknode flowspec.WorkNode) error {
	for output, contract := range worknode.OutputContracts {
		if !contains(worknode.Outputs, output) {
			return fmt.Errorf("output contract %q is not declared", output)
		}
		if contract.MediaType == "" || contract.SchemaRef == "" || contract.SchemaDigest == "" || contract.GateKind == "" {
			return fmt.Errorf("output contract %q is incomplete", output)
		}
	}
	if approval := worknode.CompletionApproval; approval != nil {
		if !contains(worknode.Outputs, approval.Artifact) || approval.Timeout == "" || approval.OnTimeout != "fail-task" || approval.EnabledWhenInput != "" && !portPattern.MatchString(approval.EnabledWhenInput) {
			return fmt.Errorf("completion approval is invalid")
		}
	}
	return nil
}

func normalizeStrings(values []string) []string {
	result := make([]string, len(values))
	for index, value := range values {
		result[index] = strings.TrimSpace(value)
	}
	sort.Strings(result)
	return result
}

func cloneRequest(request Request) Request {
	request.Policy.Models = append([]string(nil), request.Policy.Models...)
	request.Policy.Skills = append([]string(nil), request.Policy.Skills...)
	request.Policy.MCP = append([]string(nil), request.Policy.MCP...)
	request.Policy.ExecutionCapabilities = request.Policy.ExecutionCapabilities.Clone()
	return request
}

func stringSet(values []string) map[string]bool {
	result := make(map[string]bool, len(values))
	for _, value := range values {
		result[strings.TrimSpace(value)] = true
	}
	return result
}

func hasDuplicates(values []string) bool {
	return len(stringSet(values)) != len(values)
}

func contains(values []string, wanted string) bool {
	return slices.Contains(values, wanted)
}

func validDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func validRisk(value RiskLevel) bool {
	return value == RiskLow || value == RiskMedium || value == RiskHigh || value == RiskCritical
}

func hasCycle(worknodes []flowspec.WorkNode) bool {
	graph := make(map[string][]string, len(worknodes))
	for _, worknode := range worknodes {
		graph[worknode.ID] = worknode.DependsOn
	}
	visiting, visited := map[string]bool{}, map[string]bool{}
	var visit func(string) bool
	visit = func(id string) bool {
		if visiting[id] {
			return true
		}
		if visited[id] {
			return false
		}
		visiting[id] = true
		for _, dependency := range graph[id] {
			if visit(dependency) {
				return true
			}
		}
		visiting[id], visited[id] = false, true
		return false
	}
	for id := range graph {
		if visit(id) {
			return true
		}
	}
	return false
}
