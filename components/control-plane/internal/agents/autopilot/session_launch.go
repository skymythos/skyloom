package autopilot

import (
	"context"
	"errors"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/workspacesync"
)

const (
	sessionWorkDir            = "/workspace/session"
	defaultSessionModelKeyEnv = "FUSION_MODEL_API_KEY"
)

type SessionInputFileStager interface {
	StageWorkspaceInputFiles(ctx context.Context, scope workspacesync.TenantScope, files []managed.WorkspaceInputFile) ([]managed.WorkspaceInputFileRef, error)
	AppendSessionTurnWithFiles(ctx context.Context, workspaceID, runID, input string, files []managed.WorkspaceInputFileRef) (managed.RunRecord, error)
}

func (s *Service) stageSessionAttachments(ctx context.Context, scope workspacesync.TenantScope, attachments []SessionInputAttachment) ([]managed.WorkspaceInputFileRef, error) {
	if len(attachments) == 0 {
		return nil, nil
	}
	stager, ok := s.Orch.(SessionInputFileStager)
	if !ok {
		return nil, nil
	}
	files := make([]managed.WorkspaceInputFile, 0, len(attachments))
	for _, a := range attachments {
		if strings.TrimSpace(a.RelPath) == "" || len(a.Data) == 0 {
			continue
		}
		files = append(files, managed.WorkspaceInputFile{RelPath: a.RelPath, Data: a.Data})
	}
	if len(files) == 0 {
		return nil, nil
	}
	return stager.StageWorkspaceInputFiles(ctx, scope, files)
}

func (s *Service) prepareSessionLaunch(ctx context.Context, workspaceID string, agent ManagedAgent, actorID string, input CreateSessionInput) (ManagedAgentVersion, string, managed.RunSpec, error) {
	ver, err := s.resolvePublishVersion(ctx, workspaceID, agent.ID, input.AgentVersion)
	if err != nil {
		return ManagedAgentVersion{}, "", managed.RunSpec{}, err
	}
	clusterID, templateKey, imageDigest, err := s.resolveExecutionTarget(ctx, workspaceID, ver.Snapshot.EnvironmentID)
	if err != nil {
		return ManagedAgentVersion{}, "", managed.RunSpec{}, err
	}
	runtimeID, modelSpec, err := s.resolveBoundSessionModel(ctx, ver, templateKey, imageDigest)
	if err != nil {
		return ManagedAgentVersion{}, "", managed.RunSpec{}, err
	}
	sessionID := newID("sess")
	spec := buildSessionRunSpec(workspaceID, sessionID, newID("mrun"), clusterID, templateKey, imageDigest, runtimeID, actorID, modelSpec, ver.Snapshot, input.InitialMessage)
	if (IsUnattendedScheduledContext(ctx) || isOpenExternalGroupContext(ctx)) && len(spec.Nodes) > 0 {
		spec.Nodes[0].ToolPolicies = DowngradeAskPoliciesToDeny(spec.Nodes[0].ToolPolicies)
	}
	applySessionMemoryFirewall(&spec, ver.Snapshot, sessionID, actorID, input)
	ctx = withSessionBotContext(ctx, sessionBotContext{
		agentID:     ver.AgentID,
		channel:     input.Channel,
		actorID:     actorID,
		callerID:    input.CallerID,
		isMultiUser: input.IsMultiUser,
		audienceID:  input.AudienceID,
	})
	if strings.TrimSpace(ver.Snapshot.EmployeeRefID) != "" {
		ctx = artifactruntime.WithEmployeeID(ctx, ver.Snapshot.EmployeeRefID)
	}
	if err := s.materializeBoundSession(ctx, &spec, ver, actorID, sessionID, input); err != nil {
		return ManagedAgentVersion{}, "", managed.RunSpec{}, err
	}
	if len(input.Attachments) > 0 && spec.WorkspaceScope != nil {
		refs, stageErr := s.stageSessionAttachments(ctx, *spec.WorkspaceScope, input.Attachments)
		if stageErr != nil {
			return ManagedAgentVersion{}, "", managed.RunSpec{}, stageErr
		}
		spec.InitialInputFiles = refs
	}
	s.injectSessionMemory(ctx, &spec, ver.Snapshot, sessionID, actorID, input)
	return ver, imageDigest, spec, nil
}

