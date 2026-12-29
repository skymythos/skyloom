package autopilot

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func normalizeAgentTriggers(agent *ManagedAgent, now time.Time) {
	if agent == nil || len(agent.Triggers) == 0 {
		return
	}
	for i := range agent.Triggers {
		normalizeSingleTrigger(&agent.Triggers[i], now)
	}
}

func normalizeSingleTrigger(tr *AgentTrigger, now time.Time) {
	if strings.TrimSpace(tr.ID) == "" {
		tr.ID = newID("trg")
	}
	tr.Name = strings.TrimSpace(tr.Name)
	tr.CronExpr = strings.TrimSpace(tr.CronExpr)
	tr.Timezone = strings.TrimSpace(tr.Timezone)
	tr.EventTopic = strings.TrimSpace(tr.EventTopic)
	tr.Prompt = strings.TrimSpace(tr.Prompt)
	tr.TargetLabel = strings.TrimSpace(tr.TargetLabel)
	if tr.Kind == TriggerKindSchedule && tr.Timezone == "" {
		tr.Timezone = "UTC"
	}
	if tr.UpdatedAt.IsZero() {
		tr.UpdatedAt = now
	}
}

func syncPureEmployeeAgent(ctx context.Context, s *Service, p iam.Principal, agent *ManagedAgent) error {
	if s == nil || agent == nil || s.LoadEmployeeSource == nil || strings.TrimSpace(agent.EmployeeRefID) == "" {
		return nil
	}
	value, err := s.LoadEmployeeSource(ctx, p, agent.WorkspaceID, agent.EmployeeRefID)
	if err != nil {
		return mapEmployeeSourceError(err)
	}
	if value.Configuration == nil || value.EmployeeID != agent.EmployeeRefID {
		return ErrInvalid
	}
	applyEmployeeIdentityAndModel(agent, value)
	return syncEmployeeCapabilities(ctx, s, p, agent, value)
}

func applyEmployeeIdentityAndModel(agent *ManagedAgent, value employee.Instance) {
	cfg := value.Configuration
	if strings.TrimSpace(agent.Name) == "" {
		agent.Name = strings.TrimSpace(value.DisplayName)
	}
	if strings.TrimSpace(agent.Responsibility) == "" {
		agent.Responsibility = strings.TrimSpace(cfg.Responsibility)
	}
	agent.Instructions = strings.TrimSpace(cfg.Instructions)
	if cfg.DefaultModel != nil && cfg.DefaultModel.GatewayID != "" && cfg.DefaultModel.Model != "" {
		agent.Model = automation.ModelKey(cfg.DefaultModel.GatewayID, cfg.DefaultModel.Model)
	}
}

func syncEmployeeCapabilities(ctx context.Context, s *Service, p iam.Principal, agent *ManagedAgent, value employee.Instance) error {
	preview := EmployeeImportPreview{}
	if err := s.importEmployeeCapabilitiesWithPolicies(ctx, p, agent.WorkspaceID, value.Configuration.Capabilities, value.Configuration.MCPToolPolicies, *agent, &preview); err != nil {
		return err
	}
	skillRefs, mcpBindings := decodePreviewCapabilities(preview.Fields)
	slices.Sort(skillRefs)
	agent.Skills = slices.Compact(skillRefs)
	explicitModes := employeeExplicitMCPModes(value.Configuration.Capabilities)
	hasEmployeePolicies := value.Configuration.MCPToolPolicies != nil
	agent.MCPBindings = mergeEmployeeMCPBindingsWithAuthority(agent.MCPBindings, mcpBindings, explicitModes, hasEmployeePolicies)
	agent.EmployeeSource = &EmployeeSource{
		EmployeeID:          value.EmployeeID,
		Revision:            value.Revision,
		ConfigurationDigest: value.ExecutionReference().Digest,
	}
	return nil
}

func employeeExplicitMCPModes(refs []employee.CapabilityRef) map[string]bool {
	out := map[string]bool{}
	for _, ref := range refs {
		if ref.Kind != automation.CapabilityMCP || strings.TrimSpace(ref.CredentialMode) == "" {
			continue
		}
		if id := strings.TrimSpace(ref.AssetID); id != "" {
			out[id] = true
		}
	}
	return out
}

func decodePreviewCapabilities(fields []EmployeeFieldChange) ([]string, []MCPBinding) {
	var skillRefs []string
	var mcpBindings []MCPBinding
	for _, field := range fields {
		switch field.Field {
		case "skills":
			_ = json.Unmarshal(field.Incoming, &skillRefs)
		case "mcpBindings":
			_ = json.Unmarshal(field.Incoming, &mcpBindings)
		}
	}
	return skillRefs, mcpBindings
}

