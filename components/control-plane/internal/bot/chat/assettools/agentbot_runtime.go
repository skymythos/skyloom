package assettools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	flowdesign "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/authoring"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/google/uuid"
)

const (
	flowSkillName      = "skymythos-flow-design"
	workNodeSkillName  = "skymythos-worknode-design"
	designSkillVersion = "1.0.0"
)

// RuntimeAdapter binds a user-authorized Design Session to a fixed asset and
// exposes only revision-fenced Control Plane tools to the model.
type RuntimeAdapter struct {
	service     *flowdesign.Service
	flows       flowregistry.Service
	worknodes   stageregistry.Service
	actionModes ActionModeResolver
}

type ActionModeResolver interface {
	SettingsForTurn(context.Context, string, string, string, string) (workspaceagent.ActionModeSettings, error)
}

func (adapter *RuntimeAdapter) SetActionModeResolver(resolver ActionModeResolver) error {
	if adapter == nil || resolver == nil {
		return workspaceagent.ErrInvalid
	}
	adapter.actionModes = resolver
	return nil
}

func NewRuntimeAdapter(service *flowdesign.Service, flows flowregistry.Service, worknodes stageregistry.Service) (*RuntimeAdapter, error) {
	if service == nil || flows == nil || worknodes == nil {
		return nil, workspaceagent.ErrInvalid
	}
	return &RuntimeAdapter{service: service, flows: flows, worknodes: worknodes}, nil
}

func (adapter *RuntimeAdapter) AuthorizeDesignSession(ctx context.Context, principal identity.Principal, workspaceID string, session workspaceagent.DesignSession) (workspaceagent.DesignSession, error) {
	workspaceID, session.AssetName = strings.TrimSpace(workspaceID), strings.TrimSpace(session.AssetName)
	if !canManage(principal, workspaceID) || session.AssetName == "" || session.BaseRevision == 0 {
		return workspaceagent.DesignSession{}, workspaceagent.ErrForbidden
	}
	switch session.AssetKind {
	case workspaceagent.DesignAssetFlow:
		definition, err := adapter.flows.Get(ctx, workspaceID, session.AssetName)
		if errors.Is(err, flowregistry.ErrNotFound) || err == nil && definition.Draft == nil {
			return workspaceagent.DesignSession{}, workspaceagent.ErrNotFound
		}
		if err != nil {
			return workspaceagent.DesignSession{}, err
		}
		if definition.Draft.Revision != session.BaseRevision {
			return workspaceagent.DesignSession{}, workspaceagent.ErrConflict
		}
	case workspaceagent.DesignAssetWorkNode:
		definition, err := adapter.workNode(ctx, workspaceID, session.AssetName)
		if errors.Is(err, stageregistry.ErrNotFound) || err == nil && definition.Draft == nil {
			return workspaceagent.DesignSession{}, workspaceagent.ErrNotFound
		}
		if err != nil {
			return workspaceagent.DesignSession{}, err
		}
		if definition.Draft.Revision != session.BaseRevision {
			return workspaceagent.DesignSession{}, workspaceagent.ErrConflict
		}
	default:
		return workspaceagent.DesignSession{}, workspaceagent.ErrInvalid
	}
	if strings.TrimSpace(session.ID) == "" {
		session.ID = uuid.NewString()
	}
	return session, nil
}