func (s *Service) resolveBoundSessionModel(ctx context.Context, ver ManagedAgentVersion, templateKey, imageDigest string) (string, managed.ModelSpec, error) {
	if ver.ExecutionSpec == nil {
		return s.resolveSessionExecution(ctx, ver.WorkspaceID, ver.Snapshot)
	}
	frozen := *ver.ExecutionSpec
	if frozen.Schema != publishedExecutionSchema || publicationDigest(frozen) != ver.ExecutionDigest ||
		templateKey != frozen.ImageTemplateID || imageDigest != frozen.ImageDigest {
		return "", managed.ModelSpec{}, ErrReleaseUnavailable
	}
	model, err := s.resolveReleaseResources(ctx, ver.WorkspaceID, frozen)
	model.Instructions = frozen.Instructions
	return frozen.Runtime, model, err
}

func (s *Service) materializeBoundSession(ctx context.Context, spec *managed.RunSpec, ver ManagedAgentVersion, actorID, sessionID string, input CreateSessionInput) error {
	if ver.ExecutionSpec == nil {
		if err := s.applyLegacySessionMCP(ctx, ver, actorID, sessionID, spec); err != nil {
			return err
		}
		return s.attachGroupCollabMCP(ctx, ver.WorkspaceID, ver.AgentID, sessionID, spec, input)
	}
	if err := s.applySessionSkillPackages(ctx, ver, actorID, spec); err != nil {
		return err
	}
	spec.Nodes[0].Prompt = strings.TrimSpace(input.InitialMessage)
	if spec.Nodes[0].Prompt == "" {
		spec.Nodes[0].Prompt = "Managed session ready."
	}
	if err := s.applyPublishedMCP(ctx, ver, actorID, sessionID, spec); err != nil {
		return err
	}
	return s.attachGroupCollabMCP(ctx, ver.WorkspaceID, ver.AgentID, sessionID, spec, input)
}

func (s *Service) attachGroupCollabMCP(ctx context.Context, workspaceID, agentID, sessionID string, spec *managed.RunSpec, input CreateSessionInput) error {
	if s == nil || s.ResolveGroupCollabMCP == nil || !input.IsMultiUser || spec == nil || len(spec.Nodes) == 0 {
		return nil
	}
	srv, err := s.ResolveGroupCollabMCP(ctx, workspaceID, agentID, sessionID, spec.RunID, input)
	if err != nil {
		return err
	}
	if srv == nil {
		return nil
	}
	if spec.Nodes[0].Materialize == nil {
		spec.Nodes[0].Materialize = &managed.NodeMaterializationSpec{}
	}
	spec.Nodes[0].Materialize.MCPServers = append(spec.Nodes[0].Materialize.MCPServers, *srv)
	return nil
}

func applySessionMemoryFirewall(spec *managed.RunSpec, snap ManagedAgent, sessionID, actorID string, input CreateSessionInput) {
	if spec == nil {
		return
	}
	isExternal := isExternalIMChannel(input.Channel)
	caller := firstNonEmptyTrimmed(input.CallerID, actorID)
	convID := firstNonEmptyTrimmed(input.AudienceID, sessionID)
	scopeIn := ResolveMemoryScopeInput(snap, caller, convID, isExternal, input.IsMultiUser)
	spec.MemoryScopeKind = scopeIn.Kind
	spec.MemorySharedOwner = scopeIn.SharedOwner
	spec.IncludePersonalMem = scopeIn.IncludePersonalBase
	spec.IsExternalIM = scopeIn.IsExternalIM
	spec.IsMultiUserSession = scopeIn.IsMultiUserSession
	spec.AudienceID = scopeIn.AudienceID
	switch {
	case scopeIn.IsMultiUserSession:
		spec.AudienceKind = managed.MemoryAudienceIMGroup
	case scopeIn.IsExternalIM:
		spec.AudienceKind = managed.MemoryAudienceIMDirect
	default:
		spec.AudienceKind = managed.MemoryAudiencePersonal
	}
}

