package knowledgesync

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync/githubwiki"
	"github.com/google/uuid"
)

func (s *SyncService) Save(ctx context.Context, p iam.Principal, input knowledgeSyncSaveRequest) (knowledgeSyncTask, error) {
	p, err := s.actor(ctx, p, input.WorkspaceID, true)
	if err != nil {
		return knowledgeSyncTask{}, err
	}
	root, err := s.prepareTaskSave(ctx, p, input)
	if err != nil {
		return knowledgeSyncTask{}, err
	}
	if _, err = s.actor(ctx, p, input.WorkspaceID, true); err != nil {
		return knowledgeSyncTask{}, err
	}
	if err = s.checkCurrent(ctx, root); err != nil {
		return knowledgeSyncTask{}, err
	}
	saved, err := s.repository.SaveRoot(ctx, root, input.ExpectedRevision)
	if err != nil {
		return knowledgeSyncTask{}, err
	}
	return s.projectTask(ctx, p, saved)
}

func (s *SyncService) prepareTaskSave(ctx context.Context, p iam.Principal, input knowledgeSyncSaveRequest) (documentsync.SourceRoot, error) {
	root, err := s.taskForSave(ctx, p, input)
	if err != nil {
		return root, err
	}
	previous := root.Task
	root.Task, err = s.savedTaskConfig(ctx, p, input)
	if err != nil {
		return root, err
	}
	root.Provider = root.Task.SourceType
	root.ExternalRootID = "task:" + root.ID
	root.PollInterval = knowledgeSyncInterval(root.Task.Frequency)
	if err = s.bindTask(ctx, p, &root, input.AuthorizationID); err != nil {
		return root, err
	}
	if err = s.requireTaskTarget(ctx, p, root.WorkspaceID, root.Task.KnowledgeBaseID); err != nil {
		return root, err
	}
	if err = root.Validate(); err != nil {
		return root, err
	}
	if changedKnowledgeSyncSource(previous, root.Task) {
		root.LastSyncAt, root.LastSuccessAt = nil, nil
	}
	root.Cursor, root.Checkpoint, root.ScanRunID, root.LastError = "", "", "", ""
	root.Status = documentsync.RootActive
	return root, nil
}

func (s *SyncService) taskForSave(ctx context.Context, p iam.Principal, input knowledgeSyncSaveRequest) (documentsync.SourceRoot, error) {
	if input.TaskID == "" {
		if input.ExpectedRevision != 0 {
			return documentsync.SourceRoot{}, documentsync.ErrRevision
		}
		return documentsync.SourceRoot{ID: "knowledge-sync-" + uuid.NewString(), WorkspaceID: input.WorkspaceID, Status: documentsync.RootActive}, nil
	}
	_, root, err := s.getRoot(ctx, p, input.WorkspaceID, input.TaskID, true)
	if err == nil && (input.ExpectedRevision == 0 || root.Revision != input.ExpectedRevision) {
		err = documentsync.ErrRevision
	}
	return root, err
}
func (s *SyncService) savedTaskConfig(ctx context.Context, p iam.Principal, input knowledgeSyncSaveRequest) (*documentsync.TaskConfig, error) {
	org, err := s.organization(ctx, p, input.WorkspaceID)
	if err != nil {
		return nil, err
	}
	selection := normalizeKnowledgeSyncSelection(input.Selection)
	config := &documentsync.TaskConfig{Name: strings.TrimSpace(input.Name), SourceType: input.SourceType, ConnectorID: input.ConnectorID, OwnerUserID: p.SubjectID, OrganizationID: org, KnowledgeBaseID: input.KnowledgeBaseID, FolderPath: strings.TrimSpace(input.FolderPath), Repository: strings.TrimSpace(input.Repository), APISourceName: strings.TrimSpace(input.APISourceName), Selection: selection, Frequency: input.Frequency, ExecutionAfter: time.Now().UTC()}
	if config.SourceType == "api" {
		config.ConnectorID = "api"
		config.Frequency = "push"
		config.Selection = normalizeKnowledgeSyncSelection(documentsync.Selection{})
	}
	if err = config.Validate(); err != nil {
		return nil, err
	}
	return config, nil
}
func normalizeKnowledgeSyncSelection(value documentsync.Selection) documentsync.Selection {
	value.Include = append([]string{}, value.Include...)
	value.Exclude = append([]string{}, value.Exclude...)
	if len(value.Rules) > 0 {
		value.Include, value.Exclude = []string{}, []string{}
		for _, rule := range value.Rules {
			value.Include = slices.DeleteFunc(value.Include, func(id string) bool { return id == rule.ID })
			value.Exclude = slices.DeleteFunc(value.Exclude, func(id string) bool { return id == rule.ID })
			if rule.Include {
				value.Include = append(value.Include, rule.ID)
			} else {
				value.Exclude = append(value.Exclude, rule.ID)
			}
		}
	}
	return value
}
func (s *SyncService) bindTask(ctx context.Context, p iam.Principal, root *documentsync.SourceRoot, requestedID string) error {
	config := root.Task
	if config.SourceType == "api" {
		root.ConnectionID = "api:" + root.ID
		return nil
	}
	source, err := s.taskBindingSource(ctx, p, *root, requestedID)
	if err != nil {
		return err
	}
	config.AuthorizationID = source.Authorization.ID
	config.ConnectorRevision = source.ConnectorRevision
	config.ExposureRevision = source.ExposureRevision
	root.ConnectionID = config.AuthorizationID
	if config.SourceType == "github_wiki" {
		return s.bindWikiTask(ctx, p, root)
	}
	return s.bindLarkTask(ctx, p, *root)
}

