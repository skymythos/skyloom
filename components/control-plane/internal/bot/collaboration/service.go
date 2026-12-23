package collaboration

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/google/uuid"
)

func (s *Service) SetInvoker(invoker Invoker) error {
	if s == nil || invoker == nil {
		return ErrInvalid
	}
	s.invoker = invoker
	return nil
}

func (s *Service) ListCredentialStatuses(ctx context.Context, principal identity.Principal, workspaceID, assetID string) ([]CredentialStatus, error) {
	return listCredentialStatuses(ctx, s, principal, workspaceID, assetID)
}

func (s *Service) SaveCredential(ctx context.Context, principal identity.Principal, request SaveCredentialRequest) (CredentialStatus, error) {
	return saveCredential(ctx, s, principal, request)
}

func (s *Service) DeleteCredential(ctx context.Context, principal identity.Principal, request DeleteCredentialRequest) error {
	return deleteCredential(ctx, s, principal, request)
}

func (s *Service) ResolveCredential(ctx context.Context, principal identity.Principal, lock AgentLock) (ResolvedCredential, error) {
	return resolveCredential(ctx, s, principal, lock)
}

// RecommendByUser records a user's explicit Agent Hub choice as pending. It
// deliberately does not create a Session; confirmation remains a second act.
func (s *Service) RecommendByUser(ctx context.Context, principal identity.Principal, request RecommendRequest) (Recommendation, error) {
	request.TurnID = ""
	if request.TemporaryAgent != nil {
		return s.recommendTemporary(ctx, principal, request)
	}
	return s.recommend(ctx, principal, request, RecommendationByUser)
}

// RecommendByMainAgent is the only model-callable recruitment operation.
// Role Agent runtimes never receive this capability.
func (s *Service) RecommendByMainAgent(ctx context.Context, principal identity.Principal, request RecommendRequest) (Recommendation, error) {
	request.TurnID = strings.TrimSpace(request.TurnID)
	if request.TurnID == "" || request.TemporaryAgent != nil {
		return Recommendation{}, ErrInvalid
	}
	return s.recommend(ctx, principal, request, RecommendationByMainAgent)
}

func (s *Service) recommend(ctx context.Context, principal identity.Principal, request RecommendRequest, source RecommendationSource) (Recommendation, error) {
	request.WorkspaceID = strings.TrimSpace(request.WorkspaceID)
	request.ConversationID = strings.TrimSpace(request.ConversationID)
	request.AssetID = strings.TrimSpace(request.AssetID)
	request.ReleaseVersion = strings.TrimSpace(strings.TrimPrefix(request.ReleaseVersion, "v"))
	request.Reason = strings.TrimSpace(request.Reason)
	request.IdempotencyKey = strings.TrimSpace(request.IdempotencyKey)
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return Recommendation{}, ErrForbidden
	}
	if request.ConversationID == "" || request.AssetID == "" || request.Reason == "" || len(request.Reason) > maxReasonLength || request.IdempotencyKey == "" {
		return Recommendation{}, ErrInvalid
	}
	if existing, err := s.repository.FindRecommendationByKey(ctx, principal.SubjectID, request.WorkspaceID, request.IdempotencyKey); err == nil {
		if existing.ConversationID != request.ConversationID || existing.TurnID != request.TurnID || existing.Source != source || existing.Reason != request.Reason || existing.Agent.AssetID != request.AssetID || request.ReleaseVersion != "" && existing.Agent.ReleaseVersion != request.ReleaseVersion {
			return Recommendation{}, ErrConflict
		}
		return existing, nil
	} else if !errors.Is(err, ErrNotFound) {
		return Recommendation{}, err
	}
	if err := s.conversations.AuthorizeRoleAgentConversation(ctx, principal, request.WorkspaceID, request.ConversationID); err != nil {
		return Recommendation{}, err
	}
	lock, err := s.recommendAgentLock(ctx, principal, request)
	if err != nil {
		return Recommendation{}, err
	}
	// Hub 只产生托管角色的新推荐；历史推荐幂等回放和已加入会话仍使用原锁。
	if lock.ExecutionKind != assetlibrary.AgentExecutionManagedRole {
		return Recommendation{}, ErrAgentUnavailable
	}
	lock.WorkspaceID = request.WorkspaceID
	now := s.now().UTC()
	value := Recommendation{
		ID: uuid.NewString(), ConversationID: request.ConversationID, WorkspaceID: request.WorkspaceID, UserID: principal.SubjectID,
		TurnID: request.TurnID, Source: source, Reason: request.Reason, Agent: lock, Status: RecommendationPending,
		Revision: 1, IdempotencyKey: request.IdempotencyKey, CreatedAt: now, UpdatedAt: now,
	}
	data, _ := json.Marshal(map[string]string{"assetId": lock.AssetID, "releaseId": lock.ReleaseID, "source": string(source)})
	event := Event{ID: uuid.NewString(), ConversationID: value.ConversationID, RecommendationID: value.ID, TurnID: value.TurnID, Type: EventRecommended, ActorUserID: principal.SubjectID, Data: data, OccurredAt: now}
	return s.repository.CreateRecommendation(ctx, value, event)
}