func (s *Service) injectSessionMemory(ctx context.Context, spec *managed.RunSpec, snap ManagedAgent, sessionID, actorID string, input CreateSessionInput) {
	if s == nil || s.MemoryRecall == nil || len(spec.Nodes) == 0 {
		return
	}
	caller := firstNonEmptyTrimmed(input.CallerID, actorID)
	convID := firstNonEmptyTrimmed(input.AudienceID, sessionID)
	chain := ResolveMemoryChain(snap, caller, convID, isExternalIMChannel(input.Channel), input.IsMultiUser)
	mem := strings.TrimSpace(s.MemoryRecall(ctx, chain, input.InitialMessage))
	if mem != "" {
		spec.Nodes[0].Prompt = mem + "\n\n" + spec.Nodes[0].Prompt
	}
}

func isExternalIMChannel(channel string) bool {
	ch := strings.ToLower(strings.TrimSpace(channel))
	return ch != "" && ch != "console" && ch != "web" && ch != "openapi"
}

func defaultChannelName(channel string) string {
	trimmed := strings.TrimSpace(channel)
	if trimmed == "" {
		return "openapi"
	}
	return trimmed
}

func (s *Service) resolveExecutionTarget(ctx context.Context, workspaceID, environmentID string) (string, string, string, error) {
	clusterID, err := s.resolveTargetCluster(ctx, workspaceID)
	if err != nil {
		return "", "", "", err
	}
	envID := strings.TrimSpace(environmentID)
	if envID == "" || s.ResolveEnvironmentImage == nil {
		return clusterID, "", "", nil
	}
	templateKey, imageDigest, err := s.ResolveEnvironmentImage(ctx, workspaceID, envID)
	if err != nil {
		return "", "", "", err
	}
	return clusterID, templateKey, imageDigest, nil
}

func (s *Service) resolveSessionExecution(ctx context.Context, workspaceID string, snap ManagedAgent) (string, managed.ModelSpec, error) {
	var runtimeID string
	var model managed.ModelSpec
	if s.ResolveSessionModel != nil {
		var err error
		runtimeID, model, err = s.ResolveSessionModel(ctx, workspaceID, snap.Model)
		if err != nil {
			return "", managed.ModelSpec{}, err
		}
	}
	runtimeID = resolveEffectiveSessionRuntimeID(runtimeID, model)
	model.RuntimeID = runtimeID
	if model.APIKey != "" && strings.TrimSpace(model.APIKeyEnv) == "" {
		model.APIKeyEnv = defaultSessionModelKeyEnv
	}
	if strings.TrimSpace(model.Instructions) == "" {
		model.Instructions = buildSessionInstructions(snap)
	}
	return runtimeID, model, nil
}

func resolveEffectiveSessionRuntimeID(runtimeID string, model managed.ModelSpec) string {
	if trimmed := strings.TrimSpace(runtimeID); trimmed != "" {
		return trimmed
	}
	if trimmed := strings.TrimSpace(model.RuntimeID); trimmed != "" {
		return trimmed
	}
	if proto := strings.TrimSpace(model.Protocol); proto != "" {
		if def, ok := agentruntime.Default(proto); ok {
			return def.RuntimeID
		}
	}
	return agentruntime.DefaultTaskRuntimeID
}

func buildSessionRunSpec(workspaceID, sessionID, runID, clusterID, templateKey, imageDigest, runtimeID, actorID string, model managed.ModelSpec, snap ManagedAgent, initialMessage string) managed.RunSpec {
	title := summarizeSessionMessage(initialMessage)
	if title == "" {
		title = strings.TrimSpace(snap.Name)
	}
	return managed.RunSpec{
		WorkspaceID: workspaceID,
		RunID:       runID,
		Domain:      managed.DomainSession,
		Title:       title,
		AgentID:     snap.ID,
		AgentName:   snap.Name,
		ActorUserID: strings.TrimSpace(actorID),
		ClusterID:   clusterID,
		TemplateKey: templateKey,
		ImageDigest: imageDigest,
		WorkspaceScope: &workspacesync.TenantScope{
			OrgID:       iam.DefaultOrganizationID,
			WorkspaceID: workspaceID,
			UserID:      sessionID,
		},
		Session: snap.SessionSpec,
		Nodes: []managed.NodeSpec{{
			ID:           "agent",
			WorkDir:      sessionWorkDir,
			RuntimeID:    runtimeID,
			Prompt:       buildSessionPrompt(snap, initialMessage),
			Model:        model,
			ToolPolicies: mergeToolPolicies(snap.MCPBindings),
		}},
	}
}

