package autopilot

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/workspacesync"
)

// SessionOrchestrator captures the minimal managed-execution contract required by Autopilot.
type SessionOrchestrator interface {
	SubmitSession(ctx context.Context, spec managed.RunSpec) (managed.RunRecord, error)
	GetRun(ctx context.Context, workspaceID, runID string) (managed.RunRecord, error)
	AppendSessionTurn(ctx context.Context, workspaceID, runID, input string) (managed.RunRecord, error)
	ResolveToolApproval(ctx context.Context, workspaceID, runID, approvalID string, expectedWaitRev uint64, decision managed.ToolApprovalDecision) (managed.RunRecord, bool, error)
	CancelRun(ctx context.Context, workspaceID, runID, reason string) (managed.RunRecord, error)
	Live() *managed.LiveHub
}

// EnvironmentImageResolver 解析工作区环境所绑定的平台运行镜像模板标识与不可变摘要。
type EnvironmentImageResolver func(ctx context.Context, workspaceID, environmentID string) (templateKey, imageDigest string, err error)

// SessionModelResolver & SessionMCPResolver 解析托管 Agent 会话执行器、模型与 MCP 物化配置。
type SessionModelResolver func(ctx context.Context, workspaceID, modelRef string) (runtimeID string, model managed.ModelSpec, err error)
type SessionMCPResolver func(ctx context.Context, workspaceID, actorID, environmentID, sessionID string, bindings []MCPBinding) ([]managed.MCPServerSpec, *managed.ToolPolicySet, error)

// Service implements ManagedAgent lifecycle and stateful multi-turn Session orchestration.
type Service struct {
	Store                           Store
	Orch                            SessionOrchestrator
	IMCipher                        IMCipher
	IMVerifier                      IMVerifier
	ResolvePublicBaseURL            func() string
	OnIMChange                      func()
	ResolveCluster                  func(ctx context.Context, workspaceID string) (string, error)
	EnsureDefaultEnvironment        func(ctx context.Context, p iam.Principal, workspaceID string) (string, error)
	ResolveEnvironmentImage         EnvironmentImageResolver
	ResolveSessionModel             SessionModelResolver
	ResolvePublishedModel           SessionModelResolver
	ResolvePublishedCapability      PublishedCapabilityResolver
	ResolveLegacySkill              func(context.Context, iam.Principal, string, string) (assetlibrary.ResolvedCapability, error)
	GetPublishedAsset               func(context.Context, iam.Principal, string) (assetlibrary.Asset, error)
	GetPublishedMCPPolicy           func(context.Context, string) (assetlibrary.MCPAssetPolicy, error)
	ResolveAuthorizedSessionMCP     AuthorizedSessionMCPResolver
	ValidateWorkspaceEnvironmentMCP func(ctx context.Context, p iam.Principal, workspaceID, environmentID string, ref automation.CapabilityRef) error
	ResolveSkillEnvironment         func(ctx context.Context, p iam.Principal, workspaceID, environmentID string, skills []automation.Capability) (map[string]string, []managed.VaultSecretBinding, error)
	SignSkillDownloads              SkillDownloadSigner
	ResolveActivePrincipal          func(context.Context, string) (iam.Principal, error)
	LoadEmployeeSource              func(context.Context, iam.Principal, string, string) (employee.Instance, error)
	ResolveSessionMCP               SessionMCPResolver
	MountInternalRoutes             func(*http.ServeMux)
	ResolveGroupCollabMCP           func(ctx context.Context, workspaceID, agentID, sessionID, managedRunID string, input CreateSessionInput) (*managed.MCPServerSpec, error)
	MemoryRecall                    func(ctx context.Context, chain store.ReadChain, query string) string
	DefaultClusterID                string
	Now                             func() time.Time
}

func (s *Service) notifyIMChange() {
	if s != nil && s.OnIMChange != nil {
		s.OnIMChange()
	}
}

func (s *Service) now() time.Time {
	if s != nil && s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) requireAgentAccess(p iam.Principal, workspaceID string, write bool) error {
	if p.SubjectID == "" || (p.Status != "" && p.Status != iam.UserActive) || strings.TrimSpace(workspaceID) == "" || !p.CanAccessWorkspace(workspaceID) || (write && !p.CanWriteWorkspace(workspaceID)) {
		return ErrForbidden
	}
	if s == nil || s.Store == nil {
		return ErrUnavailable
	}
	return nil
}