func (adapter *RuntimeAdapter) ResolveDesignSession(ctx context.Context, principal identity.Principal, workspaceID, conversationID, turnID string, session workspaceagent.DesignSession) (workspaceagent.DesignRuntimeSession, error) {
	if !canManage(principal, workspaceID) || strings.TrimSpace(turnID) == "" {
		return workspaceagent.DesignRuntimeSession{}, workspaceagent.ErrForbidden
	}
	var skillName, prompt string
	var definitions []agentruntime.RuntimeToolDefinition
	switch session.AssetKind {
	case workspaceagent.DesignAssetFlow:
		definition, err := adapter.flows.Get(ctx, workspaceID, session.AssetName)
		if errors.Is(err, flowregistry.ErrNotFound) || err == nil && definition.Draft == nil {
			return workspaceagent.DesignRuntimeSession{}, workspaceagent.ErrNotFound
		}
		if err != nil {
			return workspaceagent.DesignRuntimeSession{}, err
		}
		encoded, _ := json.Marshal(definition.Draft.Spec)
		skillName = flowSkillName
		prompt = fmt.Sprintf("You are editing the bound Flow Template %q at revision %d. The current canonical draft is: %s. Use apply_flow_design_changes__v1 to make requested changes. Inline WorkNodes are the default. Never claim a change was applied unless the tool returns status applied. A confirmation_required result must be presented for human approval; do not retry it with an approval flag.", session.AssetName, session.BaseRevision, encoded)
		definitions = []agentruntime.RuntimeToolDefinition{flowApplyDefinition()}
	case workspaceagent.DesignAssetWorkNode:
		definition, err := adapter.workNode(ctx, workspaceID, session.AssetName)
		if errors.Is(err, stageregistry.ErrNotFound) || err == nil && definition.Draft == nil {
			return workspaceagent.DesignRuntimeSession{}, workspaceagent.ErrNotFound
		}
		if err != nil {
			return workspaceagent.DesignRuntimeSession{}, err
		}
		encoded, _ := json.Marshal(definition.Draft.Spec)
		skillName = workNodeSkillName
		prompt = fmt.Sprintf("You are editing the bound WorkNode %q at revision %d. The current canonical draft is: %s. Use apply_worknode_design_changes__v1. Never claim a change was applied unless the tool returns status applied. A confirmation_required result must be presented for human approval; do not retry it with an approval flag.", session.AssetName, session.BaseRevision, encoded)
		definitions = []agentruntime.RuntimeToolDefinition{workNodeApplyDefinition()}
	default:
		return workspaceagent.DesignRuntimeSession{}, workspaceagent.ErrInvalid
	}
	tools, err := agentruntime.NewRuntimeTools(definitions, agentruntime.RuntimeToolExecutorFunc(func(toolCtx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		return adapter.execute(toolCtx, principal.SubjectID, workspaceID, conversationID, turnID, session, call)
	}))
	if err != nil {
		return workspaceagent.DesignRuntimeSession{}, err
	}
	return workspaceagent.DesignRuntimeSession{SkillName: skillName, SkillVersion: designSkillVersion, SystemPrompt: prompt, Tools: tools}, nil
}