func mergeEmployeeMCPBindingsWithAuthority(existing, fromEmployee []MCPBinding, explicitModes map[string]bool, employeeAuthoritativePolicies bool) []MCPBinding {
	if len(fromEmployee) == 0 {
		return nil
	}
	byAsset := indexMCPBindingsByAsset(existing)
	out := make([]MCPBinding, 0, len(fromEmployee))
	for _, incoming := range fromEmployee {
		out = append(out, mergeOneEmployeeMCPBinding(incoming, byAsset, explicitModes, employeeAuthoritativePolicies))
	}
	slices.SortFunc(out, func(a, b MCPBinding) int { return strings.Compare(a.MCPID, b.MCPID) })
	return out
}

func indexMCPBindingsByAsset(existing []MCPBinding) map[string]MCPBinding {
	byAsset := make(map[string]MCPBinding, len(existing))
	for _, b := range existing {
		if assetID, _ := ParseMCPBindingAssetRef(b.MCPID); assetID != "" {
			byAsset[assetID] = b
		}
	}
	return byAsset
}

func mergeOneEmployeeMCPBinding(incoming MCPBinding, byAsset map[string]MCPBinding, explicitModes map[string]bool, employeeAuthoritativePolicies bool) MCPBinding {
	assetID, _ := ParseMCPBindingAssetRef(incoming.MCPID)
	prev, ok := byAsset[assetID]
	if !ok {
		return incoming
	}
	if prev.CredentialMode != "" && !explicitModes[assetID] {
		incoming.CredentialMode = prev.CredentialMode
	}
	if len(prev.ToolPolicies) > 0 && len(incoming.ToolPolicies) == 0 && !employeeAuthoritativePolicies {
		incoming.ToolPolicies = maps.Clone(prev.ToolPolicies)
	}
	return incoming
}

func autoPublishPureEmployeeAgent(ctx context.Context, s *Service, p iam.Principal, saved ManagedAgent) ManagedAgent {
	if published, ok := tryPublishPreviewedRelease(ctx, s, p, saved); ok {
		return published
	}
	if saved.PublishedVersion != nil {
		return saved
	}
	if _, err := s.PublishAgent(ctx, p, saved.WorkspaceID, saved.ID); err != nil {
		return saved
	}
	return reloadHydratedAgent(ctx, s, saved)
}

func tryPublishPreviewedRelease(ctx context.Context, s *Service, p iam.Principal, saved ManagedAgent) (ManagedAgent, bool) {
	preview, spec, err := s.buildReleasePreview(ctx, p, saved)
	if err != nil || !preview.InteractionAvailable {
		return ManagedAgent{}, false
	}
	cmd, err := makePublicationCommand(p.SubjectID, saved.WorkspaceID, saved.ID, PublishInput{
		ExpectedDraftRevision: saved.Revision,
		PreviewDigest:         preview.PreviewDigest,
		IdempotencyKey:        fmt.Sprintf("auto-publish:%s:%d", saved.ID, saved.Revision),
	})
	if err != nil {
		return ManagedAgent{}, false
	}
	candidate := buildAutoReleaseCandidate(s, p.SubjectID, saved, preview, spec)
	if _, err := s.Store.publishRelease(ctx, cmd, candidate); err != nil {
		return ManagedAgent{}, false
	}
	if len(saved.Channels.IMBindings) > 0 {
		s.notifyIMChange()
	}
	return reloadHydratedAgent(ctx, s, saved), true
}

func buildAutoReleaseCandidate(s *Service, subjectID string, saved ManagedAgent, preview PublishPreview, spec PublishedExecutionSpec) ManagedAgentVersion {
	candidate := ManagedAgentVersion{
		WorkspaceID:         saved.WorkspaceID,
		AgentID:             saved.ID,
		Snapshot:            saved,
		PublishedBy:         subjectID,
		PublishedAt:         s.now(),
		Digest:              computeAgentDigest(saved),
		AutomationAvailable: preview.AutomationAvailable,
	}
	if preview.AutomationAvailable || len(spec.MCPBindings) > 0 {
		candidate.ExecutionSpec = &spec
		candidate.ExecutionDigest = publicationDigest(spec)
	}
	return candidate
}

func reloadHydratedAgent(ctx context.Context, s *Service, fallback ManagedAgent) ManagedAgent {
	refreshed, err := s.Store.GetAgent(ctx, fallback.WorkspaceID, fallback.ID)
	if err != nil {
		return fallback
	}
	s.hydrateIMBindings(ctx, &refreshed)
	return refreshed
}