// ListAgents returns all non-deleted Managed Agents in workspaceID.
func (s *Service) ListAgents(ctx context.Context, p iam.Principal, workspaceID string) ([]ManagedAgent, error) {
	if err := s.requireAgentAccess(p, workspaceID, true); err != nil {
		return nil, err
	}
	list, err := s.Store.ListAgents(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	for i := range list {
		s.hydrateIMBindings(ctx, &list[i])
	}
	return list, nil
}

// GetAgent returns one Managed Agent by ID.
func (s *Service) GetAgent(ctx context.Context, p iam.Principal, workspaceID, agentID string) (ManagedAgent, error) {
	if err := s.requireAgentAccess(p, workspaceID, true); err != nil {
		return ManagedAgent{}, err
	}
	agent, err := s.Store.GetAgent(ctx, workspaceID, agentID)
	if err != nil {
		return ManagedAgent{}, err
	}
	s.hydrateIMBindings(ctx, &agent)
	return agent, nil
}

// SaveAgent creates (expectedRevision==0) or updates (expectedRevision>0) a Managed Agent draft.
func (s *Service) SaveAgent(ctx context.Context, p iam.Principal, agent ManagedAgent, expectedRevision uint64) (ManagedAgent, error) {
	if err := s.requireAgentAccess(p, agent.WorkspaceID, true); err != nil {
		return ManagedAgent{}, err
	}
	requestedPureEmployee := agent.SourceMode == SourceModeEmployee && strings.TrimSpace(agent.EmployeeRefID) != ""
	requestedEmployeeID := strings.TrimSpace(agent.EmployeeRefID)
	agent.EmployeeSource = nil
	agent.ImportBaseline = nil
	agent = normalizeDraftSource(agent)
	var existing ManagedAgent
	if expectedRevision > 0 {
		var err error
		existing, err = s.Store.GetAgent(ctx, agent.WorkspaceID, agent.ID)
		if err != nil {
			return ManagedAgent{}, err
		}
		if existing.ImportBaseline != nil && !requestedPureEmployee {
			agent.EmployeeSource = existing.EmployeeSource
			agent.ImportBaseline = existing.ImportBaseline
			if existing.EmployeeSource != nil {
				agent.SourceMode = SourceModeEmployee
				agent.EmployeeRefID = existing.EmployeeSource.EmployeeID
			}
		} else if existing.ImportBaseline != nil && existing.EmployeeSource != nil && existing.EmployeeSource.EmployeeID == requestedEmployeeID {
			agent.EmployeeSource = existing.EmployeeSource
			agent.ImportBaseline = existing.ImportBaseline
			agent.SourceMode = SourceModeEmployee
			agent.EmployeeRefID = existing.EmployeeSource.EmployeeID
		}
	}
	if strings.TrimSpace(agent.EnvironmentID) == "" && s.EnsureDefaultEnvironment != nil {
		if envID, envErr := s.EnsureDefaultEnvironment(ctx, p, agent.WorkspaceID); envErr == nil && strings.TrimSpace(envID) != "" {
			agent.EnvironmentID = strings.TrimSpace(envID)
		}
	}
	isPureEmployeeBinding := requestedPureEmployee && agent.ImportBaseline == nil
	if isPureEmployeeBinding {
		agent.SourceMode = SourceModeEmployee
		agent.EmployeeRefID = requestedEmployeeID
		agent.ImportBaseline = nil
		if err := syncPureEmployeeAgent(ctx, s, p, &agent); err != nil {
			return ManagedAgent{}, err
		}
	}
	normalizeAgentTriggers(&agent, s.now())
	saved, err := s.saveAgent(ctx, p, agent, existing, expectedRevision)
	if err != nil {
		return ManagedAgent{}, err
	}
	if isPureEmployeeBinding {
		return autoPublishPureEmployeeAgent(ctx, s, p, saved), nil
	}
	return saved, nil
}

func normalizeDraftSource(agent ManagedAgent) ManagedAgent {
	agent.SourceMode = SourceModeDirect
	agent.EmployeeRefID = ""
	return agent
}

func (s *Service) saveAgent(ctx context.Context, p iam.Principal, agent, existing ManagedAgent, expectedRevision uint64) (ManagedAgent, error) {
	if err := ValidateManagedAgent(agent); err != nil {
		return ManagedAgent{}, err
	}
	if err := s.validateDraftMCPCredentialModes(ctx, p, agent); err != nil {
		return ManagedAgent{}, err
	}
	now := s.now()
	if strings.TrimSpace(agent.ID) == "" {
		agent.ID = newID("ma")
	}
	if strings.TrimSpace(agent.Slug) == "" {
		agent.Slug = agent.ID
	}
	syncChannelSummary(&agent.Channels)
	if expectedRevision == 0 {
		agent.CreatedBy = p.SubjectID
		agent.CreatedAt = now
		agent.HasDraftChanges = true
	} else {
		agent.CreatedBy = existing.CreatedBy
		agent.CreatedAt = existing.CreatedAt
		agent.PublishedVersion = existing.PublishedVersion
		agent.Channels.IMBindings = slices.Clone(existing.Channels.IMBindings)
		s.hydrateIMBindings(ctx, &agent)
		syncChannelSummary(&agent.Channels)
		agent.HasDraftChanges = true
	}
	agent.UpdatedBy = p.SubjectID
	agent.UpdatedAt = now
	return s.Store.SaveAgent(ctx, agent, expectedRevision)
}

// DeleteAgent soft-deletes a Managed Agent when called by its creator or a workspace/platform admin.
func (s *Service) DeleteAgent(ctx context.Context, p iam.Principal, workspaceID, agentID string) error {
	if err := s.requireAgentAccess(p, workspaceID, true); err != nil {
		return err
	}
	existing, err := s.Store.GetAgent(ctx, workspaceID, agentID)
	if err != nil {
		return err
	}
	if !iam.CanMaintainResourceContext(ctx, p, workspaceID, existing.CreatedBy) {
		return ErrForbidden
	}
	if err := s.refreshMemorySessionUsage(ctx, workspaceID, agentID); err != nil {
		return err
	}
	usage, err := s.Store.listAgentUsage(ctx, workspaceID, agentID)
	if err != nil {
		return err
	}
	if len(usage) > 0 {
		return ErrAgentInUse
	}
	if err := s.cancelIdleAgentRuns(ctx, workspaceID, agentID); err != nil {
		return err
	}
	if err := s.Store.DeleteAgent(ctx, workspaceID, agentID, s.now()); err != nil {
		return err
	}
	s.notifyIMChange()
	return nil
}

func (s *Service) cancelIdleAgentRuns(ctx context.Context, workspaceID, agentID string) error {
	if s.Orch == nil {
		return nil
	}
	runIDs, err := s.Store.listIdleAgentRunIDs(ctx, workspaceID, agentID)
	if err != nil {
		return err
	}
	for _, runID := range runIDs {
		if _, err := s.Orch.CancelRun(ctx, workspaceID, runID, "managed agent deleted"); err != nil && !errors.Is(err, managed.ErrRunNotFound) {
			return err
		}
	}
	if len(runIDs) > 0 {
		return s.refreshMemorySessionUsage(ctx, workspaceID, agentID)
	}
	return nil
}

// PublishAgent freezes the current Managed Agent draft into a sequential immutable ManagedAgentVersion.
func (s *Service) PublishAgent(ctx context.Context, p iam.Principal, workspaceID, agentID string) (ManagedAgentVersion, error) {
	if err := s.requireAgentAccess(p, workspaceID, true); err != nil {
		return ManagedAgentVersion{}, err
	}
	agent, err := s.Store.GetAgent(ctx, workspaceID, agentID)
	if err != nil {
		return ManagedAgentVersion{}, err
	}
	ver, err := s.Store.PublishVersion(ctx, ManagedAgentVersion{
		WorkspaceID: workspaceID,
		AgentID:     agent.ID,
		Digest:      computeAgentDigest(agent),
		Snapshot:    agent,
		PublishedBy: p.SubjectID,
		PublishedAt: s.now(),
	})
	if err == nil && len(agent.Channels.IMBindings) > 0 {
		s.notifyIMChange()
	}
	return ver, err
}

// ListVersions returns all published immutable versions for a Managed Agent.
func (s *Service) ListVersions(ctx context.Context, p iam.Principal, workspaceID, agentID string) ([]ManagedAgentVersion, error) {
	if err := s.requireAgentAccess(p, workspaceID, true); err != nil {
		return nil, err
	}
	if _, err := s.Store.GetAgent(ctx, workspaceID, agentID); err != nil {
		return nil, err
	}
	return s.Store.ListVersions(ctx, workspaceID, agentID)
}

// ResolvePublishedAgent 按 Agent ID（优先）或 Slug 查询已发布的 Managed Agent。
func (s *Service) ResolvePublishedAgent(ctx context.Context, workspaceID, agentRef string) (ManagedAgent, error) {
	if s == nil || s.Store == nil {
		return ManagedAgent{}, ErrUnavailable
	}
	ref := strings.TrimSpace(agentRef)
	if ref == "" {
		return ManagedAgent{}, ErrInvalid
	}
	agent, err := s.Store.GetAgent(ctx, workspaceID, ref)
	if errors.Is(err, ErrNotFound) {
		agent, err = s.Store.GetAgentBySlug(ctx, workspaceID, ref)
	}
	if err != nil {
		return ManagedAgent{}, err
	}
	return agent, nil
}

// GetSession returns one session with live execution status projected from Orchestrator.
func (s *Service) GetSession(ctx context.Context, workspaceID, sessionID string) (Session, []SessionEvent, error) {
	if s == nil || s.Store == nil || s.Orch == nil {
		return Session{}, nil, ErrUnavailable
	}
	sess, err := s.Store.GetSession(ctx, workspaceID, sessionID)
	if err != nil {
		return Session{}, nil, err
	}
	rec, rErr := s.Orch.GetRun(ctx, workspaceID, sess.ManagedRunID)
	if rErr == nil {
		sess = projectSessionFromRun(sess, rec)
	}
	s.hydrateSessionAgentMeta(ctx, workspaceID, &sess)
	events, err := s.Store.ListEvents(ctx, workspaceID, sessionID)
	if err != nil {
		return Session{}, nil, err
	}
	if rErr == nil {
		events = projectSessionEventsFromRun(sess, rec, events)
	}
	return sess, events, nil
}

// ListSessions lists sessions in workspaceID (optionally filtered by agentID) with live status projection.
func (s *Service) ListSessions(ctx context.Context, workspaceID, agentID string) ([]Session, error) {
	if s == nil || s.Store == nil || s.Orch == nil {
		return nil, ErrUnavailable
	}
	list, err := s.Store.ListSessions(ctx, workspaceID, agentID)
	if err != nil {
		return nil, err
	}
	agentMeta := s.loadAgentMetaMap(ctx, workspaceID, list)
	for i := range list {
		if rec, rErr := s.Orch.GetRun(ctx, workspaceID, list[i].ManagedRunID); rErr == nil {
			list[i] = projectSessionFromRun(list[i], rec)
		}
		if ag, ok := agentMeta[list[i].AgentID]; ok {
			applyAgentMeta(&list[i], ag)
		}
	}
	return list, nil
}

// PostSessionEvent appends a user turn, resolves a tool approval, or terminates the session.
func (s *Service) PostSessionEvent(ctx context.Context, workspaceID, sessionID, actorID string, input PostEventInput) (Session, error) {
	if s == nil || s.Store == nil || s.Orch == nil {
		return Session{}, ErrUnavailable
	}
	sess, err := s.Store.GetSession(ctx, workspaceID, sessionID)
	if err != nil {
		return Session{}, err
	}
	if input.Type == "user.message" || input.Type == "tool.approval" {
		if err := s.checkSessionReleaseUsage(ctx, sess, actorID); err != nil {
			return Session{}, err
		}
	}
	switch input.Type {
	case "user.message":
		return s.postUserTurn(ctx, sess, actorID, input)
	case "tool.approval":
		return s.postToolApproval(ctx, sess, actorID, input)
	case "session.terminate":
		return s.postTerminate(ctx, sess, actorID, input.Reason)
	default:
		return Session{}, ErrInvalid
	}
}

func (s *Service) postUserTurn(ctx context.Context, sess Session, actorID string, input PostEventInput) (Session, error) {
	if strings.TrimSpace(input.Text) == "" {
		return Session{}, ErrInvalid
	}
	persistCompletedTurnEvent(ctx, s, sess)
	var rec managed.RunRecord
	var err error
	if stager, ok := s.Orch.(SessionInputFileStager); ok && len(input.Attachments) > 0 {
		scope := workspacesync.TenantScope{OrgID: iam.DefaultOrganizationID, WorkspaceID: sess.WorkspaceID, UserID: sess.ID}
		refs, stageErr := s.stageSessionAttachments(ctx, scope, input.Attachments)
		if stageErr != nil {
			return Session{}, stageErr
		}
		rec, err = stager.AppendSessionTurnWithFiles(ctx, sess.WorkspaceID, sess.ManagedRunID, input.Text, refs)
	} else {
		rec, err = s.Orch.AppendSessionTurn(ctx, sess.WorkspaceID, sess.ManagedRunID, input.Text)
	}
	if err != nil {
		return Session{}, mapManagedSessionErr(err)
	}
	_, _ = s.Store.AppendEvent(ctx, sess.WorkspaceID, SessionEvent{
		ID: newID("evt"), SessionID: sess.ID, Kind: "user.message", ActorID: actorID,
		Payload: mustJSON(map[string]string{"text": input.Text}), CreatedAt: s.now(),
	})
	out := projectSessionFromRun(sess, rec)
	s.hydrateSessionAgentMeta(ctx, sess.WorkspaceID, &out)
	return out, nil
}

func (s *Service) hydrateSessionAgentMeta(ctx context.Context, workspaceID string, sess *Session) {
	if sess == nil || (sess.AgentName != "" && sess.Model != "") {
		return
	}
	if ag, err := s.Store.GetAgent(ctx, workspaceID, sess.AgentID); err == nil {
		applyAgentMeta(sess, ag)
	}
}

func (s *Service) loadAgentMetaMap(ctx context.Context, workspaceID string, list []Session) map[string]ManagedAgent {
	needsMeta := false
	for _, item := range list {
		if item.AgentName == "" || item.Model == "" {
			needsMeta = true
			break
		}
	}
	if !needsMeta {
		return nil
	}
	agents, err := s.Store.ListAgents(ctx, workspaceID)
	if err != nil {
		return nil
	}
	out := make(map[string]ManagedAgent, len(agents))
	for _, ag := range agents {
		out[ag.ID] = ag
	}
	return out
}

func applyAgentMeta(sess *Session, ag ManagedAgent) {
	if sess.AgentName == "" {
		sess.AgentName = strings.TrimSpace(ag.Name)
	}
	if sess.Model == "" {
		sess.Model = strings.TrimSpace(ag.Model)
	}
}

func (s *Service) postToolApproval(ctx context.Context, sess Session, actorID string, input PostEventInput) (Session, error) {
	if strings.TrimSpace(input.ApprovalID) == "" || input.Approved == nil {
		return Session{}, ErrInvalid
	}
	rec, won, err := s.Orch.ResolveToolApproval(ctx, sess.WorkspaceID, sess.ManagedRunID, input.ApprovalID, input.ExpectedWaitRevision, managed.ToolApprovalDecision{
		ApprovalID: input.ApprovalID,
		Approved:   *input.Approved,
		ActorID:    actorID,
		Channel:    "api",
		Reason:     strings.TrimSpace(input.Reason),
		ResolvedAt: s.now(),
	})
	if err != nil {
		return Session{}, mapManagedSessionErr(err)
	}
	if !won {
		return Session{}, ErrConflict
	}
	_, _ = s.Store.AppendEvent(ctx, sess.WorkspaceID, SessionEvent{
		ID: newID("evt"), SessionID: sess.ID, Kind: "tool.approval_resolved", ActorID: actorID,
		Payload: mustJSON(map[string]any{"approvalId": input.ApprovalID, "approved": *input.Approved, "reason": input.Reason}), CreatedAt: s.now(),
	})
	return projectSessionFromRun(sess, rec), nil
}

func (s *Service) postTerminate(ctx context.Context, sess Session, actorID, reason string) (Session, error) {
	if strings.TrimSpace(reason) == "" {
		reason = "terminated by caller"
	}
	persistCompletedTurnEvent(ctx, s, sess)
	rec, err := s.Orch.CancelRun(ctx, sess.WorkspaceID, sess.ManagedRunID, reason)
	if err != nil {
		return Session{}, mapManagedSessionErr(err)
	}
	_, _ = s.Store.AppendEvent(ctx, sess.WorkspaceID, SessionEvent{
		ID: newID("evt"), SessionID: sess.ID, Kind: "session.terminated", ActorID: actorID,
		Payload: mustJSON(map[string]string{"reason": reason}), CreatedAt: s.now(),
	})
	return projectSessionFromRun(sess, rec), nil
}

// SubscribeSession returns a live event subscription bound to the backing ManagedRun's LiveHub.
func (s *Service) SubscribeSession(ctx context.Context, workspaceID, sessionID string, afterSeq uint64) (SessionSubscription, error) {
	if s == nil || s.Store == nil || s.Orch == nil {
		return SessionSubscription{}, ErrUnavailable
	}
	sess, err := s.Store.GetSession(ctx, workspaceID, sessionID)
	if err != nil {
		return SessionSubscription{}, err
	}
	if rec, rErr := s.Orch.GetRun(ctx, workspaceID, sess.ManagedRunID); rErr == nil {
		sess = projectSessionFromRun(sess, rec)
	}
	hub := s.Orch.Live()
	if hub == nil {
		return SessionSubscription{}, ErrUnavailable
	}
	ch, cancel := hub.Subscribe(ctx, workspaceID, sess.ManagedRunID, afterSeq)
	return SessionSubscription{Snapshot: sess, Events: ch, Cancel: cancel}, nil
}