func (s *Service) Decide(ctx context.Context, principal identity.Principal, request DecisionRequest) (Recommendation, *Session, error) {
	ctx = identity.WithPrincipal(ctx, principal)
	request.WorkspaceID = strings.TrimSpace(request.WorkspaceID)
	request.ConversationID = strings.TrimSpace(request.ConversationID)
	request.RecommendationID = strings.TrimSpace(request.RecommendationID)
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return Recommendation{}, nil, ErrForbidden
	}
	if request.ConversationID == "" || request.RecommendationID == "" || request.ExpectedRevision == 0 || (request.Decision != RecommendationConfirmed && request.Decision != RecommendationDismissed) {
		return Recommendation{}, nil, ErrInvalid
	}
	if err := s.conversations.AuthorizeRoleAgentConversation(ctx, principal, request.WorkspaceID, request.ConversationID); err != nil {
		return Recommendation{}, nil, err
	}
	current, err := s.repository.GetRecommendation(ctx, request.RecommendationID)
	if err != nil {
		return Recommendation{}, nil, err
	}
	if current.UserID != principal.SubjectID || current.WorkspaceID != request.WorkspaceID || current.ConversationID != request.ConversationID {
		return Recommendation{}, nil, ErrForbidden
	}
	if current.Revision != request.ExpectedRevision {
		return Recommendation{}, nil, ErrConflict
	}
	var configuredLock = cloneAgentLock(current.Agent)
	if request.Decision == RecommendationConfirmed && current.Agent.IdentitySource == "employee" {
		if _, _, err := s.employeeSnapshot(ctx, principal, request.WorkspaceID, current.Agent.AssetID, current.Agent.ReleaseID); err != nil {
			return Recommendation{}, nil, err
		}
	}
	if request.Decision == RecommendationConfirmed && current.Agent.AssetID != "" && current.Agent.IdentitySource != "employee" {
		asset, activeErr := s.marketplace.Get(ctx, principal, current.Agent.AssetID)
		if activeErr != nil || asset.Status != assetlibrary.StatusActive {
			return Recommendation{}, nil, ErrAgentUnavailable
		}
		activeRelease := false
		for _, release := range asset.Releases {
			if release.ID == current.Agent.ReleaseID && release.Version == current.Agent.ReleaseVersion {
				activeRelease = true
				break
			}
		}
		if !activeRelease {
			return Recommendation{}, nil, ErrAgentUnavailable
		}
	}
	if request.Decision == RecommendationConfirmed && request.ArtifactConfiguration != nil {
		selection := request.ArtifactConfiguration
		if len(selection.Artifacts) != 1 || selection.Artifacts[0].Kind != "agent" || selection.Artifacts[0].ID != current.Agent.AssetID || selection.Artifacts[0].Version != current.Agent.ReleaseVersion || s.configurationResolver == nil {
			return Recommendation{}, nil, ErrInvalid
		}
		payload, resolveErr := s.configurationResolver.ResolveRuntime(ctx, principal, current.WorkspaceID, "role-agent:"+current.ID, selection)
		if resolveErr != nil {
			return Recommendation{}, nil, resolveErr
		}
		if len(payload.Configurations) != 1 || ValidateRuntimeConfiguration(payload.Configurations[0].Content) != nil {
			return Recommendation{}, nil, ErrInvalid
		}
		config, _ := ParseRuntimeConfiguration(payload.Configurations[0].Content)
		if _, resolveURLerr := resolveInterfaceURL(configuredLock.InterfaceURL, config); resolveURLerr != nil {
			return Recommendation{}, nil, resolveURLerr
		}
		configuredLock.ArtifactConfiguration = cloneConfigurationSelection(selection)
		configuredLock.ConfigurationSnapshots = payload.Snapshots()
	}
	now := s.now().UTC()
	var session Session
	eventType := EventDismissed
	if request.Decision == RecommendationConfirmed {
		if strings.Contains(configuredLock.InterfaceURL, "{{") && configuredLock.ArtifactConfiguration == nil {
			return Recommendation{}, nil, ErrInvalid
		}
		executionBinding, bindErr := s.memberExecutionBinding(ctx, principal, current.WorkspaceID, configuredLock, request.ExecutionBinding)
		if bindErr != nil {
			return Recommendation{}, nil, bindErr
		}
		if executionBinding != nil {
			b := *executionBinding
			if configuredLock.ExecutionKind != assetlibrary.AgentExecutionManagedRole || !b.Valid() || s.validateExecutionBinding == nil {
				return Recommendation{}, nil, ErrInvalid
			}
			if err := s.validateExecutionBinding(ctx, principal, current.WorkspaceID, b); err != nil {
				return Recommendation{}, nil, err
			}
		}
		if configuredLock.IdentitySource == "temporary" && executionBinding == nil {
			return Recommendation{}, nil, ErrInvalid
		}
		eventType = EventConfirmed
		session = Session{
			ID: uuid.NewString(), RecommendationID: current.ID, ConversationID: current.ConversationID,
			WorkspaceID: current.WorkspaceID, UserID: current.UserID, Agent: configuredLock, ExecutionBinding: cloneExecutionBinding(executionBinding),
			Status: SessionReady, Revision: 1, CreatedAt: now, UpdatedAt: now,
		}
	}
	data, _ := json.Marshal(map[string]string{"decision": string(request.Decision), "releaseId": current.Agent.ReleaseID})
	event := Event{ID: uuid.NewString(), ConversationID: current.ConversationID, RecommendationID: current.ID, SessionID: session.ID, Type: eventType, ActorUserID: principal.SubjectID, Data: data, OccurredAt: now}
	return s.repository.DecideRecommendation(ctx, current.ID, principal.SubjectID, request.ExpectedRevision, request.Decision, session, event)
}

