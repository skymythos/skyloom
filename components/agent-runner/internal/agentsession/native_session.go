package agentsession

import (
	"context"
	"fmt"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/port"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/smartapproval"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func (rt *runtime) observer() port.Observer {
	observer := port.Observer{Permission: rt.requestPermission, Current: func() *port.Turn {
		rt.activeMu.Lock()
		at := rt.current
		rt.activeMu.Unlock()
		if at == nil {
			return nil
		}
		return &port.Turn{ID: at.id, Emit: at.emitEvent, Secrets: at.secrets, MCPServers: at.mcpServers, ReadOnlyMCP: at.readOnlyMCP, MCPToolPolicies: at.mcpToolPolicies, Ready: func() bool { at.mu.Lock(); defer at.mu.Unlock(); return at.sessionEmitted }}
	}}
	if rt.questions != nil {
		observer.Question = rt.question
	}
	return observer
}
func (rt *runtime) requestPermission(ctx context.Context, r port.Permission) (*string, error) {
	rt.activeMu.Lock()
	at := rt.current
	rt.activeMu.Unlock()
	if at == nil {
		return nil, nil
	}
	if at.projectCoordinator && (r.Kind == "execute" || r.Kind == "edit") {
		return nil, nil
	}
	normalizePermissionIdentity(&r)
	if autoAllowPermission(at.actionMode, at.workMode, r) {
		return allowOnce(r.Options), nil
	}
	if id := at.consumeApprovedGrant(r.ToolName, r.InputSHA256, r.Kind, r.Options); id != nil {
		return id, nil
	}
	if at.actionMode == "smart_approval" {
		if id, handled := rt.decideSmartApprovalPermission(ctx, at, &r); handled {
			return id, nil
		}
	}
	if r.Kind == "switch_mode" && at.workMode == "plan" {
		const switchModePlanReason = "计划已完成，确认切回执行模式"
		r.Reason = switchModePlanReason
		if !strings.Contains(r.Title, switchModePlanReason) {
			r.Title = fmt.Sprintf("%s（%s）", r.Title, switchModePlanReason)
		}
	}
	id, err := at.awaitPermission(ctx, r)
	if err == nil && id != nil && at.actionMode == "smart_approval" && isAllowPermissionOption(r.Options, *id) {
		rt.approvalCache.RememberHumanAllowed(buildSmartApprovalRequest(at, r))
	}
	return id, err
}

func normalizePermissionIdentity(r *port.Permission) {
	if r.ToolName == "" {
		r.ToolName = r.Title
	}
	if r.InputSHA256 == "" {
		r.InputSHA256 = agentbotv1.CanonicalPermissionInputSHA256(r.Input)
	}
}

func autoAllowPermission(mode, workMode string, r port.Permission) bool {
	if mode == "automatic" {
		return r.Kind != "switch_mode" || workMode != "plan"
	}
	if mode != "confirm_each" {
		return false
	}
	if r.PolicyHint == "ask" {
		return false
	}
	if r.PolicyHint == "allow" {
		return true
	}
	return r.ReadOnlyMCP || ((r.Kind == "read" || r.Kind == "search") && !r.UntrustedMCP)
}

func (rt *runtime) decideSmartApprovalPermission(ctx context.Context, at *activeTurn, r *port.Permission) (*string, bool) {
	switch r.PolicyHint {
	case "allow":
		return allowOnce(r.Options), true
	case "ask":
		if !rt.approvalCache.MatchesHumanAllowed(buildSmartApprovalRequest(at, *r)) {
			return nil, false
		}
		id := allowOnce(r.Options)
		return id, id != nil
	default:
		id := rt.reviewSmartApproval(ctx, at, r)
		return id, id != nil
	}
}

func (rt *runtime) reviewSmartApproval(ctx context.Context, at *activeTurn, r *port.Permission) *string {
	req := buildSmartApprovalRequest(at, *r)
	if rt.approvalCache.MatchesHumanAllowed(req) || rt.approvalCache.Matches(req) {
		if id := allowOnce(r.Options); id != nil {
			return id
		}
	}
	decision := rt.reviewer.Decide(ctx, req)
	if decision.Outcome == smartapproval.OutcomeAllow {
		if decision.Risk == "low" {
			rt.approvalCache.RememberAllowed(req)
		}
		if id := allowOnce(r.Options); id != nil {
			return id
		}
	}
	if decision.Reason != "" {
		if r.Reason == "" {
			r.Reason = decision.Reason
		}
		if !strings.Contains(r.Title, decision.Reason) {
			r.Title = fmt.Sprintf("%s（%s）", r.Title, decision.Reason)
		}
	}
	return nil
}

func buildSmartApprovalRequest(at *activeTurn, r port.Permission) smartapproval.Request {
	var mcpServer, mcpTool string
	if r.MCP != nil {
		mcpServer = strings.TrimSpace(r.MCP.Server)
		if mcpServer == "" {
			mcpServer = strings.TrimSpace(r.MCP.ID)
		}
		mcpTool = strings.TrimSpace(r.MCP.Tool)
	}
	var overrideModel *smartapproval.Model
	if at.smartApprovalModel != nil {
		m := smartApprovalModel(*at.smartApprovalModel)
		overrideModel = &m
	}
	return smartapproval.Request{
		WorkDir:       at.workDir,
		UserPrompt:    at.userPrompt,
		ToolTitle:     r.Title,
		ToolKind:      r.Kind,
		ToolInput:     r.Input,
		MCPServer:     mcpServer,
		MCPTool:       mcpTool,
		PolicyHint:    r.PolicyHint,
		ReadOnlyMCP:   r.ReadOnlyMCP,
		UntrustedMCP:  r.UntrustedMCP,
		Model:         smartApprovalModel(at.model),
		OverrideModel: overrideModel,
	}
}

func isAllowPermissionOption(options []agentbotv1.PermissionOption, id string) bool {
	for _, option := range options {
		if option.ID == id {
			return option.Kind == "allow_once" || option.Kind == "allow"
		}
	}
	return false
}

func smartApprovalModel(m agentbotv1.Model) smartapproval.Model {
	return smartapproval.Model{
		Protocol:     m.Protocol,
		BaseURL:      m.BaseURL,
		APIKey:       m.APIKey,
		ModelID:      m.ModelID,
		ProviderID:   m.ProviderID,
		Subscription: m.SubscriptionRevision != "" && m.ProviderID == agentbotv1.OpenAISubscriptionProvider,
	}
}

func (at *activeTurn) awaitPermission(ctx context.Context, r port.Permission) (*string, error) {
	at.mu.Lock()
	at.nextPermission++
	id := fmt.Sprintf("%s-permission-%d", at.id, at.nextPermission)
	at.mu.Unlock()
	allowAlways := r.Kind == "switch_mode" && at.actionMode == "automatic"
	p, pw := permissionOptions(id, r, allowAlways)
	if len(p.Options) == 0 {
		return nil, nil
	}
	at.mu.Lock()
	at.permissions[id] = pw
	at.mu.Unlock()
	defer func() { at.mu.Lock(); delete(at.permissions, id); at.mu.Unlock() }()
	if err := at.emitEvent(agentbotv1.Event{Kind: "permission", Permission: p}); err != nil {
		return nil, err
	}
	at.enterPermissionWait()
	defer at.exitPermissionWait()
	select {
	case option := <-pw.result:
		return &option, nil
	case <-ctx.Done():
		return nil, nil
	}
}

func (at *activeTurn) enterPermissionWait() {
	at.mu.Lock()
	at.waitingPermissions++
	first := at.waitingPermissions == 1
	lease := at.activityLease
	at.mu.Unlock()
	if first && lease != nil {
		lease.Pause()
	}
}

func (at *activeTurn) exitPermissionWait() {
	at.mu.Lock()
	if at.waitingPermissions > 0 {
		at.waitingPermissions--
	}
	empty := at.waitingPermissions == 0
	lease := at.activityLease
	at.mu.Unlock()
	if empty && lease != nil {
		lease.Resume()
	}
}

func newApprovedGrantStates(grants []agentbotv1.ApprovedToolGrant) []approvedGrantState {
	if len(grants) == 0 {
		return nil
	}
	out := make([]approvedGrantState, len(grants))
	for i, g := range grants {
		out[i] = approvedGrantState{grant: g}
	}
	return out
}

func (entry approvedGrantState) matches(conversationID, turnID, toolName, inputSHA256 string) bool {
	if entry.consumed {
		return false
	}
	g := entry.grant
	if g.ConversationID != "" && conversationID != "" && g.ConversationID != conversationID {
		return false
	}
	if g.ContinuationTurnID != "" && turnID != "" && g.ContinuationTurnID != turnID {
		return false
	}
	return g.ToolName == toolName && g.InputSHA256 == inputSHA256
}

func (at *activeTurn) consumeApprovedGrant(toolName, inputSHA256, kind string, options []agentbotv1.PermissionOption) *string {
	if at == nil || toolName == "" || inputSHA256 == "" || len(options) == 0 {
		return nil
	}
	allowAlways := kind == "switch_mode" && at.actionMode == "automatic"
	at.mu.Lock()
	defer at.mu.Unlock()
	for i := range at.approvedGrants {
		if !at.approvedGrants[i].matches(at.conversationID, at.id, toolName, inputSHA256) {
			continue
		}
		optionID := selectGrantedOption(at.approvedGrants[i].grant.OptionID, options, allowAlways)
		if optionID == nil {
			return nil
		}
		at.approvedGrants[i].consumed = true
		return optionID
	}
	return nil
}

func selectGrantedOption(preferredID string, options []agentbotv1.PermissionOption, allowAlways bool) *string {
	if preferredID != "" {
		for _, option := range options {
			if option.ID != preferredID {
				continue
			}
			if option.Kind == "allow_always" && !allowAlways {
				continue
			}
			if option.Kind == "allow_once" || option.Kind == "allow_always" || option.Kind == "allow" {
				id := option.ID
				return &id
			}
		}
	}
	return allowOnce(options)
}

func allowOnce(options []agentbotv1.PermissionOption) *string {
	for _, option := range options {
		if option.Kind == "allow_once" {
			return &option.ID
		}
	}
	return nil
}

func permissionOptions(id string, r port.Permission, allowAlways bool) (*agentbotv1.Permission, *permissionWait) {
	pw := &permissionWait{options: map[string]string{}, allowAlways: allowAlways, result: make(chan string, 1)}
	p := &agentbotv1.Permission{
		ID:          id,
		Title:       r.Title,
		Kind:        r.Kind,
		ToolCallID:  r.ToolCallID,
		ToolName:    r.ToolName,
		Input:       r.Input,
		Reason:      r.Reason,
		InputSHA256: r.InputSHA256,
	}
	for _, o := range r.Options {
		if o.Kind == "allow_always" && !allowAlways {
			continue
		}
		pw.options[o.ID] = o.Kind
		p.Options = append(p.Options, o)
	}
	return p, pw
}
