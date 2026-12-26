package conversationworkspace

import (
	"bytes"
	"context"
	"encoding/hex"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type RepositorySyncResult struct {
	Path   string `json:"path"`
	Branch string `json:"branch"`
	Head   string `json:"head"`
}

// SyncProjectRepository 刷新项目 checkout 的远端基线；空 Branch 由 Runner 选择 main/master。
// 与 clone 共用凭据传输、来源守卫和总预算，失败不能作为旧 HEAD 继续创建的依据。
func (service *Service) SyncProjectRepository(ctx context.Context, principal iam.Principal, request RepositoryCloneRequest, credential RepositoryCloneCredential) (RepositorySyncResult, error) {
	if request.ProjectID == "" || request.ConversationID != "" || request.ProgressID != "" {
		return RepositorySyncResult{}, ErrInvalid
	}
	if err := authorizeRepositoryTarget(principal, request.WorkspaceID, "", request.ProjectID); err != nil {
		return RepositorySyncResult{}, err
	}
	directory, err := RepositoryCloneDirectory(request)
	if err != nil {
		return RepositorySyncResult{}, ErrInvalid
	}
	_, budget, err := service.cloneRequestTransport(request.BudgetTotal)
	if err != nil {
		return RepositorySyncResult{}, err
	}
	request.BudgetTotal = budget.Total.String()
	bounded, cancel := context.WithTimeout(ctx, budget.JobTimeout())
	defer cancel()
	payload, revoke, err := prepareProxiedClonePayload(service.gitProxy, request, credential)
	if err != nil {
		return RepositorySyncResult{}, ErrInvalid
	}
	defer revoke()
	var result RepositorySyncResult
	if err = service.cloneRequestTo(bounded, principal, "/internal/v1/session-workspaces/repository-sync", bytes.NewReader(payload), &result, request); err != nil {
		return RepositorySyncResult{}, err
	}
	if !validRepositorySyncResult(request, directory, result) {
		return RepositorySyncResult{}, ErrUnavailable
	}
	return result, nil
}

func validRepositorySyncResult(request RepositoryCloneRequest, directory string, result RepositorySyncResult) bool {
	if result.Path != "repositories/"+directory || !matchesRepositorySyncBranch(request.Branch, result.Branch) {
		return false
	}
	request.Branch = result.Branch
	if _, err := RepositoryCloneDirectory(request); err != nil {
		return false
	}
	if len(result.Head) != 40 && len(result.Head) != 64 {
		return false
	}
	_, err := hex.DecodeString(result.Head)
	return err == nil
}

func matchesRepositorySyncBranch(requested, actual string) bool {
	if requested != "" {
		return requested == actual
	}
	return actual == "main" || actual == "master"
}
