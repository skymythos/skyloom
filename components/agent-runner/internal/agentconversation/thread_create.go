package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func threadCreateInput(raw json.RawMessage) (api.ThreadCreate, error) {
	var input api.ThreadCreate
	if json.Unmarshal(raw, &input) != nil {
		return input, ErrInvalid
	}
	input.Title, input.Objective = strings.TrimSpace(input.Title), strings.TrimSpace(input.Objective)
	if input.RuntimeID == "" {
		input.RuntimeID = "pi"
	}
	if _, ok := agentruntime.Lookup(input.RuntimeID); !ok || input.RuntimeID != strings.TrimSpace(input.RuntimeID) || !validThreadModel(input.ModelRef) {
		return input, ErrInvalid
	}
	if !validThreadCreate(input) {
		return input, ErrInvalid
	}
	seen := map[string]bool{}
	for _, repository := range input.Repositories {
		if !validThreadRepository(repository) || seen[repository] {
			return input, ErrInvalid
		}
		for existing := range seen {
			if strings.HasPrefix(repository, existing+"/") || strings.HasPrefix(existing, repository+"/") {
				return input, ErrInvalid
			}
		}
		seen[repository] = true
	}
	if !validThreadUpstreams(input.UpstreamDeliveries) {
		return input, ErrInvalid
	}
	return input, nil
}

func validThreadUpstreams(upstreams []api.ThreadUpstreamDelivery) bool {
	if len(upstreams) > 64 {
		return false
	}
	inheritCount := 0
	for _, u := range upstreams {
		if !validID(u.ThreadID) || strings.TrimSpace(u.WorkItemID) == "" || len(u.WorkItemID) > 200 {
			return false
		}
		if u.InheritBase {
			inheritCount++
		}
	}
	return inheritCount <= 1
}

func validThreadModel(model *api.ThreadModelRef) bool {
	if model == nil {
		return true
	}
	return validID(model.GatewayID) && model.Model != "" && model.Model == strings.TrimSpace(model.Model) && len(model.Model) <= 512 && !strings.ContainsAny(model.Model, "\x00\n\r")
}

func validThreadCreate(input api.ThreadCreate) bool {
	return validID(input.ParentConversationID) && input.Title != "" && len([]rune(input.Title)) <= 160 && input.Objective != "" && len(input.Objective) <= 32<<10 && len(input.Repositories) <= 64
}

func validThreadRepository(repository string) bool {
	return api.ValidRepositoryPath(repository)
}

func (s *Store) createThread(ctx context.Context, q api.Request) (api.Thread, error) {
	input, err := threadCreateInput(q.Value)
	if err != nil || !validID(q.ConversationID) {
		return api.Thread{}, ErrInvalid
	}
	if s.threadWorkspace == nil {
		return api.Thread{}, ErrUnavailable
	}
	thread, err := s.admitThread(ctx, q, input)
	if err != nil || threadPrepared(thread.State) {
		return thread, err
	}
	if thread.State == api.ThreadFailed {
		thread, err = s.settleThread(ctx, thread, thread, api.ThreadPreparing)
		if err != nil {
			return thread, err
		}
	}
	result, prepareErr := s.threadWorkspace.Prepare(ctx, thread)
	next := api.ThreadActive
	if prepareErr != nil {
		next = api.ThreadFailed
	}
	thread, err = s.settleThread(context.WithoutCancel(ctx), thread, result, next)
	return thread, errors.Join(prepareErr, err)
}

func threadPrepared(state api.ThreadState) bool {
	return state == api.ThreadActive || state == api.ThreadCleaned || state == api.ThreadCleaning
}