func (s *SyncService) taskBindingSource(ctx context.Context, p iam.Principal, root documentsync.SourceRoot, requestedID string) (knowledgeSyncSource, error) {
	sources, err := s.sourceCatalog(ctx, p, root.WorkspaceID)
	if err != nil {
		return knowledgeSyncSource{}, err
	}
	source, err := findKnowledgeSyncSource(sources, root.Task.ConnectorID)
	if err != nil {
		return source, err
	}
	if source.SourceType != root.Task.SourceType {
		return source, documentsync.ErrInvalid
	}
	if err = requireKnowledgeSyncSource(source); err != nil {
		return source, err
	}
	if requestedID != "" && requestedID != source.Authorization.ID {
		return source, documentsync.ErrAuthorization
	}
	return source, nil
}

func (s *SyncService) bindWikiTask(ctx context.Context, p iam.Principal, root *documentsync.SourceRoot) error {
	root.ConnectionID = "git:" + p.SubjectID + ":" + strings.TrimPrefix(root.Task.ConnectorID, "git-")
	if s.wiki == nil {
		return documentsync.ErrInvalid
	}
	for _, rule := range knowledgeSyncRules(root.Task.Selection) {
		if rule.ID == "wiki:*" {
			continue
		}
		if err := knowledgeSyncSourcePath(strings.TrimSuffix(rule.ID, "/")); err != nil {
			return err
		}
	}
	_, err := s.wiki.Prepare(ctx, knowledgeSyncWikiRequest(*root))
	return err
}

func (s *SyncService) bindLarkTask(ctx context.Context, p iam.Principal, root documentsync.SourceRoot) error {
	if s.tree == nil {
		return documentsync.ErrInvalid
	}
	if err := validateKnowledgeSyncLarkSelection(root.Task.Selection); err != nil {
		return err
	}
	return s.tree.ValidateRoot(ctx, root, p.SubjectID)
}

func validateKnowledgeSyncLarkSelection(selection documentsync.Selection) error {
	for _, rule := range knowledgeSyncRules(selection) {
		parts := strings.Split(rule.ID, ":")
		if len(parts) < 2 || parts[1] == "" || !slices.Contains([]string{"wiki", "drive", "docx"}, parts[0]) {
			return documentsync.ErrInvalid
		}
	}
	return nil
}
func (s *SyncService) requireTaskTarget(ctx context.Context, p iam.Principal, ws, id string) error {
	if s.knowledge == nil {
		return knowledge.ErrBackendUnavailable
	}
	bases, err := s.knowledge.ListWorkspace(ctx, TaskPrincipal(p), ws)
	if err != nil {
		return err
	}
	for _, base := range bases {
		if base.ID == id && base.OwnerWorkspaceID == ws && base.Status == knowledge.KnowledgeBaseActive {
			return nil
		}
	}
	return knowledge.ErrForbidden
}
func knowledgeSyncInterval(frequency string) time.Duration {
	switch frequency {
	case "60":
		return time.Hour
	case "1440":
		return 24 * time.Hour
	default:
		return 15 * time.Minute
	}
}
func changedKnowledgeSyncSource(before, after *documentsync.TaskConfig) bool {
	if before == nil {
		return true
	}
	return before.SourceType != after.SourceType || before.ConnectorID != after.ConnectorID || before.AuthorizationID != after.AuthorizationID || before.Repository != after.Repository || before.APISourceName != after.APISourceName || before.KnowledgeBaseID != after.KnowledgeBaseID || before.FolderPath != after.FolderPath || !reflect.DeepEqual(before.Selection, after.Selection)
}
func knowledgeSyncWikiRequest(root documentsync.SourceRoot) githubwiki.Request {
	return githubwiki.Request{Repository: root.Task.Repository, Credential: gitconnector.ReadOnlySyncRequest{Source: gitconnector.CredentialUser, UserID: root.Task.OwnerUserID, WorkspaceID: root.WorkspaceID, ConnectorID: strings.TrimPrefix(root.Task.ConnectorID, "git-")}}
}