func (s *Service) List(ctx context.Context, principal identity.Principal, workspaceID, conversationID string) (ConversationState, error) {
	workspaceID, conversationID = strings.TrimSpace(workspaceID), strings.TrimSpace(conversationID)
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(workspaceID) {
		return ConversationState{}, ErrForbidden
	}
	if conversationID == "" {
		return ConversationState{}, ErrInvalid
	}
	if err := s.conversations.AuthorizeRoleAgentConversation(ctx, principal, workspaceID, conversationID); err != nil {
		return ConversationState{}, err
	}
	return s.repository.ListConversation(ctx, principal.SubjectID, workspaceID, conversationID)
}

// PublishedManagedRole 从当前主体可见的发布物恢复托管角色锁。
// 摘要和版本以发布为准，不接受调用方自行声明的 digest。
func (s *Service) PublishedManagedRole(ctx context.Context, principal identity.Principal, workspaceID, assetID, version string) (AgentLock, error) {
	workspaceID, assetID, version = strings.TrimSpace(workspaceID), strings.TrimSpace(assetID), strings.TrimSpace(version)
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(workspaceID) {
		return AgentLock{}, ErrForbidden
	}
	if assetID == "" {
		return AgentLock{}, ErrInvalid
	}
	if lock, found, err := s.employeeLock(ctx, principal, workspaceID, assetID); found || err != nil {
		return lock, err
	}
	requests := []assetlibrary.ListRequest{

		{Scope: assetlibrary.ScopeWorkspace, Kind: assetlibrary.KindAgent, WorkspaceID: workspaceID},
		{Scope: assetlibrary.ScopePublic, Kind: assetlibrary.KindAgent},
	}
	for _, request := range requests {
		assets, err := s.marketplace.List(ctx, principal, request)
		if err != nil {
			return AgentLock{}, err
		}
		for _, asset := range assets {
			if asset.ID != assetID || asset.LatestVersion == "" {
				continue
			}
			lock, err := s.lockAgentRelease(ctx, principal, workspaceID, asset, version)
			if err != nil {
				return AgentLock{}, err
			}
			if lock.ExecutionKind != assetlibrary.AgentExecutionManagedRole {
				return AgentLock{}, ErrForbidden
			}
			return lock, nil
		}
	}
	return AgentLock{}, ErrAgentUnavailable
}