func (s *Store) admitThread(ctx context.Context, q api.Request, input api.ThreadCreate) (api.Thread, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return api.Thread{}, err
	}
	defer func() { _ = tx.Rollback() }()
	resume := q.Operation == "project.thread.resume"
	q.Operation = "project.thread.create"
	fingerprint := threadFingerprint(q)
	if _, replay, err := projectCommand(ctx, tx, q.WorkspaceID, q.IdempotencyKey, q.Operation, fingerprint); err != nil {
		return api.Thread{}, err
	} else if replay {
		thread, err := s.requestedThread(ctx, tx, q)
		return thread, err
	}
	if resume {
		return api.Thread{}, ErrNotFound
	}
	project, parent, err := s.threadParent(ctx, tx, q, input.ParentConversationID)
	if err != nil {
		return api.Thread{}, err
	}
	// 新建项目的仓库集合由项目绑定权威继承，Thread 不另建一套远端配置。
	if len(project.Repositories) > 0 && input.Repositories == nil {
		input.Repositories = []string{}
		for _, binding := range project.Repositories {
			if !slices.Contains(project.DetachedRepositories, binding.Directory) {
				input.Repositories = append(input.Repositories, binding.Directory)
			}
		}
	}
	if !associatedThreadRepositories(project, input.Repositories) {
		return api.Thread{}, ErrConflict
	}
	memories := []api.ProjectMemory{}
	thread, conversation := newThread(project, parent, q.ConversationID, input, memories)
	thread.SourceTurnID = q.TurnID
	thread.SourceMessageID, err = s.verifiedSourceMessage(ctx, tx, q.WorkspaceID, parent.ID, q.TurnID, input.SourceMessageID)
	if err != nil {
		return api.Thread{}, err
	}
	if err = insertThread(ctx, tx, thread, conversation); err != nil {
		return thread, err
	}
	if err = saveProjectCommand(ctx, tx, q, fingerprint, thread); err != nil {
		return thread, err
	}
	return thread, tx.Commit()
}

func insertThread(ctx context.Context, tx *sql.Tx, thread api.Thread, conversation api.Conversation) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO conversations(id,workspace,document) VALUES(?,?,?)`, conversation.ID, conversation.WorkspaceID, encode(conversation)); err != nil {
		return ErrConflict
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO project_threads(id,workspace,project,parent,state,revision,document) VALUES(?,?,?,?,?,?,?)`, thread.ID, thread.WorkspaceID, thread.ProjectID, thread.ParentConversationID, thread.State, thread.Revision, encode(thread))
	if err != nil {
		return ErrConflict
	}
	return nil
}

func (s *Store) threadParent(ctx context.Context, tx *sql.Tx, q api.Request, parentID string) (api.Project, api.Conversation, error) {
	project, err := s.project(ctx, tx, q.WorkspaceID, q.ProjectID, false)
	if err != nil {
		return project, api.Conversation{}, err
	}
	parent, err := s.conversation(ctx, tx, q.WorkspaceID, parentID)
	if err != nil {
		return project, parent, err
	}
	if parent.ProjectID != project.ID || parent.ThreadID != "" {
		return project, parent, ErrConflict
	}
	if q.TurnID != "" {
		if err = validateThreadSource(ctx, tx, parent.ID, q.TurnID); err != nil {
			return project, parent, err
		}
	}
	project, err = bindProjectMain(ctx, tx, project, parent)
	return project, parent, err
}

func newThread(project api.Project, parent api.Conversation, id string, input api.ThreadCreate, memories []api.ProjectMemory) (api.Thread, api.Conversation) {
	now := time.Now().UTC()
	if memories == nil {
		memories = []api.ProjectMemory{}
	}
	thread := api.Thread{Kind: "execution", ID: id, WorkspaceID: project.WorkspaceID, ProjectID: project.ID, ParentConversationID: parent.ID, Name: "thread-" + digest([]string{project.ID, id})[:24], Title: input.Title, Objective: input.Objective, Context: api.ProjectContext{Project: project, Memories: memories}, Repositories: []api.ThreadRepository{}, UpstreamDeliveries: input.UpstreamDeliveries, State: api.ThreadPreparing, ReviewStatus: api.ThreadReviewPending, Revision: 1, CreatedAt: now, UpdatedAt: now}
	for _, repository := range input.Repositories {
		thread.Repositories = append(thread.Repositories, api.ThreadRepository{Path: repository, Name: path.Base(repository)})
	}
	thread.RuntimeID, thread.ModelRef = input.RuntimeID, input.ModelRef
	child := parent
	child.RuntimeID = input.RuntimeID
	child.ProjectRole = ""
	child.ID, child.ThreadID, child.ParentConversationID = id, id, parent.ID
	child.Title, child.ParentMessageID = input.Title, ""
	child.ContextStartAt = nil
	clearDerivedConversationFields(&child)
	child.CreatedAt, child.UpdatedAt = now, now
	return thread, child
}
