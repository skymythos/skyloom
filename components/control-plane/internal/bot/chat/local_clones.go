package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	clonebudget "github.com/SkyMythos-ai/fusion-harness/contracts/repositoryclone/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

func (r *LocalConversationRepository) SetCloneDispatcher(app *Application, principals RepositoryClonePrincipalResolver) {
	r.cloneDispatch = func(q repositoryCloneRecord) {
		// The dispatcher's only durable state is the development server receipt.
		// Existing clone transport still obtains fresh user-owned Git authorization.
		budget, budgetErr := clonebudget.ParseBudget(q.BudgetTotal)
		if budgetErr != nil {
			budget = clonebudget.DefaultBudget()
		}
		ctx, cancel := context.WithTimeout(context.Background(), budget.JobTimeout())
		defer cancel()
		p, err := principals.ResolveActivePrincipal(ctx, q.UserID)
		if budgetErr != nil {
			err = budgetErr
		}
		state, path, code := RepositoryCloneFailed, q.Path, "chat.repository_clone_failed"
		if err == nil && p.SubjectID == q.UserID && p.CanAccessWorkspace(q.WorkspaceID) {
			request := conversationworkspace.RepositoryCloneRequest{ProgressID: q.ID, WorkspaceID: q.WorkspaceID, ConversationID: q.ConversationID, ProjectID: q.ProjectID, BudgetTotal: budget.Total.String(), URL: q.URL, Branch: q.Branch, Directory: q.Directory, ConnectorID: q.ConnectorID}
			var result conversationworkspace.RepositoryCloneResult
			var e error
			if q.ProjectID != "" {
				result, e = app.CloneProjectRepository(ctx, p, request)
			} else {
				result, e = app.CloneConversationRepository(ctx, p, request)
			}
			if e == nil && result.Path == q.Path {
				state, path, code = RepositoryCloneSucceeded, result.Path, ""
			} else {
				code = repositoryCloneErrorCode(e)
			}
		}
		finish, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer stop()
		if err := r.call(finish, q.UserID, api.Request{Operation: "clone.complete", WorkspaceID: q.WorkspaceID, ConversationID: q.ConversationID, ProjectID: q.ProjectID, TurnID: q.ID, Status: state, Text: path, Title: code}, nil); err == nil {
			_ = r.dispatchNextClone(finish, q.UserID, q.WorkspaceID, q.ConversationID, q.ProjectID)
		}
	}
}
func (r *LocalConversationRepository) CreateRepositoryClone(ctx context.Context, q repositoryCloneRecord, limit int) (repositoryCloneRecord, error) {
	if r.cloneDispatch == nil {
		return repositoryCloneRecord{}, ErrAgentServerUnavailable
	}
	if err := r.ensureLegacyClones(ctx, q.UserID, q.WorkspaceID); err != nil {
		return repositoryCloneRecord{}, err
	}
	if q.BudgetTotal == "" {
		budget, err := clonebudget.LoadBudget()
		if err != nil {
			return repositoryCloneRecord{}, err
		}
		q.BudgetTotal = budget.Total.String()
	}
	data, _ := json.Marshal(q)
	var out struct {
		Record repositoryCloneRecord
		Fresh  bool
	}
	err := r.call(ctx, q.UserID, api.Request{Operation: "clone.create", WorkspaceID: q.WorkspaceID, ConversationID: q.ConversationID, ProjectID: q.ProjectID, Value: data, Limit: limit}, &out)
	if err == nil && out.Fresh {
		go safego.Run("bot.chat.cloneDispatch", func() { r.cloneDispatch(out.Record) })
	}
	return out.Record, err
}
func (r *LocalConversationRepository) ListRepositoryClones(ctx context.Context, user, ws, id string) ([]repositoryCloneRecord, error) {
	if r.usePGAuthority() {
		return []repositoryCloneRecord{}, nil
	}
	if err := r.ensureLegacyClones(ctx, user, ws); err != nil {
		return nil, err
	}
	// 重新打开列表也恢复已持久化的 queued 项；运行中断仍保留真实失败状态供用户重试。
	if r.cloneDispatch != nil {
		if err := r.dispatchNextClone(ctx, user, ws, id, ""); err != nil {
			return nil, err
		}
	}
	var out []repositoryCloneRecord
	err := r.call(ctx, user, api.Request{Operation: "clone.list", WorkspaceID: ws, ConversationID: id}, &out)
	return out, err
}

// ListProjectRepositoryClones 在一次性历史转交后只读取 Sandbox，原 PG 同 ID 不再形成双记录。
func (r *LocalConversationRepository) ListProjectRepositoryClones(ctx context.Context, user, ws, project, machine string) ([]repositoryCloneRecord, error) {
	if r.usePGAuthority() {
		return []repositoryCloneRecord{}, nil
	}
	if err := r.ensureLegacyClones(ctx, user, ws); err != nil {
		return nil, err
	}
	// queued 的恢复交给 Workspace reconcile，读取归档项目历史不申请执行准入。
	var out []repositoryCloneRecord
	if err := r.call(ctx, user, api.Request{Operation: "clone.list", WorkspaceID: ws, ProjectID: project}, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *LocalConversationRepository) ClaimRepositoryClone(context.Context, string, time.Duration, time.Time) (repositoryCloneRecord, error) {
	return repositoryCloneRecord{}, ErrJobUnavailable
}
func (r *LocalConversationRepository) CompleteRepositoryClone(context.Context, string, string, string, string, string, time.Time) error {
	return ErrCapabilityUnavailable
}
func (r *LocalConversationRepository) InterruptExpiredRepositoryClones(context.Context, time.Time) error {
	return nil
}

func (r *LocalConversationRepository) dispatchNextClone(ctx context.Context, user, workspace, conversation, project string) error {
	var out struct {
		Record repositoryCloneRecord
		Fresh  bool
	}
	if err := r.call(ctx, user, api.Request{Operation: "clone.claim", WorkspaceID: workspace, ConversationID: conversation, ProjectID: project}, &out); err != nil {
		return err
	}
	if out.Fresh {
		go safego.Run("bot.chat.cloneDispatchNext", func() { r.cloneDispatch(out.Record) })
	}
	return nil
}

func canReconcileClones(principal identity.Principal) bool {
	return principal.SubjectID != "" && principal.Status == identity.UserActive && !principal.IsService() && len(principal.WorkspaceIDs) > 0
}

// ReconcileRepositoryClones 在历史转交后恢复已授权 Workspace 的 queued，不重放未知 running。
func (r *LocalConversationRepository) ReconcileRepositoryClones(ctx context.Context, principal identity.Principal) error {
	if r.cloneDispatch == nil || !canReconcileClones(principal) {
		return ErrForbidden
	}
	if err := r.ensureLegacyClones(ctx, principal.SubjectID, principal.WorkspaceIDs[0]); err != nil {
		return err
	}
	var joined error
	for _, workspace := range principal.WorkspaceIDs {
		if !principal.CanAccessWorkspace(workspace) {
			continue
		}
		for range 2 {
			var out struct {
				Record repositoryCloneRecord
				Fresh  bool
			}
			err := r.call(ctx, principal.SubjectID, api.Request{Operation: "clone.reconcile", WorkspaceID: workspace}, &out)
			if err != nil {
				joined = errors.Join(joined, err)
				break
			}
			if !out.Fresh {
				break
			}
			go safego.Run("bot.chat.cloneReconcile", func() { r.cloneDispatch(out.Record) })
		}
	}
	return joined
}
