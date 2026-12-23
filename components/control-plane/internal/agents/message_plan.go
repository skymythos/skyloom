package agentsservice

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"strings"
)

// MessagePlan 是 Run 创建前冻结的执行意图；讨论正文继续归共享群日志所有。
type MessagePlan struct {
	Summary          string                    `json:"summary,omitempty"`
	ID               string                    `json:"id"`
	WorkspaceID      string                    `json:"workspaceId"`
	DefinitionID     string                    `json:"definitionId"`
	Revision         uint64                    `json:"revision"`
	Inputs           map[string]any            `json:"inputs"`
	Origin           *automation.MessageOrigin `json:"origin"`
	DiscussionDigest string                    `json:"discussionDigest"`
	Text             string                    `json:"text"`
	SubmittedBy      string                    `json:"submittedBy,omitempty"`
	SubmittedOrigin  *automation.MessageOrigin `json:"submittedOrigin,omitempty"`
}

type messagePlanStore interface {
	SaveMessagePlan(context.Context, MessagePlan) (MessagePlan, error)
	GetMessagePlan(context.Context, string) (MessagePlan, error)
	ClaimMessagePlan(context.Context, string, string, *automation.MessageOrigin) (MessagePlan, error)
}

// PrepareMessagePlan 只冻结执行步骤与需求，不创建 Run、Pod 或审批项。
func (s *Service) PrepareMessagePlan(ctx context.Context, p iam.Principal, plan MessagePlan) (MessagePlan, error) {
	if !allowed(p, plan.WorkspaceID, true) || plan.Origin == nil {
		return plan, ErrForbidden
	}
	revision, err := s.verifiedRevision(ctx, p, plan.WorkspaceID, plan.DefinitionID, plan.Revision, plan.Origin)
	if err != nil {
		return plan, err
	}
	if err = automation.ValidateDefinitionParameters(revision.Definition, plan.Inputs); err != nil {
		return plan, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	plan.Text = messagePlanText(revision.Definition, plan.Summary)
	raw, err := json.Marshal(plan)
	if err != nil {
		return plan, err
	}
	if len(raw) > 128<<10 {
		return plan, ErrInvalid
	}
	hash := sha256.Sum256(raw)
	plan.ID = "plan-" + hex.EncodeToString(hash[:16])
	store, ok := s.Store.(messagePlanStore)
	if !ok {
		return plan, ErrUnavailable
	}
	return store.SaveMessagePlan(ctx, plan)
}

// SubmitMessagePlan 冻结首位确认者，重试和多人确认均复用其幂等键，不重复执行。
func (s *Service) SubmitMessagePlan(ctx context.Context, p iam.Principal, id, digest string, origin *automation.MessageOrigin) (automation.Run, error) {
	store, ok := s.Store.(messagePlanStore)
	if !ok {
		return automation.Run{}, ErrUnavailable
	}
	plan, err := store.GetMessagePlan(ctx, id)
	if err != nil {
		return automation.Run{}, err
	}
	if !allowed(p, plan.WorkspaceID, true) || !sameMessageScope(plan.Origin, origin) {
		return automation.Run{}, ErrForbidden
	}
	if plan.DiscussionDigest != digest {
		return automation.Run{}, fmt.Errorf("%w: discussion changed; prepare a new plan", ErrConflict)
	}
	if _, err = s.verifiedRevision(ctx, p, plan.WorkspaceID, plan.DefinitionID, plan.Revision, origin); err != nil {
		return automation.Run{}, err
	}
	plan, err = store.ClaimMessagePlan(ctx, id, p.SubjectID, origin)
	if err != nil {
		return automation.Run{}, err
	}
	creator := p
	if creator.SubjectID != plan.SubmittedBy {
		creator, err = s.writablePrincipal(ctx, plan.SubmittedBy, plan.WorkspaceID)
		if err != nil {
			return automation.Run{}, err
		}
	}
	submitted := *plan.SubmittedOrigin
	submitted.Context = plan.Origin.Context
	return s.InvokeFromMessage(ctx, creator, plan.WorkspaceID, plan.DefinitionID, plan.Revision, plan.Inputs, plan.ID, &submitted)
}

func sameMessageScope(a, b *automation.MessageOrigin) bool {
	return a != nil && b != nil && a.Provider == b.Provider && a.ConnectionID == b.ConnectionID && a.AppID == b.AppID && a.TenantID == b.TenantID && a.ChatID == b.ChatID && a.RootMessageID == b.RootMessageID
}

// ReadMessagePlan 在读取方案正文前校验本次会话与 Workspace 权限。
func (s *Service) ReadMessagePlan(ctx context.Context, p iam.Principal, id string, origin *automation.MessageOrigin) (MessagePlan, error) {
	store, ok := s.Store.(messagePlanStore)
	if !ok {
		return MessagePlan{}, ErrUnavailable
	}
	plan, err := store.GetMessagePlan(ctx, id)
	if err != nil {
		return plan, err
	}
	if !allowed(p, plan.WorkspaceID, true) || !sameMessageScope(plan.Origin, origin) {
		return MessagePlan{}, ErrForbidden
	}
	return plan, nil
}

func messagePlanText(def automation.Definition, summary string) string {
	lines := []string{"执行方案：" + def.Name}
	for i, node := range def.Graph.WorkNodes {
		name := node.Name
		if name == "" {
			name = node.ID
		}
		lines = append(lines, fmt.Sprintf("%d. %s", i+1, name))
	}
	if summary != "" {
		lines = append(lines, summary)
	}
	return strings.Join(lines, "\n")
}
