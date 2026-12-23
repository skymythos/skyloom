package knowledgesync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	openapikeyhttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/openapikey"
)

func knowledgeSyncTokenTargetValid(workspaceID, taskID string) bool {
	return workspaceID != "" && taskID != "" && strings.TrimSpace(workspaceID) == workspaceID && strings.TrimSpace(taskID) == taskID
}

func knowledgeSyncTargetHash(root documentsync.SourceRoot) string {
	if root.Task == nil {
		return ""
	}
	raw, _ := json.Marshal([]string{root.Task.SourceType, root.Task.KnowledgeBaseID, root.Task.FolderPath})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func authorizeSyncCaller(caller openapikey.Caller, workspaceID, taskID string) error {
	if caller.WorkspaceID != workspaceID || !caller.Allows(openapikey.ScopeKnowledgeSyncImport, openapikey.ResourceKnowledgeSyncTask, taskID) {
		return openapikey.ErrResourceForbidden
	}
	return nil
}

// validateImportGrant 在写入屏障内二次核验 OpenAPI Key、任务归属、存量目标指纹及委托管理员权限，
// 防止请求认证后密钥被吊销、轮换、减权或任务目标被篡改仍写入文档。
func (s *SyncService) validateImportGrant(ctx context.Context, root documentsync.SourceRoot) error {
	caller, isMachine := openapikey.CallerFromContext(ctx)
	if !isMachine {
		return nil
	}
	caller, err := s.reauthenticateImportCaller(ctx, caller)
	if err != nil {
		return err
	}
	if err := authorizeSyncCaller(caller, root.WorkspaceID, root.ID); err != nil {
		return err
	}
	if err := validateImportRootTarget(caller, root); err != nil {
		return err
	}
	return s.verifyImportCallerOwner(ctx, caller)
}

func (s *SyncService) reauthenticateImportCaller(ctx context.Context, caller openapikey.Caller) (openapikey.Caller, error) {
	if s.openApiKeys == nil {
		return caller, nil
	}
	rawBearer, ok := openapikeyhttp.RawBearerFromContext(ctx)
	if !ok {
		return caller, nil
	}
	return s.openApiKeys.Authenticate(ctx, rawBearer)
}

func validateImportRootTarget(caller openapikey.Caller, root documentsync.SourceRoot) error {
	if root.Task == nil || root.Task.Deleted || root.Paused || root.Task.SourceType != "api" {
		return openapikey.ErrResourceForbidden
	}
	if caller.LegacyConstraints != nil && caller.LegacyConstraints.TargetHash != "" && knowledgeSyncTargetHash(root) != caller.LegacyConstraints.TargetHash {
		return openapikey.ErrResourceForbidden
	}
	return nil
}

func (s *SyncService) verifyImportCallerOwner(ctx context.Context, caller openapikey.Caller) error {
	if s.identities == nil || caller.OwnerSubjectID == "" {
		return nil
	}
	if _, err := s.actor(ctx, iam.Principal{SubjectID: caller.OwnerSubjectID}, caller.WorkspaceID, true); err != nil {
		return openapikey.ErrOwnerInactive
	}
	return nil
}