// PublishedManagedRelease 按开始招募时冻结的 ReleaseID 找回原发布。
// 找不到该发布时失败，不能改用当前最新版本。
func (s *Service) PublishedManagedRelease(ctx context.Context, principal identity.Principal, workspaceID, assetID, releaseID string) (AgentLock, error) {
	workspaceID, assetID, releaseID = strings.TrimSpace(workspaceID), strings.TrimSpace(assetID), strings.TrimSpace(releaseID)
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(workspaceID) {
		return AgentLock{}, ErrForbidden
	}
	if assetID == "" || releaseID == "" {
		return AgentLock{}, ErrInvalid
	}
	if lock, found, err := s.employeeSnapshot(ctx, principal, workspaceID, assetID, releaseID); found || err != nil {
		return lock, err
	}
	requests := []assetlibrary.ListRequest{

		{Scope: assetlibrary.ScopeWorkspace, Kind: assetlibrary.KindAgent, WorkspaceID: workspaceID},
		{Scope: assetlibrary.ScopePublic, Kind: assetlibrary.KindAgent},
	}
	for _, request := range requests {
		assets, err := s.marketplace.List(ctx, principal, request)
		if err != nil {
			return AgentLock{}, err
		}
		for _, asset := range assets {
			if asset.ID != assetID {
				continue
			}
			for index := range asset.Releases {
				if asset.Releases[index].ID != releaseID {
					continue
				}
				lock, lockErr := s.lockAgentRelease(ctx, principal, workspaceID, asset, asset.Releases[index].Version)
				if lockErr != nil {
					return AgentLock{}, lockErr
				}
				if lock.ReleaseID != releaseID || lock.ExecutionKind != assetlibrary.AgentExecutionManagedRole {
					return AgentLock{}, ErrAgentUnavailable
				}
				return lock, nil
			}
			return AgentLock{}, ErrAgentUnavailable
		}
	}
	return AgentLock{}, ErrAgentUnavailable
}

// Discover returns only usable, currently visible Agent Releases. Self drafts
// without an immutable Release are intentionally absent.
func (s *Service) Discover(ctx context.Context, principal identity.Principal, workspaceID, query string) ([]AgentSummary, error) {
	workspaceID, query = strings.TrimSpace(workspaceID), strings.ToLower(strings.TrimSpace(query))
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(workspaceID) {
		return nil, ErrForbidden
	}
	requests := []assetlibrary.ListRequest{

		{Scope: assetlibrary.ScopeWorkspace, Kind: assetlibrary.KindAgent, WorkspaceID: workspaceID},
		{Scope: assetlibrary.ScopePublic, Kind: assetlibrary.KindAgent},
	}
	result := make([]AgentSummary, 0, 24)
	seen := map[string]struct{}{}
	for _, request := range requests {
		assets, err := s.marketplace.List(ctx, principal, request)
		if err != nil {
			return nil, err
		}
		for _, asset := range assets {
			if _, exists := seen[asset.ID]; exists || asset.LatestVersion == "" || !assetlibrary.IsManagedRoleAsset(asset) {
				continue
			}
			lock, lockErr := s.lockAgentRelease(ctx, principal, workspaceID, asset, asset.LatestVersion)
			if lockErr != nil {
				continue
			}
			var release assetlibrary.Release
			for _, candidate := range asset.Releases {
				if candidate.ID == lock.ReleaseID {
					release = candidate
					break
				}
			}
			content, parseErr := assetlibrary.ParseAgentContent(release.Content)
			if parseErr != nil {
				continue
			}
			description, skillNames, streaming := agentSummary(content)
			haystack := strings.ToLower(asset.Name + " " + asset.DisplayName + " " + description + " " + strings.Join(skillNames, " "))
			if query != "" && !strings.Contains(haystack, query) {
				continue
			}
			seen[asset.ID] = struct{}{}
			result = append(result, AgentSummary{AssetID: asset.ID, Name: asset.Name, DisplayName: asset.DisplayName, Scope: string(asset.Scope), LatestVersion: release.Version, ReleaseID: release.ID, ExecutionKind: content.ExecutionKind, Description: description, SkillNames: skillNames, Streaming: streaming})
			if len(result) >= 50 {
				return result, nil
			}
		}
	}
	return result, nil
}

