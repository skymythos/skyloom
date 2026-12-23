// Package flowdesign applies governed, revision-fenced edits to workspace Flow
// drafts and extracts reusable inline WorkNodes without mutating the source Flow.
package flowdesign

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/google/uuid"
)

var (
	ErrInvalid             = errors.New("invalid flow design request")
	ErrNotFound            = errors.New("flow design target not found")
	ErrRevisionConflict    = errors.New("flow design revision conflict")
	ErrIdempotencyConflict = errors.New("flow design idempotency conflict")
	ErrApprovalRequired    = errors.New("flow design high-risk confirmation required")
	ErrTargetExists        = errors.New("extracted WorkNode already exists")
)

type ActorKind string

const (
	ActorHuman    ActorKind = "human"
	ActorAgentBot ActorKind = "agent_bot"
)

type Actor struct {
	ID   string
	Kind ActorKind
}

type Risk string

const (
	RiskLow  Risk = "low"
	RiskHigh Risk = "high"
)

type Operation struct {
	Op          string             `json:"op"`
	Title       *string            `json:"title,omitempty"`
	Description *string            `json:"description,omitempty"`
	NodeID      string             `json:"nodeId,omitempty"`
	DependsOn   []string           `json:"dependsOn,omitempty"`
	WorkNode    *flowspec.WorkNode `json:"worknode,omitempty"`
}

type ApplyChangesRequest struct {
	WorkspaceID     string      `json:"workspaceId"`
	Name            string      `json:"name"`
	BaseRevision    uint64      `json:"baseRevision"`
	IdempotencyKey  string      `json:"idempotencyKey"`
	ConfirmHighRisk bool        `json:"confirmHighRisk,omitempty"`
	Operations      []Operation `json:"operations"`
}

type ApplyChangesResult struct {
	ChangeSetID       string                  `json:"changeSetId"`
	WorkspaceID       string                  `json:"workspaceId"`
	FlowName          string                  `json:"flowName"`
	PreviousRevision  uint64                  `json:"previousRevision"`
	Revision          uint64                  `json:"revision"`
	Source            ActorKind               `json:"source"`
	ActorID           string                  `json:"actorId"`
	Risk              Risk                    `json:"risk"`
	AppliedOperations int                     `json:"appliedOperations"`
	AuditSummary      string                  `json:"auditSummary"`
	Definition        flowregistry.Definition `json:"definition"`
	Replayed          bool                    `json:"replayed"`
}

type WorkNodeOperation struct {
	Op           string    `json:"op"`
	Title        *string   `json:"title,omitempty"`
	Prompt       *string   `json:"prompt,omitempty"`
	Model        *string   `json:"model,omitempty"`
	Skills       *[]string `json:"skills,omitempty"`
	MCP          *[]string `json:"mcp,omitempty"`
	AgentRuntime *string   `json:"agentRuntime,omitempty"`
}

type ApplyWorkNodeChangesRequest struct {
	WorkspaceID     string              `json:"workspaceId"`
	Name            string              `json:"name"`
	BaseRevision    uint64              `json:"baseRevision"`
	IdempotencyKey  string              `json:"idempotencyKey"`
	ConfirmHighRisk bool                `json:"confirmHighRisk,omitempty"`
	Operations      []WorkNodeOperation `json:"operations"`
}

type ApplyWorkNodeChangesResult struct {
	ChangeSetID       string                   `json:"changeSetId"`
	WorkspaceID       string                   `json:"workspaceId"`
	WorkNodeName      string                   `json:"worknodeName"`
	PreviousRevision  uint64                   `json:"previousRevision"`
	Revision          uint64                   `json:"revision"`
	Source            ActorKind                `json:"source"`
	ActorID           string                   `json:"actorId"`
	Risk              Risk                     `json:"risk"`
	AppliedOperations int                      `json:"appliedOperations"`
	AuditSummary      string                   `json:"auditSummary"`
	Definition        stageregistry.Definition `json:"definition"`
	Replayed          bool                     `json:"replayed"`
}

