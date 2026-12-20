package knowledgesync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"reflect"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	"github.com/google/uuid"
)

func (s *SyncService) Run(ctx context.Context, p iam.Principal, input knowledgeSyncTargetRequest) (documentsync.SyncRun, error) {
	_, root, err := s.getRoot(ctx, p, input.WorkspaceID, input.TaskID, true)
	if err != nil {
		return documentsync.SyncRun{}, err
	}
	if root.Revision != input.ExpectedRevision || input.ExpectedRevision == 0 {
		return documentsync.SyncRun{}, documentsync.ErrRevision
	}
	if root.Task.SourceType == "api" {
		return documentsync.SyncRun{}, documentsync.ErrInvalid
	}
	return s.runRootSnapshot(ctx, root)
}

// SyncRoot 同时服务手动运行和生产调度器；每次运行单独拥有供应商快照。
func (s *SyncService) SyncRoot(ctx context.Context, id string) (documentsync.SyncRun, error) {
	root, err := s.repository.GetRoot(ctx, id)
	if err != nil {
		return documentsync.SyncRun{}, err
	}
	return s.runRootSnapshot(ctx, root)
}

func (s *SyncService) runRootSnapshot(ctx context.Context, root documentsync.SourceRoot) (documentsync.SyncRun, error) {
	if err := s.runCurrent(ctx, root); err != nil {
		return documentsync.SyncRun{}, err
	}
	provider := &knowledgeSyncRunProvider{service: s, root: root}
	return s.executeKnowledgeSync(ctx, root, provider)
}
func (s *SyncService) executeKnowledgeSync(ctx context.Context, root documentsync.SourceRoot, provider *knowledgeSyncRunProvider) (documentsync.SyncRun, error) {
	coordinator, err := documentsync.NewCoordinator(s.repository, provider, knowledgeSyncImporter{service: s, root: root, provider: provider}, documentsync.CoordinatorOptions{WorkerID: "knowledge-sync", CheckCurrent: func(checkCtx context.Context, current documentsync.SourceRoot) error {
		if !knowledgeSyncSameSnapshot(root, current) {
			return documentsync.ErrRevision
		}
		return s.runCurrent(checkCtx, current)
	}})
	if err != nil {
		return documentsync.SyncRun{}, err
	}
	return coordinator.SyncRoot(ctx, root.ID)
}

// 只比较执行定义，协调器提交后的Revision、游标和运行时间不改变本轮快照。
func knowledgeSyncSameSnapshot(expected, current documentsync.SourceRoot) bool {
	return expected.ID == current.ID && expected.ConnectionID == current.ConnectionID && expected.Provider == current.Provider && expected.WorkspaceID == current.WorkspaceID && expected.ProjectID == current.ProjectID && expected.ExternalRootID == current.ExternalRootID && expected.PollInterval == current.PollInterval && reflect.DeepEqual(expected.Task, current.Task)
}

func (s *SyncService) runCurrent(ctx context.Context, root documentsync.SourceRoot) error {
	if err := s.validateImportGrant(ctx, root); err != nil {
		return err
	}
	if root.Task == nil || root.Task.Deleted || root.Task.MigrationRequired || root.Paused {
		return documentsync.ErrInvalid
	}
	err := s.checkCurrent(ctx, root)
	if err != nil {
		if pauseErr := s.pauseUnavailableTask(ctx, root, err); pauseErr != nil {
			return errors.Join(err, pauseErr)
		}
	}
	return err
}
func (s *SyncService) pauseUnavailableTask(ctx context.Context, root documentsync.SourceRoot, cause error) error {
	if !isKnowledgeSyncUnavailable(cause) {
		return nil
	}
	// 失败仍由调用者报告；此处只在同一配置上保存关闭事实，绝不覆盖后来配置。
	_, err := s.repository.MutateRoot(ctx, root.ID, func(current documentsync.SourceRoot) (documentsync.SourceRoot, error) {
		if !reflect.DeepEqual(current.Task, root.Task) {
			return current, documentsync.ErrRevision
		}
		current.Paused = true
		return current, nil
	})
	if err != nil {
		return fmt.Errorf("persist synchronization pause: %w", err)
	}
	return nil
}
func (s *SyncService) Import(ctx context.Context, p iam.Principal, input knowledgeSyncImportRequest) (documentsync.SyncRun, error) {
	if !knowledgeSyncTokenTargetValid(input.WorkspaceID, input.TaskID) {
		return documentsync.SyncRun{}, documentsync.ErrInvalid
	}
	if caller, isMachine := openapikey.CallerFromContext(ctx); isMachine {
		if err := authorizeSyncCaller(caller, input.WorkspaceID, input.TaskID); err != nil {
			return documentsync.SyncRun{}, err
		}
		p = iam.Principal{SubjectID: caller.OwnerSubjectID}
	}
	_, root, err := s.getRoot(ctx, p, input.WorkspaceID, input.TaskID, true)
	if err != nil {
		return documentsync.SyncRun{}, err
	}
	if input.ContentType == "" {
		input.ContentType = "text/markdown"
	}
	if err = validateKnowledgeSyncImport(root, input); err != nil {
		return documentsync.SyncRun{}, err
	}
	if err = s.runCurrent(ctx, root); err != nil {
		return documentsync.SyncRun{}, err
	}
	document, err := knowledgeSyncAPIDocument(input)
	if err != nil {
		return documentsync.SyncRun{}, err
	}
	provider := &knowledgeSyncRunProvider{service: s, root: root, apiDocument: &document, apiContent: documentsync.ProviderContent{Body: []byte(input.Content), MediaType: input.ContentType}}
	return s.executeKnowledgeSync(ctx, root, provider)
}

