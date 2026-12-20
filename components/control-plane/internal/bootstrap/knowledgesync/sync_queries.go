package knowledgesync

import (
	"context"
	"errors"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
)

func (s *SyncService) List(ctx context.Context, principal iam.Principal, workspaceID string) ([]knowledgeSyncTask, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	principal, err := s.actor(ctx, principal, workspaceID, false)
	if err != nil {
		return nil, err
	}
	roots, err := s.repository.ListRoots(ctx)
	if err != nil {
		return nil, err
	}
	tasks := []knowledgeSyncTask{}
	for _, root := range roots {
		if root.WorkspaceID != workspaceID || root.Task == nil || root.Task.Deleted {
			continue
		}
		task, projectErr := s.projectTask(ctx, principal, root)
		if projectErr != nil {
			return nil, projectErr
		}
		tasks = append(tasks, task)
	}
	return tasks, nil
}

func (s *SyncService) Get(ctx context.Context, principal iam.Principal, workspaceID, taskID string) (knowledgeSyncTask, error) {
	principal, root, err := s.getRoot(ctx, principal, workspaceID, taskID, false)
	if err != nil {
		return knowledgeSyncTask{}, err
	}
	return s.projectTask(ctx, principal, root)
}

func (s *SyncService) Runs(ctx context.Context, principal iam.Principal, workspaceID, taskID string) ([]documentsync.SyncRun, error) {
	_, root, err := s.getRoot(ctx, principal, workspaceID, taskID, false)
	if err != nil {
		return nil, err
	}
	runs, err := s.repository.ListRecentRuns(ctx, root.ID, 50)
	if runs == nil && err == nil {
		runs = []documentsync.SyncRun{}
	}
	return runs, err
}

func (s *SyncService) getRoot(ctx context.Context, principal iam.Principal, workspaceID, taskID string, manage bool) (iam.Principal, documentsync.SourceRoot, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	principal, err := s.actor(ctx, principal, workspaceID, manage)
	if err != nil {
		return iam.Principal{}, documentsync.SourceRoot{}, err
	}
	root, err := s.repository.GetRoot(ctx, strings.TrimSpace(taskID))
	if err != nil {
		return iam.Principal{}, documentsync.SourceRoot{}, err
	}
	if root.WorkspaceID != workspaceID || root.Task == nil || root.Task.Deleted {
		return iam.Principal{}, documentsync.SourceRoot{}, documentsync.ErrNotFound
	}
	return principal, root, nil
}

func (s *SyncService) projectTask(ctx context.Context, principal iam.Principal, root documentsync.SourceRoot) (knowledgeSyncTask, error) {
	if root.Task == nil || root.Task.Deleted {
		return knowledgeSyncTask{}, documentsync.ErrNotFound
	}
	config := root.Task
	task := knowledgeSyncTask{ID: root.ID, WorkspaceID: root.WorkspaceID, Name: config.Name, SourceType: config.SourceType, ConnectorID: config.ConnectorID, AuthorizationID: config.AuthorizationID, OwnerUserID: config.OwnerUserID, KnowledgeBaseID: config.KnowledgeBaseID, FolderPath: config.FolderPath, Repository: config.Repository, APISourceName: config.APISourceName, Selection: config.Selection, Frequency: config.Frequency, Paused: root.Paused, Revision: root.Revision, CanManage: principal.CanManageWorkspace(root.WorkspaceID), LastSyncAt: root.LastSyncAt, LastSuccessAt: root.LastSuccessAt, LastError: root.LastError, Source: knowledgeSyncSourceDescription(root)}
	task.Selection.Include = append([]string{}, config.Selection.Include...)
	task.Selection.Exclude = append([]string{}, config.Selection.Exclude...)
	documents, err := s.repository.ListDocuments(ctx, root.ID)
	if err != nil {
		return knowledgeSyncTask{}, err
	}
	runs, err := s.repository.ListRecentRuns(ctx, root.ID, 1)
	if err != nil {
		return knowledgeSyncTask{}, err
	}
	latest := knowledgeSyncCurrentRun(*config, runs)
	task.Documents, task.Failed = knowledgeSyncDocumentCounts(root, documents, latest)
	var source knowledgeSyncSource
	var sourceErr error
	if !config.MigrationRequired {
		source, sourceErr = s.sourceForRoot(ctx, root)
	}
	task.Phase, task.BlockedReason, err = knowledgeSyncProjectedPhase(root, source, sourceErr, latest, task.Documents)
	if err != nil {
		return knowledgeSyncTask{}, err
	}
	if task.Phase == "paused" && source.ReconfirmationRequired {
		task.Paused = true
	}
	return task, nil
}

func knowledgeSyncCurrentRun(config documentsync.TaskConfig, runs []documentsync.SyncRun) *documentsync.SyncRun {
	if len(runs) == 0 || runs[0].StartedAt.Before(config.ExecutionAfter) {
		return nil
	}
	return &runs[0]
}