type ExtractRequest struct {
	WorkspaceID    string `json:"workspaceId"`
	FlowName       string `json:"flowName"`
	BaseRevision   uint64 `json:"baseRevision"`
	NodeID         string `json:"nodeId"`
	WorkNodeName   string `json:"worknodeName"`
	IdempotencyKey string `json:"idempotencyKey"`
}

type Provenance struct {
	FlowName     string `json:"flowName"`
	FlowRevision uint64 `json:"flowRevision"`
	NodeID       string `json:"nodeId"`
	Digest       string `json:"digest"`
}

type ExtractResult struct {
	ExtractionID string                   `json:"extractionId"`
	WorkspaceID  string                   `json:"workspaceId"`
	WorkNodeName string                   `json:"worknodeName"`
	Source       ActorKind                `json:"source"`
	ActorID      string                   `json:"actorId"`
	Provenance   Provenance               `json:"provenance"`
	Definition   stageregistry.Definition `json:"definition"`
	AuditSummary string                   `json:"auditSummary"`
	Replayed     bool                     `json:"replayed"`
}

type replayEntry struct {
	digest        string
	apply         *ApplyChangesResult
	applyWorkNode *ApplyWorkNodeChangesResult
	extract       *ExtractResult
}

// MutationService is the narrow, trusted mutation boundary for a Flow Design
// Session. It is intentionally distinct from workspaceagent's query and
// proposal runtime ports: design mutations are committed by the Control Plane
// after a trusted caller has established the actor and revision fence.
//
// The Workspace Agent Worker does not receive this interface. Wiring a future
// Design Session requires an explicit application-layer adapter rather than
// adding a command capability to the query-only runtime loop.
type MutationService interface {
	ApplyChanges(context.Context, Actor, ApplyChangesRequest) (ApplyChangesResult, error)
	ApplyWorkNodeChanges(context.Context, Actor, ApplyWorkNodeChangesRequest) (ApplyWorkNodeChangesResult, error)
	ExtractWorkNode(context.Context, Actor, ExtractRequest) (ExtractResult, error)
}