func (s *SyncService) Control(ctx context.Context, p iam.Principal, input knowledgeSyncControlRequest) (knowledgeSyncTask, error) {
	p, root, err := s.getRoot(ctx, p, input.WorkspaceID, input.TaskID, true)
	if err != nil {
		return knowledgeSyncTask{}, err
	}
	if err = s.prepareTaskControl(ctx, &root, input.Action); err != nil {
		return knowledgeSyncTask{}, err
	}
	saved, err := s.repository.MutateRoot(ctx, root.ID, func(current documentsync.SourceRoot) (documentsync.SourceRoot, error) {
		return knowledgeSyncControlledRoot(current, root, input)
	})
	if err != nil {
		return knowledgeSyncTask{}, err
	}
	return s.projectTask(ctx, p, saved)
}

func (s *SyncService) prepareTaskControl(ctx context.Context, root *documentsync.SourceRoot, action string) error {
	if action != "pause" && action != "resume" {
		return documentsync.ErrInvalid
	}
	if action == "pause" {
		return nil
	}
	if err := s.refreshTaskConfiguration(ctx, root); err != nil {
		return err
	}
	return s.checkCurrent(ctx, *root)
}

func knowledgeSyncControlledRoot(current, prepared documentsync.SourceRoot, input knowledgeSyncControlRequest) (documentsync.SourceRoot, error) {
	if current.Revision != input.ExpectedRevision || input.ExpectedRevision == 0 {
		return current, documentsync.ErrRevision
	}
	current.Paused = input.Action == "pause"
	if !current.Paused {
		current.Task.ExecutionAfter = time.Now().UTC()
		current.Task.ConnectorRevision = prepared.Task.ConnectorRevision
		current.Task.ExposureRevision = prepared.Task.ExposureRevision
		current.Status = documentsync.RootActive
		current.LastError = ""
	}
	return current, nil
}

func (s *SyncService) Delete(ctx context.Context, p iam.Principal, input knowledgeSyncTargetRequest) (map[string]bool, error) {
	_, root, err := s.getRoot(ctx, p, input.WorkspaceID, input.TaskID, true)
	if err != nil {
		return nil, err
	}
	_, err = s.repository.MutateRoot(ctx, root.ID, func(current documentsync.SourceRoot) (documentsync.SourceRoot, error) {
		if current.Revision != input.ExpectedRevision || input.ExpectedRevision == 0 {
			return current, documentsync.ErrRevision
		}
		current.Task.Deleted = true
		current.Paused = true
		return current, nil
	})
	return map[string]bool{"deleted": err == nil}, err
}
func (s *SyncService) sourceForRoot(ctx context.Context, root documentsync.SourceRoot) (knowledgeSyncSource, error) {
	p, err := s.configuredTaskOwner(ctx, root)
	if err != nil {
		return knowledgeSyncSource{}, err
	}
	if root.Task.SourceType == "api" {
		return knowledgeSyncSource{SourceType: "api", ConnectorID: "api", Enabled: true, Exposed: true, DocumentSyncEnabled: true, Available: true}, nil
	}
	sources, err := s.sourceCatalog(ctx, p, root.WorkspaceID)
	if err != nil {
		return knowledgeSyncSource{}, err
	}
	source, err := findKnowledgeSyncSource(sources, root.Task.ConnectorID)
	if err != nil {
		return source, err
	}
	if source.Authorization != nil && source.Authorization.ID != root.Task.AuthorizationID {
		source.Authorization = &knowledgeSyncAuthorization{ID: root.Task.AuthorizationID, Status: "expired"}
	}
	source.ReconfirmationRequired = root.Task.ConnectorRevision != source.ConnectorRevision || root.Task.ExposureRevision != source.ExposureRevision
	return source, nil
}

func (s *SyncService) configuredTaskOwner(ctx context.Context, root documentsync.SourceRoot) (iam.Principal, error) {
	if root.Task == nil || root.Task.MigrationRequired || root.Task.Deleted {
		return iam.Principal{}, documentsync.ErrInvalid
	}
	p, err := s.actor(ctx, iam.Principal{SubjectID: root.Task.OwnerUserID}, root.WorkspaceID, true)
	if err != nil {
		return p, err
	}
	org, err := s.organization(ctx, p, root.WorkspaceID)
	if err != nil {
		return p, err
	}
	if root.Task.OrganizationID != "" && root.Task.OrganizationID != org {
		return p, documentsync.ErrAuthorization
	}
	return p, nil
}