func (s *Service) resolvePublishVersion(ctx context.Context, workspaceID, agentID string, requested int) (ManagedAgentVersion, error) {
	var ver ManagedAgentVersion
	var err error
	if requested > 0 {
		ver, err = s.Store.GetVersion(ctx, workspaceID, agentID, requested)
	} else {
		ver, err = s.Store.LatestVersion(ctx, workspaceID, agentID)
	}
	if errors.Is(err, ErrNotFound) {
		return ManagedAgentVersion{}, ErrUnpublished
	}
	if err != nil {
		return ManagedAgentVersion{}, err
	}
	if err := s.requireVersionAvailability(ctx, workspaceID, agentID, ver.Version, true); err != nil {
		return ManagedAgentVersion{}, err
	}
	return ver, nil
}

func (s *Service) resolveTargetCluster(ctx context.Context, workspaceID string) (string, error) {
	if s.ResolveCluster != nil {
		if cid, err := s.ResolveCluster(ctx, workspaceID); err != nil {
			return "", ErrUnavailable
		} else if strings.TrimSpace(cid) != "" {
			return strings.TrimSpace(cid), nil
		}
	}
	if strings.TrimSpace(s.DefaultClusterID) != "" {
		return strings.TrimSpace(s.DefaultClusterID), nil
	}
	return "default", nil
}

func (s *Service) applyLegacySessionMCP(ctx context.Context, ver ManagedAgentVersion, actorID, sessionID string, spec *managed.RunSpec) error {
	snap := ver.Snapshot
	if len(snap.MCPBindings) == 0 {
		return nil
	}
	if _, ok := iam.PrincipalFromContext(ctx); !ok {
		if caller, err := sessionReleasePrincipal(ctx, ver.WorkspaceID, actorID); err == nil && strings.TrimSpace(caller.SubjectID) != "" {
			ctx = iam.WithPrincipal(ctx, caller)
		}
	}
	snap.MCPBindings = s.normalizeLegacySnapshotMCPBindings(ctx, ver.WorkspaceID, actorID, snap.MCPBindings)
	ctx, botScope, err := s.prepareSessionBotMCPContext(ctx, ver.WorkspaceID, snap.MCPBindings)
	if err != nil {
		return err
	}
	if botScope != nil {
		ctx = withLarkCallerScope(ctx, botScope)
	}
	return applySessionMCPResolution(ctx, s.ResolveSessionMCP, ver.WorkspaceID, actorID, sessionID, snap, spec)
}

func (s *Service) normalizeLegacySnapshotMCPBindings(ctx context.Context, workspaceID, actorID string, bindings []MCPBinding) []MCPBinding {
	if s == nil || s.ResolvePublishedCapability == nil || len(bindings) == 0 {
		return bindings
	}
	caller, err := sessionReleasePrincipal(ctx, workspaceID, actorID)
	if err != nil {
		caller = sessionMCPPrincipal(workspaceID, actorID)
	}
	normalized := make([]MCPBinding, len(bindings))
	copy(normalized, bindings)
	for i := range normalized {
		ref, refErr := s.publishedMCPRef(ctx, caller, normalized[i])
		if refErr != nil {
			continue
		}
		resolved, resolveErr := s.resolveExactPublishedMCP(ctx, caller, workspaceID, ref)
		if resolveErr != nil {
			continue
		}
		if requiresBotMCPCredentialMode(resolved) {
			normalized[i].CredentialMode = CredentialModeBot
		} else if normalized[i].CredentialMode != CredentialModeOBO && requiresOBOMCPCredentialMode(resolved) {
			normalized[i].CredentialMode = CredentialModeOBO
		}
	}
	return normalized
}