func (adapter *RuntimeAdapter) execute(ctx context.Context, actorID, workspaceID, conversationID, turnID string, session workspaceagent.DesignSession, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	var envelope any
	key := agentIdempotencyKey(turnID, call.Name, call.Arguments)
	settings := workspaceagent.ActionModeSettings{RequestedMode: workspaceagent.ActionModeSmartApproval, EffectiveMode: workspaceagent.ActionModeSmartApproval, PolicyRevision: workspaceagent.ActionPolicyRevision}
	if adapter.actionModes != nil {
		var err error
		settings, err = adapter.actionModes.SettingsForTurn(ctx, actorID, workspaceID, conversationID, turnID)
		if err != nil {
			return nil, err
		}
	}
	switch call.Name {
	case "apply_flow_design_changes__v1":
		var input struct {
			Operations []flowdesign.Operation `json:"operations"`
		}
		if json.Unmarshal(call.Arguments, &input) != nil {
			return nil, agentruntime.ErrInvalidRuntimeTool
		}
		if settings.EffectiveMode == workspaceagent.ActionModeConfirmEach {
			risk, err := flowdesign.ClassifyChanges(input.Operations)
			if err != nil {
				return nil, agentruntime.ErrInvalidRuntimeTool
			}
			envelope = map[string]any{"status": "confirmation_required", "assetKind": "flow", "assetName": session.AssetName, "baseRevision": session.BaseRevision, "risk": risk, "operations": input.Operations}
			break
		}
		result, err := adapter.service.ApplyChanges(ctx, flowdesign.Actor{ID: actorID, Kind: flowdesign.ActorAgentBot}, flowdesign.ApplyChangesRequest{WorkspaceID: workspaceID, Name: session.AssetName, BaseRevision: session.BaseRevision, IdempotencyKey: key, Operations: input.Operations})
		var envelopeErr error
		envelope, envelopeErr = designResultEnvelope("flow", session.AssetName, session.BaseRevision, input.Operations, result, err)
		if envelopeErr != nil {
			return nil, envelopeErr
		}
	case "apply_worknode_design_changes__v1":
		var input struct {
			Operations []flowdesign.WorkNodeOperation `json:"operations"`
		}
		if json.Unmarshal(call.Arguments, &input) != nil {
			return nil, agentruntime.ErrInvalidRuntimeTool
		}
		if settings.EffectiveMode == workspaceagent.ActionModeConfirmEach {
			risk, err := flowdesign.ClassifyWorkNodeChanges(input.Operations)
			if err != nil {
				return nil, agentruntime.ErrInvalidRuntimeTool
			}
			envelope = map[string]any{"status": "confirmation_required", "assetKind": "worknode", "assetName": session.AssetName, "baseRevision": session.BaseRevision, "risk": risk, "operations": input.Operations}
			break
		}
		result, err := adapter.service.ApplyWorkNodeChanges(ctx, flowdesign.Actor{ID: actorID, Kind: flowdesign.ActorAgentBot}, flowdesign.ApplyWorkNodeChangesRequest{WorkspaceID: workspaceID, Name: session.AssetName, BaseRevision: session.BaseRevision, IdempotencyKey: key, Operations: input.Operations})
		var envelopeErr error
		envelope, envelopeErr = workNodeResultEnvelope(session.AssetName, session.BaseRevision, input.Operations, result, err)
		if envelopeErr != nil {
			return nil, envelopeErr
		}
	default:
		return nil, agentruntime.ErrInvalidRuntimeTool
	}
	if value, ok := envelope.(map[string]any); ok {
		value["requestedActionMode"] = settings.RequestedMode
		value["effectiveActionMode"] = settings.EffectiveMode
		value["actionPolicyRevision"] = settings.PolicyRevision
		value["limitedByWorkspace"] = settings.LimitedByWorkspace
	}
	return json.Marshal(envelope)
}

func designResultEnvelope(kind, name string, revision uint64, operations []flowdesign.Operation, result flowdesign.ApplyChangesResult, err error) (any, error) {
	switch {
	case err == nil:
		return map[string]any{"status": "applied", "assetKind": kind, "assetName": name, "previousRevision": result.PreviousRevision, "revision": result.Revision, "risk": result.Risk, "changeSetId": result.ChangeSetID, "auditSummary": result.AuditSummary, "definition": result.Definition, "operations": operations}, nil
	case errors.Is(err, flowdesign.ErrApprovalRequired):
		return map[string]any{"status": "confirmation_required", "assetKind": kind, "assetName": name, "baseRevision": revision, "risk": flowdesign.RiskHigh, "operations": operations}, nil
	case errors.Is(err, flowdesign.ErrRevisionConflict):
		return map[string]any{"status": "conflict", "assetKind": kind, "assetName": name, "baseRevision": revision, "operations": operations}, nil
	case errors.Is(err, flowdesign.ErrInvalid), errors.Is(err, flowdesign.ErrNotFound), errors.Is(err, flowdesign.ErrIdempotencyConflict):
		return map[string]any{"status": "rejected", "assetKind": kind, "assetName": name, "reason": "invalid_change_set"}, nil
	default:
		return nil, err
	}
}