func validateKnowledgeSyncImport(root documentsync.SourceRoot, input knowledgeSyncImportRequest) error {
	if root.Task.SourceType != "api" || strings.TrimSpace(input.ExternalDocumentID) == "" || len(input.ExternalDocumentID) > 1024 || strings.TrimSpace(input.Title) == "" || len(input.Content) == 0 || len(input.Content) > 8<<20 {
		return documentsync.ErrInvalid
	}
	if input.ContentType != "text/markdown" && input.ContentType != "text/plain" {
		return documentsync.ErrInvalid
	}
	return nil
}

func knowledgeSyncAPIDocument(input knowledgeSyncImportRequest) (documentsync.ProviderDocument, error) {
	if input.Path == "" {
		input.Path = uuid.NewSHA1(uuid.NameSpaceURL, []byte(input.ExternalDocumentID)).String() + ".md"
	}
	if err := knowledgeSyncSourcePath(input.Path); err != nil {
		return documentsync.ProviderDocument{}, err
	}
	sum := sha256.Sum256([]byte(input.Content))
	return documentsync.ProviderDocument{ExternalID: input.ExternalDocumentID, Name: input.Title, Path: input.Path, Revision: input.ContentType + ":" + input.SourceRevision + ":" + hex.EncodeToString(sum[:])}, nil
}

type knowledgeSyncImporter struct {
	service  *SyncService
	root     documentsync.SourceRoot
	provider *knowledgeSyncRunProvider
}

func (a knowledgeSyncImporter) Import(ctx context.Context, input documentsync.ImportRequest) (result documentsync.ImportResult, err error) {
	err = a.service.repository.WithRootWrite(ctx, a.root.ID, func(writeCtx context.Context) error {
		current, getErr := a.service.repository.GetRoot(writeCtx, a.root.ID)
		if getErr != nil {
			return getErr
		}
		if current.Paused || current.ConnectionID != a.root.ConnectionID || !reflect.DeepEqual(current.Task, a.root.Task) {
			return documentsync.ErrRevision
		}
		if checkErr := a.service.runCurrent(writeCtx, current); checkErr != nil {
			return checkErr
		}
		if checkErr := a.provider.Authorize(writeCtx); checkErr != nil {
			return checkErr
		}
		p, checkErr := a.service.actor(writeCtx, iam.Principal{SubjectID: current.Task.OwnerUserID}, current.WorkspaceID, true)
		if checkErr != nil {
			return checkErr
		}
		result, checkErr = a.writeDocument(writeCtx, p, current, input)
		return checkErr
	})
	return
}
func (a knowledgeSyncImporter) writeDocument(ctx context.Context, p iam.Principal, root documentsync.SourceRoot, input documentsync.ImportRequest) (documentsync.ImportResult, error) {
	if err := a.service.requireTaskTarget(ctx, p, root.WorkspaceID, root.Task.KnowledgeBaseID); err != nil {
		return documentsync.ImportResult{}, err
	}
	if err := knowledgeSyncSourcePath(input.Path); err != nil {
		return documentsync.ImportResult{}, err
	}
	sourceKey, err := json.Marshal([]string{root.ConnectionID, root.TargetScope(), input.ExternalDocumentID})
	if err != nil {
		return documentsync.ImportResult{}, fmt.Errorf("serialize synchronized document identity: %w", err)
	}
	destination := path.Join(root.Task.FolderPath, input.Path)
	if path.Ext(destination) == "" {
		destination += ".md"
	}
	result, err := a.service.knowledge.UpsertSynchronizedDocument(ctx, TaskPrincipal(p), knowledge.SynchronizedDocumentInput{KnowledgeBaseID: root.Task.KnowledgeBaseID, SourceKey: string(sourceKey), Path: destination, Title: input.Name, Content: string(input.Content), ContentType: input.MediaType, SourceKind: knowledge.DocumentSourceKind(root.Task.SourceType)})
	if err != nil {
		return documentsync.ImportResult{}, err
	}
	// 成功表示正文已版本化保存；是否可检索仍以知识文档自己的 IndexStatus 为准。
	return documentsync.ImportResult{TargetDocumentID: result.ID, TargetRevision: result.Revision}, nil
}
func (knowledgeSyncImporter) Archive(context.Context, documentsync.ArchiveRequest) error {
	return fmt.Errorf("%w: synchronized knowledge is retained when its source disappears", documentsync.ErrInvalid)
}
func knowledgeSyncSourcePath(value string) error {
	if value == "" || strings.Contains(value, "\\") || strings.HasPrefix(value, "/") || path.Clean(value) != value || value == ".." || strings.HasPrefix(value, "../") {
		return documentsync.ErrInvalid
	}
	return nil
}