func refreshPureEmployeeAgentBeforeSession(ctx context.Context, s *Service, workspaceID, actorID string, agent ManagedAgent) ManagedAgent {
	if !isPureEmployeeManagedAgent(s, agent) {
		return agent
	}
	ownerPrincipal, ok := resolveSyncPrincipal(ctx, s, workspaceID, firstNonEmptyTrimmed(agent.CreatedBy, actorID))
	if !ok {
		return agent
	}
	value, err := s.LoadEmployeeSource(ctx, ownerPrincipal, workspaceID, agent.EmployeeRefID)
	if err != nil || value.Configuration == nil || isEmployeeSnapshotFresh(agent, value) {
		return agent
	}
	return persistRefreshedEmployeeAgent(ctx, s, ownerPrincipal, agent)
}

func isPureEmployeeManagedAgent(s *Service, agent ManagedAgent) bool {
	return s != nil && s.LoadEmployeeSource != nil && agent.SourceMode == SourceModeEmployee &&
		strings.TrimSpace(agent.EmployeeRefID) != "" && agent.ImportBaseline == nil
}

func isEmployeeSnapshotFresh(agent ManagedAgent, value employee.Instance) bool {
	if agent.EmployeeSource == nil || agent.PublishedVersion == nil || agent.HasDraftChanges {
		return false
	}
	return agent.EmployeeSource.Revision == value.Revision &&
		agent.EmployeeSource.ConfigurationDigest == value.ExecutionReference().Digest
}

func persistRefreshedEmployeeAgent(ctx context.Context, s *Service, owner iam.Principal, agent ManagedAgent) ManagedAgent {
	updated := cloneManagedAgent(agent)
	if err := syncPureEmployeeAgent(ctx, s, owner, &updated); err != nil {
		return agent
	}
	updated.UpdatedBy = owner.SubjectID
	updated.UpdatedAt = s.now()
	updated.HasDraftChanges = true
	saved, err := s.Store.SaveAgent(ctx, updated, agent.Revision)
	if err != nil {
		return agent
	}
	return autoPublishPureEmployeeAgent(ctx, s, owner, saved)
}

func resolveSyncPrincipal(ctx context.Context, s *Service, workspaceID, fallbackUserID string) (iam.Principal, bool) {
	if p, ok := iam.PrincipalFromContext(ctx); ok && p.SubjectID != "" && p.CanWriteWorkspace(workspaceID) {
		return p, true
	}
	uid := strings.TrimSpace(fallbackUserID)
	if uid == "" || strings.HasPrefix(uid, "openapi:") {
		return iam.Principal{}, false
	}
	if s.ResolveActivePrincipal != nil {
		if p, err := s.ResolveActivePrincipal(ctx, uid); err == nil && p.CanWriteWorkspace(workspaceID) {
			return p, true
		}
	}
	return iam.Principal{
		SubjectID:    uid,
		Status:       iam.UserActive,
		WorkspaceIDs: []string{workspaceID},
		Memberships:  []iam.Membership{{WorkspaceID: workspaceID, Role: iam.WorkspaceAdmin}},
	}, true
}

func applySessionTriggerInput(ctx context.Context, agent ManagedAgent, input CreateSessionInput) (context.Context, CreateSessionInput, error) {
	triggerID := strings.TrimSpace(input.TriggerID)
	idx := slices.IndexFunc(agent.Triggers, func(t AgentTrigger) bool { return t.ID == triggerID })
	if idx < 0 {
		return ctx, input, ErrNotFound
	}
	tr := agent.Triggers[idx]
	input.Channel = resolveTriggerChannel(tr, input.Channel)
	input.InitialMessage = buildTriggeredInitialMessage(tr.Prompt, input.InitialMessage, input.EventPayload)
	input.TriggerID = ""
	input.EventPayload = nil
	ctx = WithGroupExecutionOptions(ctx, GroupExecutionOptions{TriggerMode: "scheduled", ScheduleID: tr.ID})
	return ctx, input, nil
}

func resolveTriggerChannel(tr AgentTrigger, explicit string) string {
	if strings.TrimSpace(explicit) != "" {
		return explicit
	}
	if tr.Kind == TriggerKindSchedule {
		return "schedule"
	}
	if tr.Kind == TriggerKindWebhook {
		return "event:" + firstNonEmptyTrimmed(tr.EventTopic, tr.Name)
	}
	return explicit
}