func workNodeResultEnvelope(name string, revision uint64, operations []flowdesign.WorkNodeOperation, result flowdesign.ApplyWorkNodeChangesResult, err error) (any, error) {
	switch {
	case err == nil:
		return map[string]any{"status": "applied", "assetKind": "worknode", "assetName": name, "previousRevision": result.PreviousRevision, "revision": result.Revision, "risk": result.Risk, "changeSetId": result.ChangeSetID, "auditSummary": result.AuditSummary, "definition": result.Definition, "operations": operations}, nil
	case errors.Is(err, flowdesign.ErrApprovalRequired):
		return map[string]any{"status": "confirmation_required", "assetKind": "worknode", "assetName": name, "baseRevision": revision, "risk": flowdesign.RiskHigh, "operations": operations}, nil
	case errors.Is(err, flowdesign.ErrRevisionConflict):
		return map[string]any{"status": "conflict", "assetKind": "worknode", "assetName": name, "baseRevision": revision, "operations": operations}, nil
	case errors.Is(err, flowdesign.ErrInvalid), errors.Is(err, flowdesign.ErrNotFound), errors.Is(err, flowdesign.ErrIdempotencyConflict):
		return map[string]any{"status": "rejected", "assetKind": "worknode", "assetName": name, "reason": "invalid_change_set"}, nil
	default:
		return nil, err
	}
}

func (adapter *RuntimeAdapter) workNode(ctx context.Context, workspaceID, name string) (stageregistry.Definition, error) {
	definitions, err := adapter.worknodes.List(ctx, workspaceID)
	if err != nil {
		return stageregistry.Definition{}, err
	}
	for _, definition := range definitions {
		if definition.Name == name {
			return definition, nil
		}
	}
	return stageregistry.Definition{}, stageregistry.ErrNotFound
}

func canManage(principal identity.Principal, workspaceID string) bool {
	return principal.CanWriteWorkspace(workspaceID)
}

func agentIdempotencyKey(turnID, toolName string, arguments json.RawMessage) string {
	sum := sha256.Sum256(append([]byte(toolName+"\x00"), arguments...))
	return "agentbot:" + strings.TrimPrefix(turnID, "chat-turn-") + ":" + hex.EncodeToString(sum[:8])
}

func flowApplyDefinition() agentruntime.RuntimeToolDefinition {
	return agentruntime.RuntimeToolDefinition{Kind: agentruntime.RuntimeToolCommand, Name: "apply_flow_design_changes", Version: "v1", Description: "Apply a revision-fenced Change Set to the Flow Template bound by the current Design Session. Inline WorkNodes use kind generated and carry their complete definition inside worknode. High-risk operations return confirmation_required and are never auto-approved.", InputSchema: flowApplyInputSchema(), OutputSchema: designOutputSchema(), Timeout: 30 * time.Second, MaxOutputBytes: 64 << 10}
}

