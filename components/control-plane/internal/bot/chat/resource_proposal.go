package workspaceagent

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// ActionResourceCreate 表示仅供用户审阅的资源创建候选。
const ActionResourceCreate ActionKind = "resource.create"

// ProposalResourceProviderName 是内置平台助手的资源候选工具名称。
const ProposalResourceProviderName = "prepare_resource_create__v1"

// ResourceProposalInput 是不执行资源创建的不可变候选。
type ResourceProposalInput struct {
	Summary       string `json:"summary"`
	ResourceKind  string `json:"resourceKind"`
	DraftID       string `json:"draftId,omitempty"`
	BaseRevision  uint64 `json:"baseRevision"`
	Source        string `json:"source"`
	Scope         string `json:"scope"`
	ParentDraftID string `json:"parentDraftId,omitempty"`
}

func validResourcePayload(in ResourceProposalInput) bool {
	switch in.ResourceKind {
	case "employee", "managed_agent", "skill", "flow", "worknode":
	default:
		return false
	}
	return (in.Scope == "workspace" || in.Scope == "public") && len(in.Source) <= 32<<10 && len(in.DraftID) <= 200 && len(in.ParentDraftID) <= 200
}

func validResourceInput(in ResourceProposalInput) bool {
	return validResourcePayload(in) && strings.TrimSpace(in.Summary) != "" && len(in.Summary) <= 1000
}

func (tool *AuthorizedProposalTool) resourceOrigin(ctx context.Context, id string) (ActionProposal, ResourceProposalInput, error) {
	origin, err := tool.service.repository.GetProposal(ctx, tool.userID, tool.workspaceID, id)
	if err != nil {
		return ActionProposal{}, ResourceProposalInput{}, err
	}
	var payload ResourceProposalInput
	if origin.Kind != ActionResourceCreate || origin.Status != ProposalPending || origin.ConversationID != tool.conversationID || json.Unmarshal(origin.Payload, &payload) != nil || payload.DraftID != origin.ID {
		return ActionProposal{}, ResourceProposalInput{}, ErrInvalid
	}
	return origin, payload, nil
}

// ProposeResource 持久化候选，已有草稿只能引用同一会话的首个候选。
func (tool *AuthorizedProposalTool) ProposeResource(ctx context.Context, in ResourceProposalInput) (ActionProposal, error) {
	if tool == nil || tool.service == nil || !validResourceInput(in) {
		return ActionProposal{}, ErrInvalid
	}
	if !tool.resourcePrincipalAuthorized(ctx) {
		return ActionProposal{}, ErrForbidden
	}
	if err := tool.validateResourceOrigins(ctx, in); err != nil {
		return ActionProposal{}, err
	}
	id, err := newID("agent-proposal-")
	if err != nil {
		return ActionProposal{}, err
	}
	if in.DraftID == "" {
		in.DraftID = id
	}
	payload, err := encodeResourcePayload(in)
	if err != nil {
		return ActionProposal{}, err
	}
	now := tool.service.now().UTC()
	return tool.service.repository.CreateProposal(ctx, ActionProposal{ID: id, ConversationID: tool.conversationID, TurnID: tool.turnID, WorkspaceID: tool.workspaceID, UserID: tool.userID, Kind: ActionResourceCreate, Summary: strings.TrimSpace(in.Summary), Payload: payload, Status: ProposalPending, Revision: 1, CreatedAt: now, UpdatedAt: now})
}

func (tool *AuthorizedProposalTool) resourcePrincipalAuthorized(ctx context.Context) bool {
	p, ok := identity.PrincipalFromContext(ctx)
	return ok && p.SubjectID == tool.userID && p.CanAccessWorkspace(tool.workspaceID)
}

func encodeResourcePayload(in ResourceProposalInput) (json.RawMessage, error) {
	payload, err := json.Marshal(struct {
		ResourceKind  string `json:"resourceKind"`
		DraftID       string `json:"draftId"`
		BaseRevision  uint64 `json:"baseRevision"`
		Source        string `json:"source"`
		Scope         string `json:"scope"`
		ParentDraftID string `json:"parentDraftId,omitempty"`
	}{in.ResourceKind, in.DraftID, in.BaseRevision, in.Source, in.Scope, in.ParentDraftID})
	if err != nil || len(payload) > 64<<10 {
		return nil, ErrInvalid
	}
	return payload, nil
}

func (tool *AuthorizedProposalTool) validateResourceOrigins(ctx context.Context, in ResourceProposalInput) error {
	if in.DraftID != "" {
		_, origin, err := tool.resourceOrigin(ctx, in.DraftID)
		if err != nil {
			return err
		}
		if origin.ResourceKind != in.ResourceKind || origin.ParentDraftID != in.ParentDraftID {
			return ErrInvalid
		}
	} else if in.BaseRevision != 0 {
		return ErrInvalid
	}
	if in.ParentDraftID != "" {
		_, parent, err := tool.resourceOrigin(ctx, in.ParentDraftID)
		if err != nil {
			return err
		}
		if !validResourceParent(parent.ResourceKind, in.ResourceKind) {
			return ErrInvalid
		}
	}
	return nil
}

func validResourceParent(parent, child string) bool {
	return (parent == "employee" || parent == "managed_agent") && child == "skill" || parent == "flow" && child == "worknode"
}

func resourceProposalRuntimeTool(tool *AuthorizedProposalTool) ([]agentruntime.RuntimeTool, error) {
	definition := agentruntime.RuntimeToolDefinition{Kind: agentruntime.RuntimeToolProposal, Name: "prepare_resource_create", Version: "v1", Description: "Prepare an editable resource candidate; never creates or publishes a resource. Read current draft ID, source and base revision from conversation context. Ask the user only when a key ambiguity blocks a useful candidate. Never invent capability references or include credentials; use environment references.", InputSchema: json.RawMessage(`{"type":"object","required":["summary","resourceKind","baseRevision","source","scope"],"properties":{"summary":{"type":"string","minLength":1,"maxLength":1000},"resourceKind":{"type":"string","enum":["employee","managed_agent","skill","flow","worknode"]},"draftId":{"type":"string","maxLength":200},"baseRevision":{"type":"integer","minimum":0},"source":{"type":"string","maxLength":32768},"scope":{"type":"string","enum":["workspace","public"]},"parentDraftId":{"type":"string","maxLength":200}},"additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object","required":["type","actionType","proposalId","status","summary"],"properties":{"type":{"const":"action_form"},"actionType":{"const":"resource.create"},"proposalId":{"type":"string"},"status":{"type":"string"},"summary":{"type":"string"}},"additionalProperties":false}`), Timeout: 30 * time.Second, MaxOutputBytes: 64 << 10}
	executor := proposalFormExecutor(tool.ProposeResource, validResourceInput)
	return agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{definition}, executor)
}