func (s *Service) ApplyWorkNodeChanges(ctx context.Context, actor Actor, request ApplyWorkNodeChangesRequest) (ApplyWorkNodeChangesResult, error) {
	if !validActor(actor) || !validKey(request.IdempotencyKey) || strings.TrimSpace(request.WorkspaceID) == "" || strings.TrimSpace(request.Name) == "" || len(request.Operations) == 0 || s == nil || s.worknodes == nil {
		return ApplyWorkNodeChangesResult{}, ErrInvalid
	}
	ctx = actorContext(ctx, actor, request.WorkspaceID)
	digest, err := requestDigest(request)
	if err != nil {
		return ApplyWorkNodeChangesResult{}, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := replayKey("apply-worknode", actor, request.WorkspaceID, request.IdempotencyKey)
	if replay, exists := s.replays[key]; exists {
		if replay.digest != digest || replay.applyWorkNode == nil {
			return ApplyWorkNodeChangesResult{}, ErrIdempotencyConflict
		}
		result := *replay.applyWorkNode
		result.Replayed = true
		return result, nil
	}
	definitions, err := s.worknodes.List(ctx, request.WorkspaceID)
	if err != nil {
		return ApplyWorkNodeChangesResult{}, err
	}
	var definition *stageregistry.Definition
	for index := range definitions {
		if definitions[index].Name == request.Name && (definitions[index].WorkspaceID == request.WorkspaceID || definitions[index].WorkspaceID == "") {
			definition = &definitions[index]
			break
		}
	}
	if definition == nil || definition.Draft == nil {
		return ApplyWorkNodeChangesResult{}, ErrNotFound
	}
	if definition.Draft.Revision != request.BaseRevision {
		return ApplyWorkNodeChangesResult{}, ErrRevisionConflict
	}
	risk, err := ClassifyWorkNodeChanges(request.Operations)
	if err != nil {
		return ApplyWorkNodeChangesResult{}, err
	}
	if risk == RiskHigh && !request.ConfirmHighRisk {
		return ApplyWorkNodeChangesResult{}, ErrApprovalRequired
	}
	spec := definition.Draft.Spec
	for _, operation := range request.Operations {
		applyWorkNodeOperation(&spec, operation)
	}
	updated, err := s.worknodes.SaveDraft(ctx, stageregistry.SaveDraftRequest{SaveCurrent: true, WorkspaceID: request.WorkspaceID, Name: request.Name, ExpectedRevision: request.BaseRevision, BaseVersion: definition.Draft.BaseVersion, SuggestedVersion: definition.Draft.SuggestedVersion, Spec: spec})
	if errors.Is(err, stageregistry.ErrRevisionConflict) {
		return ApplyWorkNodeChangesResult{}, ErrRevisionConflict
	}
	if errors.Is(err, stageregistry.ErrInvalid) {
		return ApplyWorkNodeChangesResult{}, ErrInvalid
	}
	if err != nil {
		return ApplyWorkNodeChangesResult{}, err
	}
	result := ApplyWorkNodeChangesResult{ChangeSetID: uuid.NewString(), WorkspaceID: request.WorkspaceID, WorkNodeName: request.Name, PreviousRevision: request.BaseRevision, Revision: updated.Draft.Revision, Source: actor.Kind, ActorID: actor.ID, Risk: risk, AppliedOperations: len(request.Operations), AuditSummary: fmt.Sprintf("%s applied %d WorkNode design operation(s) to %s at revision %d", actor.ID, len(request.Operations), request.Name, updated.Draft.Revision), Definition: updated}
	s.replays[key] = replayEntry{digest: digest, applyWorkNode: &result}
	return result, nil
}

// Service is the only mutation seam used by HTTP and AgentBot adapters. The
// caller supplies an authenticated Actor; browser payloads never choose it.
type Service struct {
	mu        sync.Mutex
	flows     flowregistry.Service
	worknodes stageregistry.Service
	replays   map[string]replayEntry
}

func New(flows flowregistry.Service, worknodes stageregistry.Service) *Service {
	return &Service{flows: flows, worknodes: worknodes, replays: map[string]replayEntry{}}
}

func (s *Service) ApplyChanges(ctx context.Context, actor Actor, request ApplyChangesRequest) (ApplyChangesResult, error) {
	if !validActor(actor) || !validKey(request.IdempotencyKey) || strings.TrimSpace(request.WorkspaceID) == "" || strings.TrimSpace(request.Name) == "" || len(request.Operations) == 0 || s == nil || s.flows == nil {
		return ApplyChangesResult{}, ErrInvalid
	}
	ctx = actorContext(ctx, actor, request.WorkspaceID)
	digest, err := requestDigest(request)
	if err != nil {
		return ApplyChangesResult{}, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := replayKey("apply", actor, request.WorkspaceID, request.IdempotencyKey)
	if replay, exists := s.replays[key]; exists {
		if replay.digest != digest || replay.apply == nil {
			return ApplyChangesResult{}, ErrIdempotencyConflict
		}
		result := *replay.apply
		result.Replayed = true
		return result, nil
	}
	definition, err := s.flows.Get(ctx, request.WorkspaceID, request.Name)
	if errors.Is(err, flowregistry.ErrNotFound) || definition.Draft == nil {
		return ApplyChangesResult{}, ErrNotFound
	}
	if err != nil {
		return ApplyChangesResult{}, err
	}
	if definition.Draft.Revision != request.BaseRevision {
		return ApplyChangesResult{}, ErrRevisionConflict
	}
	risk, err := ClassifyChanges(request.Operations)
	if err != nil {
		return ApplyChangesResult{}, err
	}
	if risk == RiskHigh && !request.ConfirmHighRisk {
		return ApplyChangesResult{}, ErrApprovalRequired
	}
	spec := flowregistry.NormalizeSpec(definition.Draft.Spec)
	for _, operation := range request.Operations {
		if err := applyOperation(&spec, operation); err != nil {
			return ApplyChangesResult{}, err
		}
	}
	updated, err := s.flows.SaveDraft(ctx, flowregistry.SaveDraftRequest{SaveCurrent: true, WorkspaceID: request.WorkspaceID, Name: request.Name, ExpectedRevision: request.BaseRevision, BaseVersion: definition.Draft.BaseVersion, SuggestedVersion: definition.Draft.SuggestedVersion, Spec: spec})
	if errors.Is(err, flowregistry.ErrRevisionConflict) {
		return ApplyChangesResult{}, ErrRevisionConflict
	}
	if errors.Is(err, flowregistry.ErrInvalid) {
		return ApplyChangesResult{}, ErrInvalid
	}
	if err != nil {
		return ApplyChangesResult{}, err
	}
	result := ApplyChangesResult{ChangeSetID: uuid.NewString(), WorkspaceID: request.WorkspaceID, FlowName: request.Name, PreviousRevision: request.BaseRevision, Revision: updated.Draft.Revision, Source: actor.Kind, ActorID: actor.ID, Risk: risk, AppliedOperations: len(request.Operations), AuditSummary: fmt.Sprintf("%s applied %d Flow design operation(s) to %s at revision %d", actor.ID, len(request.Operations), request.Name, updated.Draft.Revision), Definition: updated}
	s.replays[key] = replayEntry{digest: digest, apply: &result}
	return result, nil
}

func (s *Service) ExtractWorkNode(ctx context.Context, actor Actor, request ExtractRequest) (ExtractResult, error) {
	if !validActor(actor) || !validKey(request.IdempotencyKey) || strings.TrimSpace(request.WorkspaceID) == "" || strings.TrimSpace(request.FlowName) == "" || strings.TrimSpace(request.NodeID) == "" || strings.TrimSpace(request.WorkNodeName) == "" || s == nil || s.flows == nil || s.worknodes == nil {
		return ExtractResult{}, ErrInvalid
	}
	ctx = actorContext(ctx, actor, request.WorkspaceID)
	digest, err := requestDigest(request)
	if err != nil {
		return ExtractResult{}, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := replayKey("extract", actor, request.WorkspaceID, request.IdempotencyKey)
	if replay, exists := s.replays[key]; exists {
		if replay.digest != digest || replay.extract == nil {
			return ExtractResult{}, ErrIdempotencyConflict
		}
		result := *replay.extract
		result.Replayed = true
		return result, nil
	}
	definition, err := s.flows.Get(ctx, request.WorkspaceID, request.FlowName)
	if errors.Is(err, flowregistry.ErrNotFound) || definition.Draft == nil {
		return ExtractResult{}, ErrNotFound
	}
	if err != nil {
		return ExtractResult{}, err
	}
	if definition.Draft.Revision != request.BaseRevision {
		return ExtractResult{}, ErrRevisionConflict
	}
	var node *flowspec.WorkNode
	for index := range definition.Draft.Spec.WorkNodes {
		if definition.Draft.Spec.WorkNodes[index].ID == request.NodeID {
			candidate := definition.Draft.Spec.WorkNodes[index]
			node = &candidate
			break
		}
	}
	if node == nil {
		return ExtractResult{}, ErrNotFound
	}
	if node.Kind != flowspec.WorkNodeGenerated || node.Template != nil {
		return ExtractResult{}, ErrInvalid
	}
	definitions, err := s.worknodes.List(ctx, request.WorkspaceID)
	if err != nil {
		return ExtractResult{}, err
	}
	for _, existing := range definitions {
		if existing.Name == request.WorkNodeName && (existing.WorkspaceID == request.WorkspaceID || existing.WorkspaceID == "") {
			return ExtractResult{}, ErrTargetExists
		}
	}
	canonical, err := json.Marshal(node)
	if err != nil {
		return ExtractResult{}, ErrInvalid
	}
	sum := sha256.Sum256(canonical)
	provenance := Provenance{FlowName: request.FlowName, FlowRevision: request.BaseRevision, NodeID: request.NodeID, Digest: hex.EncodeToString(sum[:])}
	workNodeSpec := extractedSpec(*node, provenance)
	created, err := s.worknodes.SaveDraft(ctx, stageregistry.SaveDraftRequest{SaveCurrent: true, WorkspaceID: request.WorkspaceID, Name: request.WorkNodeName, ExpectedRevision: 0, Spec: workNodeSpec})
	if errors.Is(err, stageregistry.ErrRevisionConflict) {
		return ExtractResult{}, ErrTargetExists
	}
	if errors.Is(err, stageregistry.ErrInvalid) {
		return ExtractResult{}, ErrInvalid
	}
	if err != nil {
		return ExtractResult{}, err
	}
	result := ExtractResult{ExtractionID: uuid.NewString(), WorkspaceID: request.WorkspaceID, WorkNodeName: request.WorkNodeName, Source: actor.Kind, ActorID: actor.ID, Provenance: provenance, Definition: created, AuditSummary: fmt.Sprintf("%s extracted %s/%s at Flow revision %d into WorkNode %s", actor.ID, request.FlowName, request.NodeID, request.BaseRevision, request.WorkNodeName)}
	s.replays[key] = replayEntry{digest: digest, extract: &result}
	return result, nil
}

// ClassifyChanges 校验 Flow 变更集并计算确认风险；不读取或修改草稿。
func ClassifyChanges(operations []Operation) (Risk, error) {
	risk := RiskLow
	for _, operation := range operations {
		switch operation.Op {
		case "flow.setMetadata":
			if operation.Title == nil && operation.Description == nil || operation.WorkNode != nil || operation.NodeID != "" || operation.DependsOn != nil {
				return "", ErrInvalid
			}
		case "worknode.addInline":
			if !validInline(operation.WorkNode) || operation.NodeID != "" || operation.Title != nil || operation.Description != nil || operation.DependsOn != nil {
				return "", ErrInvalid
			}
			if sensitive(*operation.WorkNode) {
				risk = RiskHigh
			}
		case "worknode.replaceInline":
			if !validInline(operation.WorkNode) || strings.TrimSpace(operation.NodeID) == "" || operation.Title != nil || operation.Description != nil || operation.DependsOn != nil {
				return "", ErrInvalid
			}
			risk = RiskHigh
		case "worknode.setDependencies":
			if strings.TrimSpace(operation.NodeID) == "" || operation.DependsOn == nil || operation.WorkNode != nil || operation.Title != nil || operation.Description != nil {
				return "", ErrInvalid
			}
			risk = RiskHigh
		case "worknode.remove":
			if strings.TrimSpace(operation.NodeID) == "" || operation.WorkNode != nil || operation.Title != nil || operation.Description != nil || operation.DependsOn != nil {
				return "", ErrInvalid
			}
			risk = RiskHigh
		default:
			return "", ErrInvalid
		}
	}
	return risk, nil
}

// ClassifyWorkNodeChanges 校验 WorkNode 变更集；运行配置变更返回高风险，非法操作返回 ErrInvalid。
func ClassifyWorkNodeChanges(operations []WorkNodeOperation) (Risk, error) {
	risk := RiskLow
	for _, operation := range operations {
		switch operation.Op {
		case "worknode.setInstructions":
			if operation.Title == nil && operation.Prompt == nil || operation.Model != nil || operation.Skills != nil || operation.MCP != nil || operation.AgentRuntime != nil {
				return "", ErrInvalid
			}
		case "worknode.setRuntime":
			if operation.Model == nil && operation.Skills == nil && operation.MCP == nil && operation.AgentRuntime == nil || operation.Title != nil || operation.Prompt != nil {
				return "", ErrInvalid
			}
			risk = RiskHigh
		default:
			return "", ErrInvalid
		}
	}
	return risk, nil
}

func applyWorkNodeOperation(spec *stageregistry.Spec, operation WorkNodeOperation) {
	if operation.Title != nil {
		spec.Title = *operation.Title
	}
	if operation.Prompt != nil {
		spec.Prompt = *operation.Prompt
	}
	if operation.Model != nil {
		spec.Model = *operation.Model
	}
	if operation.Skills != nil {
		spec.Skills = append([]string(nil), (*operation.Skills)...)
	}
	if operation.MCP != nil {
		spec.MCP = append([]string(nil), (*operation.MCP)...)
	}
	if operation.AgentRuntime != nil {
		spec.AgentRuntime.Name = *operation.AgentRuntime
	}
}

func applyOperation(spec *flowregistry.Spec, operation Operation) error {
	switch operation.Op {
	case "flow.setMetadata":
		if operation.Title != nil {
			spec.Title = *operation.Title
		}
		if operation.Description != nil {
			spec.Description = *operation.Description
		}
	case "worknode.addInline":
		if indexOf(spec.WorkNodes, operation.WorkNode.ID) >= 0 {
			return ErrInvalid
		}
		spec.WorkNodes = append(spec.WorkNodes, *operation.WorkNode)
	case "worknode.replaceInline":
		index := indexOf(spec.WorkNodes, operation.NodeID)
		if index < 0 || spec.WorkNodes[index].Kind != flowspec.WorkNodeGenerated || spec.WorkNodes[index].Template != nil || operation.WorkNode.ID != operation.NodeID {
			return ErrInvalid
		}
		spec.WorkNodes[index] = *operation.WorkNode
	case "worknode.setDependencies":
		index := indexOf(spec.WorkNodes, operation.NodeID)
		if index < 0 {
			return ErrNotFound
		}
		spec.WorkNodes[index].DependsOn = append([]string(nil), operation.DependsOn...)
	case "worknode.remove":
		index := indexOf(spec.WorkNodes, operation.NodeID)
		if index < 0 {
			return ErrNotFound
		}
		spec.WorkNodes = append(spec.WorkNodes[:index], spec.WorkNodes[index+1:]...)
		for index := range spec.WorkNodes {
			filtered := spec.WorkNodes[index].DependsOn[:0]
			for _, dependency := range spec.WorkNodes[index].DependsOn {
				if dependency != operation.NodeID {
					filtered = append(filtered, dependency)
				}
			}
			spec.WorkNodes[index].DependsOn = filtered
		}
	}
	return nil
}

func extractedSpec(node flowspec.WorkNode, provenance Provenance) stageregistry.Spec {
	subagents := make([]stageregistry.SubagentSpec, 0, len(node.Subagents))
	for _, subagent := range node.Subagents {
		model := strings.TrimSpace(subagent.Model.InheritFrom)
		if model == "" || model == "worknode" {
			model = node.Model
		}
		subagents = append(subagents, stageregistry.SubagentSpec{Name: subagent.Name, Model: model, Prompt: subagent.Prompt})
	}
	unitGate := "flow-defined"
	for _, output := range node.Outputs {
		if gate := strings.TrimSpace(node.OutputContracts[output].GateKind); gate != "" {
			unitGate = gate
			break
		}
	}
	timeout := strings.TrimSpace(node.AttemptBudget.Timeout)
	return stageregistry.Spec{Employee: flowspec.CloneEmployee(node.Employee), Title: node.Title, Model: node.Model, Skills: append([]string(nil), node.Skills...), MCP: append([]string(nil), node.MCP...), AllowSubagents: len(subagents) > 0, Subagents: subagents, UnitGate: unitGate, Timeout: timeout, Prompt: node.Prompt, AgentRuntime: node.AgentRuntime, Hooks: node.Hooks, AttemptBudget: node.AttemptBudget, Interaction: node.Interaction, Environment: node.Environment, Caches: node.Caches, ExtractionSource: &stageregistry.ExtractionSource{FlowName: provenance.FlowName, FlowRevision: provenance.FlowRevision, NodeID: provenance.NodeID, Digest: provenance.Digest}}
}

func validActor(actor Actor) bool {
	return strings.TrimSpace(actor.ID) != "" && (actor.Kind == ActorHuman || actor.Kind == ActorAgentBot)
}

func validKey(value string) bool {
	value = strings.TrimSpace(value)
	return value != "" && len(value) <= 128 && !strings.ContainsAny(value, "\r\n")
}

func validInline(node *flowspec.WorkNode) bool {
	return node != nil && node.Kind == flowspec.WorkNodeGenerated && node.Template == nil
}

func sensitive(node flowspec.WorkNode) bool {
	return node.Employee != nil || len(node.Skills) > 0 || len(node.MCP) > 0 || len(node.OutputContracts) > 0 || node.CompletionApproval != nil
}

func indexOf(worknodes []flowspec.WorkNode, id string) int {
	for index := range worknodes {
		if worknodes[index].ID == id {
			return index
		}
	}
	return -1
}

func requestDigest(value any) (string, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

func replayKey(operation string, actor Actor, workspaceID, key string) string {
	return strings.Join([]string{operation, string(actor.Kind), actor.ID, workspaceID, key}, "\x00")
}

// AgentBotTools is the trusted internal write entry for a Design Session. It
// is deliberately not a QueryTool or ProposalTool and is not injected into the
// Workspace Agent Worker. A caller can reach it only through an explicit
// application-layer Design Session integration.
type AgentBotTools struct{ service MutationService }

// AgentBotMutationTools makes the deliberate, non-runtime integration seam
// explicit for an AgentBot Design Session.
type AgentBotMutationTools interface {
	ApplyChanges(context.Context, string, ApplyChangesRequest) (ApplyChangesResult, error)
	ApplyWorkNodeChanges(context.Context, string, ApplyWorkNodeChangesRequest) (ApplyWorkNodeChangesResult, error)
	ExtractWorkNode(context.Context, string, ExtractRequest) (ExtractResult, error)
}

var _ MutationService = (*Service)(nil)
var _ AgentBotMutationTools = (*AgentBotTools)(nil)

func NewAgentBotTools(service MutationService) *AgentBotTools {
	return &AgentBotTools{service: service}
}

func (tools *AgentBotTools) ApplyChanges(ctx context.Context, agentID string, request ApplyChangesRequest) (ApplyChangesResult, error) {
	if tools == nil || tools.service == nil {
		return ApplyChangesResult{}, ErrInvalid
	}
	request.ConfirmHighRisk = false
	return tools.service.ApplyChanges(ctx, Actor{ID: agentID, Kind: ActorAgentBot}, request)
}

func (tools *AgentBotTools) ApplyWorkNodeChanges(ctx context.Context, agentID string, request ApplyWorkNodeChangesRequest) (ApplyWorkNodeChangesResult, error) {
	if tools == nil || tools.service == nil {
		return ApplyWorkNodeChangesResult{}, ErrInvalid
	}
	request.ConfirmHighRisk = false
	return tools.service.ApplyWorkNodeChanges(ctx, Actor{ID: agentID, Kind: ActorAgentBot}, request)
}

func (tools *AgentBotTools) ExtractWorkNode(ctx context.Context, agentID string, request ExtractRequest) (ExtractResult, error) {
	if tools == nil || tools.service == nil {
		return ExtractResult{}, ErrInvalid
	}
	return tools.service.ExtractWorkNode(ctx, Actor{ID: agentID, Kind: ActorAgentBot}, request)
}

// actorContext 仅为已验证的内部 Actor 补审计身份；已有请求身份及权限保持不变。
func actorContext(ctx context.Context, actor Actor, workspaceID string) context.Context {
	if _, ok := identity.PrincipalFromContext(ctx); ok {
		return ctx
	}
	return identity.WithPrincipal(ctx, identity.Principal{SubjectID: actor.ID, Memberships: []identity.Membership{{WorkspaceID: workspaceID, Role: identity.WorkspaceMember}}})
}