// flowApplyInputSchema mirrors the flowdesign.Operation and flowspec.WorkNode authoring
// contracts. Each operation is a discriminated shape so the model cannot put
// fields at a location accepted by JSON Schema but rejected by the domain.
func flowApplyInputSchema() json.RawMessage {
	return json.RawMessage(`{
		"type":"object",
		"required":["operations"],
		"properties":{
			"operations":{
				"type":"array",
				"minItems":1,
				"maxItems":32,
				"items":{
					"oneOf":[
						{
							"type":"object",
							"required":["op"],
							"properties":{
								"op":{"const":"flow.setMetadata"},
								"title":{"type":"string","minLength":1},
								"description":{"type":"string"}
							},
							"anyOf":[{"required":["title"]},{"required":["description"]}],
							"additionalProperties":false
						},
						{
							"type":"object",
							"required":["op","worknode"],
							"properties":{
								"op":{"const":"worknode.addInline"},
								"worknode":{"$ref":"#/$defs/inlineWorkNode"}
							},
							"additionalProperties":false
						},
						{
							"type":"object",
							"required":["op","nodeId","worknode"],
							"properties":{
								"op":{"const":"worknode.replaceInline"},
								"nodeId":{"$ref":"#/$defs/name"},
								"worknode":{"$ref":"#/$defs/inlineWorkNode"}
							},
							"additionalProperties":false
						},
						{
							"type":"object",
							"required":["op","nodeId","dependsOn"],
							"properties":{
								"op":{"const":"worknode.setDependencies"},
								"nodeId":{"$ref":"#/$defs/name"},
								"dependsOn":{"type":"array","items":{"$ref":"#/$defs/name"},"uniqueItems":true}
							},
							"additionalProperties":false
						},
						{
							"type":"object",
							"required":["op","nodeId"],
							"properties":{
								"op":{"const":"worknode.remove"},
								"nodeId":{"$ref":"#/$defs/name"}
							},
							"additionalProperties":false
						}
					]
				}
			}
		},
		"$defs":{
			"name":{"type":"string","pattern":"^[a-z][a-z0-9-]{0,62}$"},
			"port":{"type":"string","pattern":"^[a-z][a-z0-9._-]{0,127}$"},
			"stringList":{"type":"array","items":{"type":"string"},"uniqueItems":true},
			"inlineWorkNode":{
				"type":"object",
				"required":["id","title","kind","prompt","model","outputs"],
				"properties":{
					"id":{"$ref":"#/$defs/name"},
					"title":{"type":"string","minLength":1},
					"kind":{"const":"generated"},
					"prompt":{"type":"string","minLength":1},
					"model":{"type":"string","minLength":1},
					"dependsOn":{"type":"array","items":{"$ref":"#/$defs/name"},"uniqueItems":true},
					"inputs":{"type":"array","items":{"$ref":"#/$defs/port"},"uniqueItems":true},
					"outputs":{"type":"array","minItems":1,"items":{"$ref":"#/$defs/port"},"uniqueItems":true},
					"skills":{"$ref":"#/$defs/stringList"},
					"mcp":{"$ref":"#/$defs/stringList"},
					"agentRuntime":{"type":"string"}
				},
				"additionalProperties":false
			}
		},
		"additionalProperties":false
	}`)
}

func workNodeApplyDefinition() agentruntime.RuntimeToolDefinition {
	return agentruntime.RuntimeToolDefinition{Kind: agentruntime.RuntimeToolCommand, Name: "apply_worknode_design_changes", Version: "v1", Description: "Apply a revision-fenced Change Set to the WorkNode bound by the current Design Session. Runtime and capability changes require human confirmation.", InputSchema: json.RawMessage(`{"type":"object","required":["operations"],"properties":{"operations":{"type":"array","minItems":1,"maxItems":16,"items":{"type":"object","required":["op"],"properties":{"op":{"enum":["worknode.setInstructions","worknode.setRuntime"]},"title":{"type":"string"},"prompt":{"type":"string"},"model":{"type":"string"},"skills":{"type":"array","items":{"type":"string"}},"mcp":{"type":"array","items":{"type":"string"}},"agentRuntime":{"type":"string"}},"additionalProperties":false}}},"additionalProperties":false}`), OutputSchema: designOutputSchema(), Timeout: 30 * time.Second, MaxOutputBytes: 64 << 10}
}

func designOutputSchema() json.RawMessage {
	return json.RawMessage(`{"type":"object","required":["status","assetKind","assetName","requestedActionMode","effectiveActionMode","actionPolicyRevision","limitedByWorkspace"],"properties":{"status":{"enum":["applied","confirmation_required","conflict","rejected"]},"assetKind":{"enum":["flow","worknode"]},"assetName":{"type":"string"},"previousRevision":{"type":"integer"},"revision":{"type":"integer"},"baseRevision":{"type":"integer"},"risk":{"enum":["low","high"]},"changeSetId":{"type":"string"},"auditSummary":{"type":"string"},"definition":{"type":"object"},"operations":{"type":"array"},"reason":{"type":"string"},"requestedActionMode":{"enum":["confirm_each","smart_approval","automatic"]},"effectiveActionMode":{"enum":["confirm_each","smart_approval","automatic"]},"actionPolicyRevision":{"type":"string"},"limitedByWorkspace":{"type":"boolean"}},"additionalProperties":false}`)
}

var _ workspaceagent.DesignSessionAuthorizer = (*RuntimeAdapter)(nil)
var _ workspaceagent.DesignToolResolver = (*RuntimeAdapter)(nil)
