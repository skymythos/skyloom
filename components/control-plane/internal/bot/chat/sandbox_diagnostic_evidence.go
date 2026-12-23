package workspaceagent

import (
	"context"
	"encoding/json"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

// SavedCloneDiagnosticEvidence 读取控制面保存且归当前用户所有的克隆回执。
// 它不要求原 Sandbox 在线，也不把回执当成当前文件存在或 Git 传输原因的证明。
func (a *Application) SavedCloneDiagnosticEvidence(ctx context.Context, p iam.Principal, target sandboxdiagnostic.Target) ([]sandboxdiagnostic.Evidence, error) {
	if p.SubjectID == "" || !p.CanAccessWorkspace(target.WorkspaceID) || target.ID == "" {
		return nil, ErrForbidden
	}
	if a.repositoryCloneJobs == nil {
		return nil, nil
	}
	records, err := a.savedDiagnosticClones(ctx, p, target)
	if err != nil {
		return nil, err
	}
	return cloneDiagnosticEvidence(records, p, target)
}

func (a *Application) savedDiagnosticClones(ctx context.Context, p iam.Principal, target sandboxdiagnostic.Target) ([]repositoryCloneRecord, error) {
	switch target.Kind {
	case "project":
		return a.repositoryCloneJobs.ListProjectRepositoryClones(ctx, p.SubjectID, target.WorkspaceID, target.ID, "")
	case "development":
		return a.repositoryCloneJobs.ListRepositoryClones(ctx, p.SubjectID, target.WorkspaceID, target.ID)
	default:
		return nil, ErrInvalid
	}
}

func cloneDiagnosticEvidence(records []repositoryCloneRecord, p iam.Principal, target sandboxdiagnostic.Target) ([]sandboxdiagnostic.Evidence, error) {
	records = records[:min(len(records), 20)]
	evidence := make([]sandboxdiagnostic.Evidence, 0, len(records))
	for _, record := range records {
		if record.UserID != p.SubjectID || record.WorkspaceID != target.WorkspaceID || record.MachineID != "" {
			return nil, ErrForbidden
		}
		text, _ := json.Marshal(map[string]any{"jobId": record.ID, "state": record.State, "errorCode": record.ErrorCode, "createdAt": record.CreatedAt, "updatedAt": record.UpdatedAt, "path": record.Path})
		evidence = append(evidence, sandboxdiagnostic.Evidence{Source: "persisted_repository_clone_job", Text: string(text)})
	}
	return evidence, nil
}