func (s *Service) Leave(ctx context.Context, principal identity.Principal, request LeaveRequest) (Session, error) {
	ctx = identity.WithPrincipal(ctx, principal)
	request.WorkspaceID, request.ConversationID, request.SessionID = strings.TrimSpace(request.WorkspaceID), strings.TrimSpace(request.ConversationID), strings.TrimSpace(request.SessionID)
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return Session{}, ErrForbidden
	}
	if request.ConversationID == "" || request.SessionID == "" || request.ExpectedRevision == 0 {
		return Session{}, ErrInvalid
	}
	if err := s.conversations.AuthorizeRoleAgentConversation(ctx, principal, request.WorkspaceID, request.ConversationID); err != nil {
		return Session{}, err
	}
	current, err := s.repository.GetSession(ctx, request.SessionID)
	if err != nil {
		return Session{}, err
	}
	if current.UserID != principal.SubjectID || current.WorkspaceID != request.WorkspaceID || current.ConversationID != request.ConversationID {
		return Session{}, ErrForbidden
	}
	if current.Status == SessionLeft || current.Status == SessionWorking || current.Revision != request.ExpectedRevision {
		return Session{}, ErrConflict
	}
	now := s.now().UTC()
	next := cloneSession(current)
	next.Status, next.Revision, next.UpdatedAt, next.LeftAt = SessionLeft, current.Revision+1, now, &now
	event := Event{ID: uuid.NewString(), ConversationID: current.ConversationID, SessionID: current.ID, Type: EventLeft, ActorUserID: principal.SubjectID, Data: json.RawMessage(`{"status":"left"}`), OccurredAt: now}
	return s.repository.UpdateSession(ctx, next, current.Revision, event)
}

func (s *Service) lockAgentRelease(ctx context.Context, principal identity.Principal, workspaceID string, asset assetlibrary.Asset, requestedVersion string) (AgentLock, error) {
	if asset.Kind != assetlibrary.KindAgent || len(asset.Releases) == 0 {
		return AgentLock{}, ErrAgentUnavailable
	}
	version := requestedVersion
	if version == "" {
		version = asset.LatestVersion
	}
	var release *assetlibrary.Release
	for index := range asset.Releases {
		if asset.Releases[index].Version == version {
			release = &asset.Releases[index]
			break
		}
	}
	if release == nil || release.ID == "" || release.Digest == "" {
		return AgentLock{}, ErrAgentUnavailable
	}
	content, err := assetlibrary.ParseAgentContent(release.Content)
	if err != nil {
		return AgentLock{}, ErrAgentUnavailable
	}
	if content.ExecutionKind == assetlibrary.AgentExecutionManagedRole {
		if s.managedCapabilities == nil || content.ManagedRole == nil || s.managedCapabilities.ValidateManagedRoleCapabilities(ctx, principal, workspaceID, content.ManagedRole.CapabilityRefs) != nil {
			return AgentLock{}, ErrAgentUnavailable
		}
		return AgentLock{ExecutionKind: assetlibrary.AgentExecutionManagedRole, ManagedRole: cloneManagedRole(content.ManagedRole), AssetID: asset.ID, AssetName: asset.Name, DisplayName: asset.DisplayName, ReleaseID: release.ID, ReleaseVersion: release.Version, ReleaseDigest: release.Digest}, nil
	}
	card := content.A2A
	if card == nil {
		return AgentLock{}, ErrAgentUnavailable
	}
	var selected *assetlibrary.AgentInterface
	for index := range card.SupportedInterfaces {
		binding := strings.ToUpper(strings.TrimSpace(card.SupportedInterfaces[index].ProtocolBinding))
		if binding == "JSONRPC" || binding == "HTTP+JSON" {
			selected = &card.SupportedInterfaces[index]
			break
		}
	}
	if selected == nil {
		return AgentLock{}, ErrUnsupportedBinding
	}
	securitySchemes := make([]string, 0, len(card.SecuritySchemes))
	for name := range card.SecuritySchemes {
		securitySchemes = append(securitySchemes, name)
	}
	sort.Strings(securitySchemes)
	return AgentLock{
		ExecutionKind: assetlibrary.AgentExecutionA2A,
		AssetID:       asset.ID, AssetName: asset.Name, DisplayName: asset.DisplayName, ReleaseID: release.ID,
		ReleaseVersion: release.Version, ReleaseDigest: release.Digest, InterfaceURL: selected.URL,
		ProtocolBinding: strings.ToUpper(selected.ProtocolBinding), ProtocolVersion: selected.ProtocolVersion,
		Tenant: selected.Tenant, Streaming: card.Capabilities.Streaming, SecuritySchemes: securitySchemes,
		SecurityDefinitions:  cloneSecurityDefinitions(card.SecuritySchemes),
		SecurityRequirements: append([]json.RawMessage(nil), card.SecurityRequirements...),
	}, nil
}