func knowledgeSyncDocumentCounts(root documentsync.SourceRoot, documents []documentsync.SourceDocument, latest *documentsync.SyncRun) (int, int) {
	count := 0
	failed := map[string]bool{}
	for _, document := range documents {
		if !knowledgeSyncDocumentMatches(root, document) {
			continue
		}
		if document.TargetDocumentID != "" {
			count++
		}
		if document.State == documentsync.DocumentQuarantined {
			failed[document.ExternalDocumentID] = true
		}
	}
	if latest != nil {
		for _, item := range latest.Items {
			if item.Status == documentsync.ItemFailed || item.Status == documentsync.ItemQuarantined {
				failed[item.ExternalDocumentID] = true
			}
		}
	}
	return count, len(failed)
}

func knowledgeSyncProjectedPhase(root documentsync.SourceRoot, source knowledgeSyncSource, sourceErr error, latest *documentsync.SyncRun, documents int) (string, string, error) {
	if root.Task.MigrationRequired {
		return "blocked", "请由工作区管理员确认目标知识库并重新选择个人授权。", nil
	}
	if phase, reason, err := knowledgeSyncSourcePhase(source, sourceErr); phase != "" || err != nil {
		return phase, reason, err
	}
	if source.ReconfirmationRequired {
		return "paused", "Connector 配置已更新，请确认后恢复同步。", nil
	}
	authorizationFailed := errors.Is(sourceErr, documentsync.ErrAuthorization) || knowledgeSyncAuthorizationMissing(root, source)
	if root.Paused {
		reason := ""
		if authorizationFailed {
			reason = "任务配置者的来源授权或工作区访问权限已失效。"
		}
		return "paused", reason, nil
	}
	if authorizationFailed {
		return "expired", "任务配置者的来源授权或工作区访问权限已失效。", nil
	}
	return knowledgeSyncRunPhase(root, latest, documents), "", nil
}

func knowledgeSyncDocumentMatches(root documentsync.SourceRoot, document documentsync.SourceDocument) bool {
	scope := document.TargetScope
	if scope == "" {
		scope = document.ProjectID
	}
	return document.ConnectionID == root.ConnectionID && scope == root.TargetScope()
}

func knowledgeSyncSourcePhase(source knowledgeSyncSource, sourceErr error) (string, string, error) {
	if errors.Is(sourceErr, errKnowledgeSyncSourceUnavailable) {
		return "blocked", "来源 Connector 不可用，请联系平台管理员。", nil
	}
	if sourceErr != nil && !errors.Is(sourceErr, documentsync.ErrAuthorization) {
		return "", "", sourceErr
	}
	if sourceErr == nil && !source.Available {
		return "blocked", source.BlockedReason, nil
	}
	return "", "", nil
}

func knowledgeSyncAuthorizationMissing(root documentsync.SourceRoot, source knowledgeSyncSource) bool {
	if root.Task.SourceType == "api" {
		return false
	}
	return source.Authorization == nil || source.Authorization.Status != "ready" || source.Authorization.ID != root.Task.AuthorizationID
}

func knowledgeSyncRunPhase(root documentsync.SourceRoot, latest *documentsync.SyncRun, documents int) string {
	if latest == nil && !root.Task.ExecutionAfter.IsZero() {
		return "waiting"
	}
	if phase, ok := latestRunPhase(root, latest); ok {
		return phase
	}
	if root.LastSuccessAt == nil && documents == 0 {
		return "waiting"
	}
	return "ready"
}

func latestRunPhase(root documentsync.SourceRoot, latest *documentsync.SyncRun) (string, bool) {
	if latest == nil {
		return "", false
	}
	if root.ScanRunID != "" && latest.Status == documentsync.RunRunning {
		return "running", true
	}
	switch latest.Status {
	case documentsync.RunPartial:
		return "partial", true
	case documentsync.RunFailed:
		return "failed", true
	case documentsync.RunRunning, documentsync.RunSucceeded, documentsync.RunAuthorizationFailed, documentsync.RunStopped:
		return "", false
	}
	return "", false
}

func knowledgeSyncSourceDescription(root documentsync.SourceRoot) string {
	config := root.Task
	if config.SourceType == "api" {
		return config.APISourceName
	}
	parts := []string{}
	if config.Repository != "" {
		parts = append(parts, config.Repository)
	}
	for _, rule := range knowledgeSyncRules(config.Selection) {
		parts = append(parts, knowledgeSyncRuleDescription(config.Selection, rule))
	}
	if len(parts) == 0 {
		return root.ExternalRootID
	}
	return strings.Join(parts, "；")
}

func knowledgeSyncRuleDescription(selection documentsync.Selection, rule documentsync.SelectionRule) string {
	label := selection.Labels[rule.ID]
	if label == "" {
		label = rule.ID
	}
	if !rule.Include {
		return "排除：" + label
	}
	return "包含：" + label
}