func buildTriggeredInitialMessage(triggerPrompt, explicit string, payload json.RawMessage) string {
	msg := firstNonEmptyTrimmed(explicit, triggerPrompt)
	trimmed := strings.TrimSpace(string(payload))
	if trimmed == "" || trimmed == "null" || trimmed == "{}" {
		return msg
	}
	return strings.TrimSpace(msg + "\n\nEvent payload:\n" + trimmed)
}

func recordTriggerFire(ctx context.Context, s *Service, workspaceID, agentID, triggerID, sessionID string, firedAt time.Time) {
	agent, err := s.Store.GetAgent(ctx, workspaceID, agentID)
	if err != nil {
		return
	}
	idx := slices.IndexFunc(agent.Triggers, func(t AgentTrigger) bool { return t.ID == triggerID })
	if idx < 0 {
		return
	}
	ts := firedAt.UTC()
	agent.Triggers[idx].LastSessionID = sessionID
	agent.Triggers[idx].LastFiredAt = &ts
	agent.UpdatedAt = ts
	_, _ = s.Store.SaveAgent(ctx, agent, agent.Revision)
}

func TriggerDueInMinute(tr AgentTrigger, minuteSlot time.Time) bool {
	if !tr.Enabled || tr.Kind != TriggerKindSchedule {
		return false
	}
	spec, err := automation.ParseCron(strings.TrimSpace(tr.CronExpr))
	if err != nil {
		return false
	}
	loc, err := time.LoadLocation(firstNonEmptyTrimmed(tr.Timezone, "UTC"))
	if err != nil {
		return false
	}
	slot := minuteSlot.UTC().Truncate(time.Minute)
	next, ok := spec.Next(slot.Add(-time.Second), loc)
	return ok && next.UTC().Equal(slot)
}

type allAgentsLister interface {
	ListAllAgents(ctx context.Context) ([]ManagedAgent, error)
}

func evaluateDueWorkspaceTriggers(ctx context.Context, s *Service, workspaceID string, now time.Time) ([]Session, error) {
	if s == nil || s.Store == nil || s.Orch == nil {
		return nil, ErrUnavailable
	}
	agents, err := s.Store.ListAgents(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	return evaluateDueAgentTriggers(ctx, s, agents, now), nil
}

func evaluateAllDueTriggers(ctx context.Context, s *Service, now time.Time) ([]Session, error) {
	if s == nil || s.Store == nil || s.Orch == nil {
		return nil, ErrUnavailable
	}
	lister, ok := s.Store.(allAgentsLister)
	if !ok {
		return nil, nil
	}
	agents, err := lister.ListAllAgents(ctx)
	if err != nil {
		return nil, err
	}
	return evaluateDueAgentTriggers(ctx, s, agents, now), nil
}

func runTriggerScheduler(ctx context.Context, s *Service) {
	if s == nil || s.Store == nil || s.Orch == nil {
		return
	}
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	lastSlot := time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case ts := <-ticker.C:
			lastSlot = advanceTriggerSchedulerSlot(ctx, s, ts, lastSlot)
		}
	}
}

func advanceTriggerSchedulerSlot(ctx context.Context, s *Service, ts, lastSlot time.Time) time.Time {
	slot := ts.UTC().Truncate(time.Minute)
	if slot.Equal(lastSlot) {
		return lastSlot
	}
	if _, err := evaluateAllDueTriggers(ctx, s, slot); err != nil {
		return lastSlot
	}
	return slot
}

func evaluateDueAgentTriggers(ctx context.Context, s *Service, agents []ManagedAgent, now time.Time) []Session {
	slot := now.UTC().Truncate(time.Minute)
	var launched []Session
	for _, agent := range agents {
		launched = append(launched, fireDueTriggersForAgent(ctx, s, agent, slot)...)
	}
	return launched
}

func fireDueTriggersForAgent(ctx context.Context, s *Service, agent ManagedAgent, slot time.Time) []Session {
	actorID := firstNonEmptyTrimmed(agent.UpdatedBy, agent.CreatedBy)
	if actorID == "" || strings.TrimSpace(agent.WorkspaceID) == "" {
		return nil
	}
	var launched []Session
	for _, tr := range agent.Triggers {
		if !TriggerDueInMinute(tr, slot) {
			continue
		}
		sess, err := s.CreateSession(ctx, agent.WorkspaceID, agent.ID, actorID, CreateSessionInput{
			IdempotencyKey: fmt.Sprintf("schedule:%s:%s:%d", agent.ID, tr.ID, slot.Unix()),
			TriggerID:      tr.ID,
		})
		if err == nil {
			launched = append(launched, sess)
		}
	}
	return launched
}