func (s *SyncService) checkCurrent(ctx context.Context, root documentsync.SourceRoot) error {
	source, err := s.sourceForRoot(ctx, root)
	if err != nil {
		return err
	}
	if source.ReconfirmationRequired {
		return fmt.Errorf("%w: Connector 配置已更新，请确认后恢复同步", errKnowledgeSyncSourceUnavailable)
	}
	return requireKnowledgeSyncSource(source)
}
func (s *SyncService) SetCapability(ctx context.Context, p iam.Principal, input knowledgeSyncCapabilityRequest) (knowledgeSyncSource, error) {
	org, source, err := s.capabilityForSave(ctx, p, input)
	if err != nil {
		return source, err
	}
	if input.DocumentSyncEnabled && !source.DocumentSyncEnabled {
		if err = s.pauseConnectorTasks(ctx, source, org); err != nil {
			return source, err
		}
	}
	if _, err = s.capabilityActor(ctx, p, input.WorkspaceID); err != nil {
		return source, err
	}
	permission, err := s.repository.SaveCapability(ctx, documentsync.Capability{ConnectorID: knowledgeSyncPermissionKey(org, input.ConnectorID), DocumentSyncEnabled: input.DocumentSyncEnabled}, input.ExpectedRevision)
	if err != nil {
		return source, err
	}
	if !input.DocumentSyncEnabled {
		if err = s.pauseConnectorTasks(ctx, source, org); err != nil {
			return source, err
		}
	}
	source.DocumentSyncEnabled, source.Revision = permission.DocumentSyncEnabled, permission.Revision
	source.BlockedReason = knowledgeSyncBlockedReason(source)
	source.Available = source.BlockedReason == ""
	return source, nil
}

func (s *SyncService) capabilityForSave(ctx context.Context, p iam.Principal, input knowledgeSyncCapabilityRequest) (string, knowledgeSyncSource, error) {
	p, err := s.capabilityActor(ctx, p, input.WorkspaceID)
	if err != nil {
		return "", knowledgeSyncSource{}, err
	}
	org, err := s.organization(ctx, p, input.WorkspaceID)
	if err != nil {
		return "", knowledgeSyncSource{}, err
	}
	sources, err := s.sourceCatalog(ctx, p, input.WorkspaceID)
	if err != nil {
		return org, knowledgeSyncSource{}, err
	}
	source, err := findKnowledgeSyncSource(sources, input.ConnectorID)
	if err != nil {
		return org, source, err
	}
	if source.SourceType == "api" || input.DocumentSyncEnabled && !source.Enabled {
		return org, source, documentsync.ErrInvalid
	}
	return org, source, nil
}

func (s *SyncService) capabilityActor(ctx context.Context, p iam.Principal, workspaceID string) (iam.Principal, error) {
	p, err := s.actor(ctx, p, workspaceID, false)
	if err != nil {
		return p, err
	}
	if !p.IsPlatformAdmin() {
		return p, documentsync.ErrAuthorization
	}
	return p, nil
}

func (s *SyncService) pauseConnectorTasks(ctx context.Context, source knowledgeSyncSource, org string) error {
	roots, err := s.repository.ListRoots(ctx)
	if err != nil {
		return err
	}
	for _, root := range roots {
		if !knowledgeSyncUsesConnector(root, source, org) {
			continue
		}
		_, err = s.repository.MutateRoot(ctx, root.ID, func(current documentsync.SourceRoot) (documentsync.SourceRoot, error) {
			if !knowledgeSyncUsesConnector(current, source, org) {
				return current, documentsync.ErrNotFound
			}
			current.Paused = true
			return current, nil
		})
		if err != nil && !errors.Is(err, documentsync.ErrNotFound) {
			return fmt.Errorf("pause synchronization tasks: %w", err)
		}
	}
	return nil
}
func knowledgeSyncUsesConnector(root documentsync.SourceRoot, source knowledgeSyncSource, org string) bool {
	if root.Task == nil || root.Task.Deleted || root.Task.ConnectorID != source.ConnectorID {
		return false
	}
	return source.SourceType == "github_wiki" || root.Task.OrganizationID == org || root.Task.MigrationRequired
}

func (s *SyncService) refreshTaskConfiguration(ctx context.Context, root *documentsync.SourceRoot) error {
	source, err := s.sourceForRoot(ctx, *root)
	if err != nil {
		return err
	}
	if err = requireKnowledgeSyncSource(source); err != nil {
		return err
	}
	root.Task.ConnectorRevision, root.Task.ExposureRevision = source.ConnectorRevision, source.ExposureRevision
	return nil
}
